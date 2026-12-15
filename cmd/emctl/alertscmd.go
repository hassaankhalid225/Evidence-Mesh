package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hassaankhalid225/evidence-mesh/internal/alert"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
)

// fileAlertState is the alert delivery cursor inside a run store.
const fileAlertState = "alerts.state.json"

// defaultSecretEnv names the environment variable holding the webhook secret. The secret is
// never taken from a flag (flags show up in process lists and shell history).
const defaultSecretEnv = "EVIDENCEMESH_ALERT_SECRET"

// alertConfig is the alert part of `emctl alerts` and `emctl schedule`.
type alertConfig struct {
	webhook, secretEnv, minSeverity *string
}

func addAlertFlags(fs *flag.FlagSet, prefix string) alertConfig {
	return alertConfig{
		webhook:     fs.String(prefix+"webhook", "", "POST alerts as signed JSON to this https URL (http only to loopback)"),
		secretEnv:   fs.String(prefix+"secret-env", defaultSecretEnv, "environment variable holding the webhook's shared secret (at least 32 bytes)"),
		minSeverity: fs.String(prefix+"min-severity", "low", "send alerts of at least this severity: info, low, medium or high"),
	}
}

// alerter delivers a run store's alerts.
type alerter struct {
	store string
	min   alert.Severity
	sinks []alert.Sink
}

// newAlerter builds the sinks: always a text line on out, plus the webhook when configured.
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
	return a, nil
}

// dispatch sends the alerts of ledger entries not yet delivered and saves the cursor.
func (a *alerter) dispatch(ctx context.Context) (alert.Result, error) {
	l, err := drift.LoadFile(bundle.Store{Root: a.store}.LedgerPath(), drift.DefaultPolicy)
	if err != nil {
		return alert.Result{}, fmt.Errorf("ledger: %w", err)
	}
	statePath := filepath.Join(a.store, fileAlertState)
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
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: emctl alerts [--store DIR] [--webhook URL] [--secret-env NAME] [--min-severity low]")
		return errUsage
	}
	a, err := newAlerter(*store, cfg, stdout)
	if err != nil {
		return err
	}
	res, err := a.dispatch(ctx)
	fmt.Fprintf(stdout, "alerts: %d ledger entries processed, %d alert(s) sent, %d below %s\n", res.Entries, res.Sent, res.Filtered, a.min)
	if errors.Is(err, alert.ErrLedgerReplaced) {
		return fmt.Errorf("%w; the ledger was rebuilt since alerts were last sent. Investigate before resetting %s", err, fileAlertState)
	}
	return err
}
