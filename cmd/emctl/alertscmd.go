package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/alert"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

// fileAlertState is the alert delivery cursor inside a run store.
const fileAlertState = "alerts.state.json"

// fileWatchAlertState is the cursor over the change watcher's source-event log (ops alerts of
// failing sources, FR-WAT-01), next to the ledger cursor.
const fileWatchAlertState = "alerts.watch.state.json"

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
	retries                         *int
	retryBase                       *time.Duration
	appURL                          *string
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
		retries:     fs.Int(prefix+"retries", alert.DefaultRetryPolicy.MaxAttempts-1, "retries per delivery within one dispatch, with exponential backoff and jitter (0: one attempt)"),
		retryBase:   fs.Duration(prefix+"retry-base", alert.DefaultRetryPolicy.BaseDelay, "backoff before the first retry; it doubles per retry (up to 30s)"),
		appURL:      fs.String(prefix+"app-url", "", "the web app's base URL (https://host[/prefix]): every alert links to its drift issue, run, gaps or source page there (no link when empty)"),
	}
}

// alerter delivers a run store's alerts.
type alerter struct {
	store  string
	min    alert.Severity
	sinks  []alert.Sink
	routes []*alert.Routed
	policy alert.RetryPolicy
	links  alert.LinkBase
	out    io.Writer
	// watchDir is the change watcher's directory whose source-event log is also an alert outbox
	// (empty: none).
	watchDir string
}

// dispatcher returns a Dispatcher over the store's delivery history (in memory when the store
// does not exist yet, as for a delivery test before any run). Every attempt that did not deliver
// is printed: destination name (host only), outcome, status and error class, never a URL.
func (a *alerter) dispatcher() *alert.Dispatcher {
	hp := ""
	if fi, err := os.Stat(a.store); err == nil && fi.IsDir() {
		hp = filepath.Join(a.store, alert.FileHistory)
	}
	return &alert.Dispatcher{Min: a.min, Sinks: a.sinks, Policy: a.policy, History: alert.NewHistory(hp), Links: a.links,
		OnAttempt: func(at alert.Attempt) {
			if at.Outcome == alert.OutcomeDelivered {
				return
			}
			fmt.Fprintf(a.out, "alerts   %s: delivery %s attempt %d %s (%s)%s\n", at.Destination, at.DeliveryID, at.Attempt,
				at.Outcome, attemptDetail(at), retryNote(at))
		}}
}

// attemptDetail is "<class>[ <status>]: <redacted error>".
func attemptDetail(at alert.Attempt) string {
	s := at.ErrorClass
	if at.HTTPStatus != 0 {
		s += " " + strconv.Itoa(at.HTTPStatus)
	}
	if at.Error != "" {
		s += ": " + at.Error
	}
	return s
}

func retryNote(at alert.Attempt) string {
	switch {
	case at.RetryInMs > 0:
		return fmt.Sprintf(", retry in %s", (time.Duration(at.RetryInMs) * time.Millisecond).String())
	case at.NotBefore != "":
		return ", next dispatch not before " + at.NotBefore
	}
	return ""
}

// newAlerter builds the sinks: always a text line on out, plus the signed webhook, the chat
// webhook and email when configured.
func newAlerter(store string, c alertConfig, out io.Writer) (*alerter, error) {
	min, err := alert.ParseSeverity(*c.minSeverity)
	if err != nil {
		return nil, err
	}
	if *c.retries < 0 || *c.retries > 10 || *c.retryBase <= 0 || *c.retryBase > time.Minute {
		return nil, errors.New("retries must be 0 to 10 and the retry base above 0 and at most 1m")
	}
	pol := alert.DefaultRetryPolicy
	pol.MaxAttempts, pol.BaseDelay = *c.retries+1, *c.retryBase
	links, err := alert.NewLinkBase(*c.appURL)
	if err != nil {
		return nil, err
	}
	a := &alerter{store: store, min: min, sinks: []alert.Sink{alert.TextSink{W: out}}, policy: pol, links: links, out: out}
	if *c.webhook != "" {
		secret := os.Getenv(*c.secretEnv)
		if secret == "" {
			return nil, fmt.Errorf("the webhook needs a shared secret in the environment variable %s", *c.secretEnv)
		}
		wh, err := alert.NewWebhook(*c.webhook, []byte(secret), operatorClient(), nil)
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
		ch, err := alert.NewChat(*c.chat, u, operatorClient())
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

// routesClient is the HTTP client of every route in a routes file. The file can be written through
// the API by any alerts:admin caller (ADR-0023), so its destinations are untrusted: public
// addresses only, checked when the connection is made (DNS rebinding included), no proxy, no
// redirect; loopback only for a URL that names a loopback address or localhost itself (a hand-written
// local receiver; the API refuses those unless emserver runs with --alert-allow-loopback-webhooks).
func routesClient() *http.Client { return alert.Destinations{AllowLoopback: true}.Client() }

// operatorClient is the HTTP client of the --webhook and --chat destinations, which only the
// operator on this host can name: any https address, an internal SIEM included; no redirect.
func operatorClient() *http.Client { return &http.Client{Timeout: 10 * time.Second} }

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
		return alert.NewWebhook(rt.Webhook.URL, []byte(secret), routesClient(), nil)
	case rt.Chat != nil:
		u := os.Getenv(rt.Chat.URLEnv)
		if u == "" {
			return nil, fmt.Errorf("the %s chat needs its webhook URL in the environment variable %s", rt.Chat.Format, rt.Chat.URLEnv)
		}
		return alert.NewChat(rt.Chat.Format, u, routesClient())
	default:
		return c.smtp.email(strings.Join(rt.Email.To, ","))
	}
}

// testSend sends one delivery-test alert to every destination: each sink, and each route's
// destination regardless of its filter. Every destination is tried; the error names those that
// failed.
func (a *alerter) testSend(ctx context.Context, out io.Writer) error {
	t := alert.TestAlert(time.Now())
	d := a.dispatcher()
	d.OnAttempt = nil // the result is printed per destination below
	var failed []string
	n := 0
	for _, s := range a.sinks {
		if _, ok := s.(alert.TextSink); ok {
			continue // standard output is not a destination
		}
		n++
		name := s.Name()
		fmt.Fprintf(out, "%s: ", name)
		if err := d.SendTest(ctx, t, s); err != nil { // one attempt, a route's filter bypassed, recorded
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
	evs, err := a.watchEvents()
	if err != nil {
		return err
	}
	if evs != nil {
		wst, err := alert.LoadState(filepath.Join(a.store, fileWatchAlertState))
		if err != nil {
			return err
		}
		if wst.Next > len(evs) || (wst.Next > 0 && evs[wst.Next-1].Hash != wst.HeadHash) {
			return alert.ErrSourceEventsReplaced
		}
		for _, ev := range evs[wst.Next:] {
			al := alert.FromWatchEvent(ev)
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
			fmt.Fprintf(out, "%s %-6s %s %s -> %s\n", al.ID, al.Severity, al.Kind, al.Watch.Source, strings.Join(to, ", "))
		}
	}
	fmt.Fprintf(out, "alerts: dry run, %d alert(s) pending; nothing sent, cursor not moved\n", n)
	return nil
}

// watchEvents reads the change watcher's source-event log, verified; nil when no watch directory
// is configured or the watcher has recorded no event yet.
func (a *alerter) watchEvents() ([]alert.WatchEvent, error) {
	if a.watchDir == "" {
		return nil, nil
	}
	if _, err := os.Stat(watch.SourceEventLogPath(a.watchDir)); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	recs, err := watch.LoadSourceEvents(a.watchDir)
	if err != nil {
		return nil, fmt.Errorf("change watcher source events: %w", err)
	}
	out := make([]alert.WatchEvent, 0, len(recs))
	for _, r := range recs {
		e := r.Event
		out = append(out, alert.WatchEvent{Seq: r.Seq, Hash: r.Hash, Source: e.Source, Providers: e.Providers, URL: e.URL,
			State: e.State, At: e.At, FailingSince: e.FailingSince, Error: e.Error, Failures: e.Failures})
	}
	return out, nil
}

// dispatchWatch sends the ops alerts of the change watcher's source events not yet delivered
// (FR-WAT-01) and saves their cursor. It takes the store's delivery lock like dispatch.
func (a *alerter) dispatchWatch(ctx context.Context) (alert.Result, error) {
	evs, err := a.watchEvents()
	if err != nil || evs == nil {
		return alert.Result{}, err
	}
	lock, err := a.lock()
	if err != nil {
		return alert.Result{}, err
	}
	defer func() { _ = lock.Release() }()
	return a.dispatchWatchLocked(ctx, evs)
}

func (a *alerter) dispatchWatchLocked(ctx context.Context, evs []alert.WatchEvent) (alert.Result, error) {
	statePath := filepath.Join(a.store, fileWatchAlertState)
	st, err := alert.LoadState(statePath)
	if err != nil {
		return alert.Result{}, err
	}
	res, derr := a.dispatcher().DispatchWatch(ctx, evs, st)
	if res.Entries > 0 {
		if err := os.MkdirAll(a.store, 0o750); err != nil {
			return res, err
		}
		if err := alert.SaveState(statePath, st); err != nil {
			return res, err
		}
	}
	a.reportFailed(res)
	return res, derr
}

// reportFailed prints an ops line for each delivery that failed for good.
func (a *alerter) reportFailed(res alert.Result) {
	// A delivery that failed for good is an ops alert of its own: printed like an alert, kept in
	// the delivery history (emctl alerts history --state failed) and redeliverable.
	for _, f := range res.Failed {
		src := fmt.Sprintf("ledger entry %d", f.LedgerSeq)
		if f.Kind == alert.KindWatch {
			src = "change watcher source event"
		}
		fmt.Fprintf(a.out, "ALERT ops    delivery-failed %s  alert %s (%s, %s) was not delivered after %d attempt(s): %s; see emctl alerts history --state failed, then emctl alerts redeliver --delivery %s  [delivery %s]\n",
			f.Destination, f.AlertID, f.Kind, src, f.Attempts, attemptDetail(f.Last), f.DeliveryID, f.DeliveryID)
	}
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
	lock, err := a.lock()
	if err != nil {
		return alert.Result{}, err
	}
	defer func() { _ = lock.Release() }()
	st, err := alert.LoadState(statePath)
	if err != nil {
		return alert.Result{}, err
	}
	res, derr := a.dispatcher().Dispatch(ctx, l, st)
	if res.Entries > 0 {
		if err := alert.SaveState(statePath, st); err != nil {
			return res, err
		}
	}
	a.reportFailed(res)
	if derr != nil {
		return res, derr
	}
	// Then the change watcher's ops alerts, under the same lock.
	evs, err := a.watchEvents()
	if err != nil || evs == nil {
		return res, err
	}
	wres, werr := a.dispatchWatchLocked(ctx, evs)
	res.Entries += wres.Entries
	res.Sent += wres.Sent
	res.Filtered += wres.Filtered
	res.Attempts += wres.Attempts
	res.Failed = append(res.Failed, wres.Failed...)
	return res, werr
}

// lock takes the store's delivery lock (ADR-0014), held while the cursor or the delivery history
// is written.
func (a *alerter) lock() (*filelock.Lock, error) {
	p := filepath.Join(a.store, fileAlertState) + ".lock"
	lock, ok, err := filelock.TryAcquire(p)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("another process (%s) is delivering this store's alerts", filelock.Holder(p))
	}
	return lock, nil
}

// cmdAlerts delivers the alerts of every ledger entry recorded since the last delivery.
func cmdAlerts(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "history":
			return cmdAlertsHistory(args[1:], stdout, stderr)
		case "redeliver":
			return cmdAlertsRedeliver(ctx, args[1:], stdout, stderr)
		}
	}
	fs := flag.NewFlagSet("alerts", flag.ContinueOnError)
	fs.SetOutput(stderr)
	store := fs.String("store", ".em/store", "run store whose ledger is the alert source")
	watchDir := fs.String("watch-dir", "", "change watcher directory whose source failures are also alerted (default <store>/watch when it exists)")
	cfg := addAlertFlags(fs, "")
	dryRun := fs.Bool("dry-run", false, "print which routes each pending alert would go to; send nothing")
	test := fs.Bool("test", false, "send one delivery-test alert to every configured destination (routes included, whatever their filter) and report each; the ledger and cursor are not used")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: emctl alerts [--store DIR] [--watch-dir DIR] [--app-url URL] [--webhook URL] [--secret-env NAME] [--chat slack|teams] [--chat-url-env NAME] [--email-to ADDRS --email-from ADDR --smtp-addr HOST:PORT] [--routes FILE [--dry-run]] [--test] [--min-severity low] [--retries 3] [--retry-base 1s]\n       emctl alerts history [--store DIR] [--state delivered|pending|failed] [--delivery ID] [--attempts] [--json]\n       emctl alerts redeliver --delivery ID [--store DIR] [destination flags as above]")
		return errUsage
	}
	a, err := newAlerter(*store, cfg, stdout)
	if err != nil {
		return err
	}
	a.watchDir = defaultWatchDir(*store, *watchDir)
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
	fmt.Fprintf(stdout, "alerts: %d ledger entries and source events processed, %d alert(s) sent, %d below %s, %d delivery attempt(s), %d delivery(ies) failed for good\n",
		res.Entries, res.Sent, res.Filtered, a.min, res.Attempts, len(res.Failed))
	if errors.Is(err, alert.ErrLedgerReplaced) {
		return fmt.Errorf("%w; the ledger was rebuilt since alerts were last sent. Investigate before resetting %s", err, fileAlertState)
	}
	if errors.Is(err, alert.ErrSourceEventsReplaced) {
		return fmt.Errorf("%w; investigate before resetting %s", err, fileWatchAlertState)
	}
	if err == nil && len(res.Failed) > 0 {
		return fmt.Errorf("%d delivery(ies) failed for good; see emctl alerts history --state failed", len(res.Failed))
	}
	return err
}

// defaultWatchDir is the explicit watch directory, else <store>/watch when it exists, else none.
func defaultWatchDir(store, explicit string) string {
	if explicit != "" {
		return explicit
	}
	d := filepath.Join(store, "watch")
	if fi, err := os.Stat(d); err == nil && fi.IsDir() {
		return d
	}
	return ""
}
