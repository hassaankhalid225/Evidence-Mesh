package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

const tenantUsage = `usage: emctl tenant list  --tenant DIR [--json]
       emctl tenant reset --tenant DIR (--namespace NS... | --keep N | --all) [--force]

A simulated tenant directory (written by emctl seed / emctl run; default <run dir>/tenant) holds
seeded data in namespaces: one per run directory with --rotate run (the default), or one per UTC
day, week or month (PRD F-SEED-07). list shows each namespace with its containers, items and
the run directories that seeded into it and are not yet reconciled. reset removes namespaces:
their containers, items, and the blobs only they used. The evidence packs, captures and drift
ledger are never touched: they are the history, and a reset tenant does not change them.

  --namespace NS  remove this namespace (repeatable)
  --keep N        remove every namespace except the newest N (by first use)
  --all           remove every namespace
  --force         also remove namespaces with runs not yet reconciled (those runs then cannot be
                  completed: their containers are gone, so collect fails)

Simulator only: a reset of a live test tenant is not built (docs/user-guide/RUN_STEPS.md).`

func cmdTenant(_ context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) < 1 {
		fmt.Fprintln(stderr, tenantUsage)
		return errUsage
	}
	fs := flag.NewFlagSet("tenant "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, tenantUsage) }
	dir := fs.String("tenant", "", "simulated tenant directory")
	switch args[0] {
	case "list":
		asJSON := fs.Bool("json", false, "print JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *dir == "" || fs.NArg() != 0 {
			fmt.Fprintln(stderr, tenantUsage)
			return errUsage
		}
		return tenantList(*dir, *asJSON, stdout)
	case "reset":
		var names stringList
		fs.Var(&names, "namespace", "namespace to remove (repeatable)")
		keep := fs.Int("keep", -1, "keep only the newest N namespaces")
		all := fs.Bool("all", false, "remove every namespace")
		force := fs.Bool("force", false, "also remove namespaces with runs not yet reconciled")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		chosen := 0
		for _, set := range []bool{len(names) > 0, *keep >= 0, *all} {
			if set {
				chosen++
			}
		}
		if *dir == "" || fs.NArg() != 0 || chosen != 1 {
			fmt.Fprintln(stderr, tenantUsage)
			return errUsage
		}
		return tenantReset(*dir, names, *keep, *all, *force, stdout)
	}
	fmt.Fprintln(stderr, tenantUsage)
	return errUsage
}

// tenantNamespace is one row of `emctl tenant list`.
type tenantNamespace struct {
	sim.NamespaceInfo
	OpenRuns []string `json:"openRuns"`
}

func tenantList(dir string, asJSON bool, stdout io.Writer) error {
	tn, err := openDiskTenant(dir, false)
	if err != nil {
		return err
	}
	defer tn.close()
	rows := []tenantNamespace{}
	for _, ns := range tn.env.srv.Namespaces() {
		rows = append(rows, tenantNamespace{NamespaceInfo: ns, OpenRuns: append([]string{}, tn.runs.Open[ns.Name]...)})
	}
	if asJSON {
		b, err := json.MarshalIndent(map[string]any{"tenant": tn.env.srv.Tenant(), "namespaces": rows}, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(stdout, "%s\n", b)
		return err
	}
	fmt.Fprintf(stdout, "tenant %s (%s): %d namespace(s)\n", tn.env.srv.Tenant(), dir, len(rows))
	for _, r := range rows {
		name := r.Name
		if name == "" {
			name = "(none)"
		}
		open := "-"
		if len(r.OpenRuns) > 0 {
			open = strings.Join(r.OpenRuns, ", ")
		}
		fmt.Fprintf(stdout, "  %-24s %4d container(s) %5d item(s)  runs not yet reconciled: %s\n", name, r.Containers, r.Items, open)
	}
	return nil
}

func tenantReset(dir string, names []string, keep int, all, force bool, stdout io.Writer) error {
	tn, err := openDiskTenant(dir, false)
	if err != nil {
		return err
	}
	saved := false
	defer func() {
		if !saved {
			tn.close()
		}
	}()
	have := tn.env.srv.Namespaces()
	var target []string
	switch {
	case all:
		for _, ns := range have {
			target = append(target, ns.Name)
		}
	case keep >= 0:
		for i, ns := range have {
			if i < len(have)-keep {
				target = append(target, ns.Name)
			}
		}
	default:
		for _, n := range names {
			if !slices.ContainsFunc(have, func(ns sim.NamespaceInfo) bool { return ns.Name == n }) {
				return fmt.Errorf("tenant %s has no namespace %q (see emctl tenant list)", dir, n)
			}
			target = append(target, n)
		}
	}
	drop, busy := tn.removable(target)
	if len(busy) > 0 && !force {
		return errors.New("namespace(s) " + strings.Join(busy, ", ") + " still have runs that are not reconciled (emctl tenant list); " +
			"reconcile them first, or use --force (those runs then cannot be completed)")
	}
	if force {
		drop = target
		for _, n := range busy {
			delete(tn.runs.Open, n)
		}
	}
	rep := tn.env.srv.RemoveNamespaces(drop)
	saved = true
	if err := tn.save(); err != nil {
		return err
	}
	if len(rep.Namespaces) == 0 {
		fmt.Fprintf(stdout, "reset    nothing to remove in %s\n", dir)
		return nil
	}
	fmt.Fprintf(stdout, "reset    removed namespace(s) %s: %d container(s), %d item(s), %d blob(s); evidence packs and ledger untouched\n",
		strings.Join(displayNamespaces(rep.Namespaces), ", "), rep.Containers, rep.Items, rep.Blobs)
	return nil
}

func displayNamespaces(ns []string) []string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = n
		if n == "" {
			out[i] = "(none)"
		}
	}
	return out
}
