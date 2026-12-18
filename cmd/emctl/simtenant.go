package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// A simulated tenant kept on disk (PRD F-CLI-01, F-SEED-07). `emctl seed`, `emctl collect` and
// `emctl reconcile` run in separate processes, so the simulated tenant they share is saved
// between them in a tenant directory:
//
//	<tenant>/tenant.json   the simulator's state (sim.Server.Snapshot)
//	<tenant>/runs.json     the run directories that seeded into each namespace and are not yet
//	                       reconciled (open runs), so a reset never removes data a run still needs
//	<tenant>/tenant.lock   held while a command uses the tenant: commands never interleave on it
//
// By default every run directory has its own tenant (<out>/tenant), as `emctl demo` seeds a fresh
// tenant each time. --tenant DIR shares one long-lived tenant between run directories, as a real
// test tenant is shared; namespaces and `emctl tenant reset` then keep it from filling up.
const (
	fileTenantState = "tenant.json"
	fileTenantRuns  = "runs.json"
	fileTenantLock  = "tenant.lock"
	// simTenantName is the tenant name of a new simulated tenant (the name `emctl demo` uses).
	simTenantName = "demo-tenant"
)

// simTenantStart is the simulated clock's start for a new tenant (as startSim).
var simTenantStart = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// tenantRuns is runs.json: namespace → IDs of run directories that seeded into it and have not
// been reconciled yet.
type tenantRuns struct {
	Format string              `json:"format"`
	Open   map[string][]string `json:"open"`
}

const tenantRunsFormat = "emctl-sim-tenant-runs/v1"

// diskTenant is an open tenant directory: locked, loaded and served on a loopback port.
type diskTenant struct {
	dir  string
	lock *filelock.Lock
	env  *simEnv
	runs tenantRuns
}

// openDiskTenant locks the tenant directory dir (waiting for another command to finish with it),
// loads its tenant, or creates a new one when create is true and dir holds none, and serves it on
// a loopback port. Call close or save afterwards.
func openDiskTenant(dir string, create bool) (*diskTenant, error) {
	if !create {
		if _, err := os.Stat(filepath.Join(dir, fileTenantState)); err != nil {
			return nil, fmt.Errorf("simulated tenant %s: %w", dir, err)
		}
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	lock, err := filelock.Acquire(filepath.Join(dir, fileTenantLock))
	if err != nil {
		return nil, fmt.Errorf("simulated tenant %s: %w", dir, err)
	}
	t := &diskTenant{dir: dir, lock: lock, runs: tenantRuns{Format: tenantRunsFormat, Open: map[string][]string{}}}
	srv, err := t.load(create)
	if err != nil {
		_ = lock.Release()
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = lock.Release()
		return nil, err
	}
	hs := &http.Server{Handler: srv, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = hs.Serve(ln) }()
	t.env = &simEnv{srv: srv, stop: func() { _ = hs.Close() },
		prov: &sim.Provider{BaseURL: "http://" + ln.Addr().String(), Client: &http.Client{Timeout: 30 * time.Second},
			Tenant: srv.Tenant(), MaxRetries: 3}}
	return t, nil
}

func (t *diskTenant) load(create bool) (*sim.Server, error) {
	b, err := os.ReadFile(filepath.Join(t.dir, fileTenantState))
	switch {
	case errors.Is(err, fs.ErrNotExist) && create:
		return sim.NewServer(simTenantName, sim.DefaultProfile(), simTenantStart), nil
	case err != nil:
		return nil, fmt.Errorf("simulated tenant %s: %w", t.dir, err)
	}
	srv, err := sim.RestoreServer(b)
	if err != nil {
		return nil, fmt.Errorf("simulated tenant %s: %w", t.dir, err)
	}
	rb, err := os.ReadFile(filepath.Join(t.dir, fileTenantRuns))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(rb, &t.runs); err != nil || t.runs.Format != tenantRunsFormat {
			return nil, fmt.Errorf("simulated tenant %s: %s is not a %s file", t.dir, fileTenantRuns, tenantRunsFormat)
		}
		if t.runs.Open == nil {
			t.runs.Open = map[string][]string{}
		}
	}
	return srv, nil
}

// close stops serving and releases the lock without saving: whatever the command did to the
// tenant is forgotten (a failed step leaves the tenant as it was).
func (t *diskTenant) close() {
	t.env.stop()
	_ = t.lock.Release()
}

// save writes the tenant and its open runs (each atomically), then closes it.
func (t *diskTenant) save() error {
	defer t.close()
	b, err := t.env.srv.Snapshot()
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(t.dir, fileTenantState), append(b, '\n')); err != nil {
		return err
	}
	for ns, ids := range t.runs.Open {
		if len(ids) == 0 {
			delete(t.runs.Open, ns)
		}
	}
	rb, err := json.MarshalIndent(t.runs, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(t.dir, fileTenantRuns), append(rb, '\n'))
}

// openRun records that run directory id seeded into namespace ns; doneRun forgets it.
func (t *diskTenant) openRun(ns, id string) {
	if !slices.Contains(t.runs.Open[ns], id) {
		t.runs.Open[ns] = append(t.runs.Open[ns], id)
		sort.Strings(t.runs.Open[ns])
	}
}

func (t *diskTenant) doneRun(ns, id string) {
	t.runs.Open[ns] = slices.DeleteFunc(t.runs.Open[ns], func(s string) bool { return s == id })
}

// removable splits namespaces into those that may be removed and those that still have open runs.
func (t *diskTenant) removable(names []string) (ok, busy []string) {
	for _, n := range names {
		if len(t.runs.Open[n]) > 0 {
			busy = append(busy, n)
		} else {
			ok = append(ok, n)
		}
	}
	return ok, busy
}

// rotate removes every namespace except the newest keep ones (by first use) and the namespaces
// with open runs; keep < 1 removes nothing. It returns what was removed.
func (t *diskTenant) rotate(keep int) sim.ResetReport {
	if keep < 1 {
		return sim.ResetReport{Namespaces: []string{}}
	}
	ns := t.env.srv.Namespaces()
	var old []string
	for i, n := range ns {
		if i < len(ns)-keep {
			old = append(old, n.Name)
		}
	}
	drop, _ := t.removable(old)
	return t.env.srv.RemoveNamespaces(drop)
}
