package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/alert"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
)

// fileAlertState is the alert delivery cursor inside a run store.
const fileAlertState = "alerts.state.json"

// defaultSecretEnv names the environment variable holding the webhook secret. The secret is
// never taken from a flag (flags show up in process lists and shell history).
const defaultSecretEnv = "EVIDENCEMESH_ALERT_SECRET"

// defaultChatURLEnv names the environment variable holding the chat webhook URL. Slack and Teams
// webhook URLs carry their own secret, so they are never taken from a flag either.
const defaultChatURLEnv = "EVIDENCEMESH_ALERT_CHAT_URL"

// defaultSMTPPasswordEnv names the environment variable holding the SMTP password.
const defaultSMTPPasswordEnv = "EVIDENCEMESH_SMTP_PASSWORD" // #nosec G101 -- the name of an environment variable, not a credential

// alertConfig is the alert part of `emctl alerts` and `emctl schedule`.
type alertConfig struct {
	webhook, secretEnv, minSeverity *string
	chat, chatURLEnv                *string
	emailTo                         *string
	smtp                            smtpFlags
	routes                          *string
}

// smtpFlags configure an SMTP server and a sender, shared by alert email and the weekly report.
type smtpFlags struct {
	from, addr, tls, user, passEnv *string
}

func addSMTPFlags(fs *flag.FlagSet, prefix, what string) smtpFlags {
	return smtpFlags{
		from:    fs.String(prefix+"email-from", "", "sender address of "+what),
		addr:    fs.String(prefix+"smtp-addr", "", "SMTP server host:port"),
		tls:     fs.String(prefix+"smtp-tls", alert.TLSStartTLS, "SMTP TLS: starttls (port 587) or implicit (port 465); plain text is never used except to loopback"),
		user:    fs.String(prefix+"smtp-user", "", "SMTP user name (empty: no authentication)"),
		passEnv: fs.String(prefix+"smtp-password-env", defaultSMTPPasswordEnv, "environment variable holding the SMTP password"),
	}
}

// email builds an email sender for the comma-separated recipients in to. The password comes
// only from the environment, never from a flag.
func (f smtpFlags) email(to string) (*alert.Email, error) {
	var rcpts []string
	for _, r := range strings.Split(to, ",") {
		if r = strings.TrimSpace(r); r != "" {
			rcpts = append(rcpts, r)
		}
	}
	cfg := alert.EmailConfig{Addr: *f.addr, TLS: *f.tls, From: *f.from, To: rcpts, Username: *f.user}
	if cfg.Username != "" {
		if cfg.Password = os.Getenv(*f.passEnv); cfg.Password == "" {
			return nil, fmt.Errorf("SMTP authentication needs the password in the environment variable %s", *f.passEnv)
		}
	}
	return alert.NewEmail(cfg)
}

// enabled reports whether any remote sink is configured.
func (c alertConfig) enabled() bool {
	return *c.webhook != "" || *c.chat != "" || *c.emailTo != "" || *c.routes != ""
}

func addAlertFlags(fs *flag.FlagSet, prefix string) alertConfig {
	return alertConfig{
		webhook:     fs.String(prefix+"webhook", "", "POST alerts as signed JSON to this https URL (http only to loopback)"),
		secretEnv:   fs.String(prefix+"secret-env", defaultSecretEnv, "environment variable holding the webhook's shared secret (at least 32 bytes)"),
		minSeverity: fs.String(prefix+"min-severity", "low", "send alerts of at least this severity: info, low, medium or high"),
		chat:        fs.String(prefix+"chat", "", "also post alerts to a chat webhook: slack (incoming webhook) or teams (Workflows webhook)"),
		chatURLEnv:  fs.String(prefix+"chat-url-env", defaultChatURLEnv, "environment variable holding the chat webhook URL (it is a credential)"),
		emailTo:     fs.String(prefix+"email-to", "", "also email alerts to these comma-separated addresses (needs --"+prefix+"email-from and --"+prefix+"smtp-addr)"),
		smtp:        addSMTPFlags(fs, prefix, "alert emails"),
		routes:      fs.String(prefix+"routes", "", "routes file (YAML): send matching alerts to further webhooks, chats or email addresses by provider, evidence type, stream, kind, state and severity"),
	}
}

// alerter delivers a run store's alerts.
type alerter struct {
	store  string
	min    alert.Severity
	sinks  []alert.Sink
	routes []*alert.Routed
}

// newAlerter builds the sinks: always a text line on out, plus the signed webhook, the chat
// webhook and email when configured.
func newAlerter(store string, c alertConfig, out io.Writer) (*alerter, error) {
	min, err := alert.ParseSeverity(*c.minSeverity)
	if err != nil {
		return nil, err
	}
	a := &alerter{store: store, min: min, sinks: []alert.Sink{alert.TextSink{W: out}}}
	if *c.webhook != "" {
		secret := os.Getenv(*c.secretEnv)
		if secret == "" {
			return nil, fmt.Errorf("the webhook needs a shared secret in the environment variable %s", *c.secretEnv)
		}
		wh, err := alert.NewWebhook(*c.webhook, []byte(secret), nil, nil)
		if err != nil {
			return nil, err
		}
		a.sinks = append(a.sinks, wh)
	}
	if *c.chat != "" {
		u := os.Getenv(*c.chatURLEnv)
		if u == "" {
			return nil, fmt.Errorf("the %s chat sink needs its webhook URL in the environment variable %s", *c.chat, *c.chatURLEnv)
		}
		ch, err := alert.NewChat(*c.chat, u, nil)
		if err != nil {
			return nil, err
		}
		a.sinks = append(a.sinks, ch)
	}
	if *c.emailTo != "" {
		em, err := c.smtp.email(*c.emailTo)
		if err != nil {
			return nil, err
		}
		a.sinks = append(a.sinks, em)
	}
	if *c.routes != "" {
		rs, err := alert.LoadRoutes(*c.routes)
		if err != nil {
			return nil, err
		}
		for _, rt := range rs.Routes {
			sink, err := routeSink(rt, c)
			if err != nil {
				return nil, fmt.Errorf("route %q: %w", rt.Name, err)
			}
			r, err := alert.NewRouted(rt.Name, rt.Match, sink)
			if err != nil {
				return nil, err
			}
			a.routes = append(a.routes, r)
			a.sinks = append(a.sinks, r)
		}
	}
	return a, nil
}

// routeSink builds the destination of one route. Credentials come from the environment
// variables the routes file names, never from the file itself.
func routeSink(rt alert.Route, c alertConfig) (alert.Sink, error) {
	switch {
	case rt.Webhook != nil:
		env := rt.Webhook.SecretEnv
		if env == "" {
			env = defaultSecretEnv
		}
		secret := os.Getenv(env)
		if secret == "" {
			return nil, fmt.Errorf("the webhook needs a shared secret in the environment variable %s", env)
		}
		return alert.NewWebhook(rt.Webhook.URL, []byte(secret), nil, nil)
	case rt.Chat != nil:
		u := os.Getenv(rt.Chat.URLEnv)
		if u == "" {
			return nil, fmt.Errorf("the %s chat needs its webhook URL in the environment variable %s", rt.Chat.Format, rt.Chat.URLEnv)
		}
		return alert.NewChat(rt.Chat.Format, u, nil)
	default:
		return c.smtp.email(strings.Join(rt.Email.To, ","))
	}
}

// testSend sends one delivery-test alert to every destination: each sink, and each route's
// destination regardless of its filter. Every destination is tried; the error names those that
// failed.
func (a *alerter) testSend(ctx context.Context, out io.Writer) error {
	t := alert.TestAlert(time.Now())
	var failed []string
	n := 0
	for _, s := range a.sinks {
		if _, ok := s.(alert.TextSink); ok {
			continue // standard output is not a destination
		}
		n++
		name := s.Name()
		if r, ok := s.(*alert.Routed); ok {
			s = r.Destination() // bypass the route's filter
		}
		fmt.Fprintf(out, "%s: ", name)
		if err := s.Send(ctx, t); err != nil {
			fmt.Fprintf(out, "FAILED: %v\n", err)
			failed = append(failed, name)
			continue
		}
		fmt.Fprintln(out, "ok")
	}
	fmt.Fprintf(out, "alerts: delivery test %s sent to %d destination(s), %d failed\n", t.ID, n, len(failed))
	if n == 0 {
		return errors.New("no destination configured (use --webhook, --chat, --email-to or --routes)")
	}
	if len(failed) > 0 {
		return fmt.Errorf("delivery test failed for %s", strings.Join(failed, ", "))
	}
	return nil
}

// preview prints, for every alert not yet delivered, which routes it would go to. It sends
// nothing and does not move the cursor.
func (a *alerter) preview(out io.Writer) error {
	l, err := drift.LoadFile(bundle.Store{Root: a.store}.LedgerPath(), drift.DefaultPolicy)
	if err != nil {
		return fmt.Errorf("ledger: %w", err)
	}
	st, err := alert.LoadState(filepath.Join(a.store, fileAlertState))
	if err != nil {
		return err
	}
	if st.Next > len(l.Entries) || (st.Next > 0 && l.Entries[st.Next-1].Hash != st.HeadHash) {
		return alert.ErrLedgerReplaced
	}
	n := 0
	for _, e := range l.Entries[st.Next:] {
		for _, al := range alert.FromEntry(e) {
			if al.Level() < a.min {
				continue
			}
			n++
			var to []string
			for _, r := range a.routes {
				if r.Matches(al) {
					to = append(to, r.Name())
				}
			}
			if len(to) == 0 {
				to = []string{"(no route)"}
			}
			fmt.Fprintf(out, "%s %-6s %s %s -> %s\n", al.ID, al.Severity, al.Kind, al.Stream, strings.Join(to, ", "))
		}
	}
	fmt.Fprintf(out, "alerts: dry run, %d alert(s) pending; nothing sent, cursor not moved\n", n)
	return nil
}

// dispatch sends the alerts of ledger entries not yet delivered and saves the cursor.
func (a *alerter) dispatch(ctx context.Context) (alert.Result, error) {
	l, err := drift.LoadFile(bundle.Store{Root: a.store}.LedgerPath(), drift.DefaultPolicy)
	if err != nil {
		return alert.Result{}, fmt.Errorf("ledger: %w", err)
	}
	statePath := filepath.Join(a.store, fileAlertState)
	// One deliverer at a time per store (ADR-0014): two processes moving the same cursor would
	// send every alert twice and could move the cursor backwards. A busy cursor is not an error
	// worth retrying at once: the other process is delivering the same alerts.
	lock, ok, err := filelock.TryAcquire(statePath + ".lock")
	if err != nil {
		return alert.Result{}, err
	}
	if !ok {
		return alert.Result{}, fmt.Errorf("another process (%s) is delivering this store's alerts", filelock.Holder(statePath+".lock"))
	}
	defer func() { _ = lock.Release() }()
	st, err := alert.LoadState(statePath)
	if err != nil {
		return alert.Result{}, err
	}
	res, derr := alert.Dispatch(ctx, l, st, a.min, a.sinks)
	if res.Entries > 0 {
		if err := alert.SaveState(statePath, st); err != nil {
			return res, err
		}
	}
	return res, derr
}

// cmdAlerts delivers the alerts of every ledger entry recorded since the last delivery.
func cmdAlerts(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("alerts", flag.ContinueOnError)
	fs.SetOutput(stderr)
	store := fs.String("store", ".em/store", "run store whose ledger is the alert source")
	cfg := addAlertFlags(fs, "")
	dryRun := fs.Bool("dry-run", false, "print which routes each pending alert would go to; send nothing")
	test := fs.Bool("test", false, "send one delivery-test alert to every configured destination (routes included, whatever their filter) and report each; the ledger and cursor are not used")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: emctl alerts [--store DIR] [--webhook URL] [--secret-env NAME] [--chat slack|teams] [--chat-url-env NAME] [--email-to ADDRS --email-from ADDR --smtp-addr HOST:PORT] [--routes FILE [--dry-run]] [--test] [--min-severity low]")
		return errUsage
	}
	a, err := newAlerter(*store, cfg, stdout)
	if err != nil {
		return err
	}
	if *dryRun && *test {
		return errors.New("use either --dry-run or --test, not both")
	}
	if *dryRun {
		return a.preview(stdout)
	}
	if *test {
		return a.testSend(ctx, stdout)
	}
	res, err := a.dispatch(ctx)
	fmt.Fprintf(stdout, "alerts: %d ledger entries processed, %d alert(s) sent, %d below %s\n", res.Entries, res.Sent, res.Filtered, a.min)
	if errors.Is(err, alert.ErrLedgerReplaced) {
		return fmt.Errorf("%w; the ledger was rebuilt since alerts were last sent. Investigate before resetting %s", err, fileAlertState)
	}
	return err
}
