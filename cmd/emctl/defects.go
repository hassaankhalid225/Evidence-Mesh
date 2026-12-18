package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/campaign"
	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/faults"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

func cmdDefects(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("defects", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fixtures := fs.String("fixtures", "fixtures/sim", "directory of fixture sets")
	out := fs.String("out", ".em/defects", "output directory for report.json and report.md")
	trials := fs.Int("trials", 5, "trials per item defect per set (deterministic seeds)")
	minRate := fs.Float64("min-rate", 0.95, "fail if the detection rate is below this")
	if err := fs.Parse(args); err != nil {
		return err
	}
	sets, err := loadSets(*fixtures)
	if err != nil {
		return err
	}
	env, err := startSim("defect-tenant", sim.DefaultProfile())
	if err != nil {
		return err
	}
	defer env.stop()
	store := capture.NewMemory()
	var all []faults.Trial
	for _, s := range sets {
		name := s.Metadata.Name
		_, gt, err := campaign.Seed(ctx, env.prov, s, store, time.Now)
		if err != nil {
			return fmt.Errorf("seed %s: %w", name, err)
		}
		rec, err := simRecipe(s)
		if err != nil {
			return err
		}
		clean, err := env.prov.Collect(ctx, gt, rec, store)
		if err != nil {
			return err
		}
		all = append(all, faults.RunItemSuite(name, gt, clean, *trials)...)
		tt, err := faults.RunTransportSuite(name, gt, clean, faults.SimShape, reconcile.Options{}, func(w provider.TransportWrapper) (*provider.Collection, error) {
			p := *env.prov
			c := *env.prov.Client
			c.Transport = w(transportOrDefault(c.Transport))
			p.Client = &c
			return p.Collect(ctx, gt, rec, store)
		})
		if err != nil {
			return err
		}
		all = append(all, tt...)
	}
	rep := faults.Summarise(all)
	if err := os.MkdirAll(*out, 0o750); err != nil {
		return err
	}
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*out, "report.json"), b, 0o600); err != nil {
		return err
	}
	md := rep.Markdown()
	if err := os.WriteFile(filepath.Join(*out, "report.md"), []byte(md), 0o600); err != nil {
		return err
	}
	fmt.Fprint(stdout, md)
	if rep.DetectionRate < *minRate {
		return fmt.Errorf("detection rate %.2f%% below required %.2f%%", 100*rep.DetectionRate, 100**minRate)
	}
	if rep.FalseAlarms > 0 {
		return fmt.Errorf("%d control false alarms", rep.FalseAlarms)
	}
	return nil
}
