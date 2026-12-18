package sim

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"time"
)

// SnapshotFormat names the JSON format of a simulated tenant saved by Server.Snapshot.
const SnapshotFormat = "evidencemesh-sim-tenant/v1"

// NamespacePattern is what a seed namespace may look like: lower-case letters, digits, ".", "_"
// and "-", starting with a letter or digit, at most 64 characters.
var NamespacePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// snapshot is the saved state of a Server. Every collection in it is in a fixed order (maps are
// written by encoding/json in key order), so saving the same tenant twice gives the same bytes.
type snapshot struct {
	Format  string    `json:"format"`
	Tenant  string    `json:"tenant"`
	Profile Profile   `json:"profile"`
	Clock   time.Time `json:"clock"`
	Seq     int       `json:"seq"`
	Writes  int       `json:"writes"`
	Reqs    int       `json:"reqs"`
	Listed  []string  `json:"listed"`
	// Namespace is the seed namespace new containers are created in; Namespaces lists every
	// namespace that holds or held containers, in the order each was first used.
	Namespace  string            `json:"namespace"`
	Namespaces []string          `json:"namespaces"`
	Containers []snapContainer   `json:"containers"`
	Items      []*item           `json:"items"`
	Blobs      map[string][]byte `json:"blobs"`
}

type snapContainer struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	Namespace string   `json:"namespace"`
	Order     []string `json:"order"`
	Created   int      `json:"created"`
}

// Snapshot saves the whole tenant (behaviour profile, deterministic clock and ID sequence,
// request counters, containers, items, blobs and seed namespaces) as JSON, so a later process
// can continue with RestoreServer exactly where this one stopped: `emctl seed`, `emctl collect`
// and `emctl reconcile` share one simulated tenant this way (PRD F-CLI-01). The visibility clock
// is not saved; a restored server uses the wall clock.
func (s *Server) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sn := snapshot{Format: SnapshotFormat, Tenant: s.tenant, Profile: s.profile, Clock: s.clock, Seq: s.seq, Writes: s.writes,
		Reqs: s.reqs, Listed: []string{}, Namespace: s.namespace, Namespaces: append([]string{}, s.namespaces...),
		Containers: []snapContainer{}, Items: []*item{}, Blobs: s.blobs}
	for id, ok := range s.listed {
		if ok {
			sn.Listed = append(sn.Listed, id)
		}
	}
	sort.Strings(sn.Listed)
	for _, c := range s.conts {
		sn.Containers = append(sn.Containers, snapContainer{ID: c.ID, Name: c.Name, Kind: c.Kind, Namespace: c.Namespace,
			Order: append([]string{}, c.order...), Created: c.created})
	}
	sort.Slice(sn.Containers, func(i, j int) bool { return sn.Containers[i].ID < sn.Containers[j].ID })
	for _, it := range s.items {
		sn.Items = append(sn.Items, it)
	}
	sort.Slice(sn.Items, func(i, j int) bool { return sn.Items[i].ID < sn.Items[j].ID })
	return json.MarshalIndent(sn, "", " ")
}

// RestoreServer rebuilds a tenant saved by Snapshot. Unknown fields, another format and
// references to containers that do not exist are refused.
func RestoreServer(b []byte) (*Server, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var sn snapshot
	if err := dec.Decode(&sn); err != nil {
		return nil, fmt.Errorf("sim: tenant snapshot: %w", err)
	}
	if sn.Format != SnapshotFormat {
		return nil, fmt.Errorf("sim: tenant snapshot format %q, want %q", sn.Format, SnapshotFormat)
	}
	if sn.Tenant == "" {
		return nil, errors.New("sim: tenant snapshot names no tenant")
	}
	s := NewServer(sn.Tenant, sn.Profile, sn.Clock)
	s.seq, s.writes, s.reqs = sn.Seq, sn.Writes, sn.Reqs
	s.namespace, s.namespaces = sn.Namespace, append([]string(nil), sn.Namespaces...)
	for _, id := range sn.Listed {
		s.listed[id] = true
	}
	for _, c := range sn.Containers {
		s.conts[c.ID] = &container{ID: c.ID, Name: c.Name, Kind: c.Kind, Namespace: c.Namespace, order: c.Order, created: c.Created}
	}
	for _, it := range sn.Items {
		if it == nil || it.ID == "" {
			return nil, errors.New("sim: tenant snapshot has an item without an ID")
		}
		if _, ok := s.conts[it.Container]; !ok {
			return nil, fmt.Errorf("sim: tenant snapshot: item %s is in unknown container %s", it.ID, it.Container)
		}
		if it.Fields == nil {
			it.Fields = map[string]string{}
		}
		s.items[it.ID] = it
	}
	for _, c := range s.conts {
		for _, id := range c.order {
			if _, ok := s.items[id]; !ok {
				return nil, fmt.Errorf("sim: tenant snapshot: container %s lists unknown item %s", c.ID, id)
			}
		}
	}
	if sn.Blobs != nil {
		s.blobs = sn.Blobs
	}
	return s, nil
}

// SetNamespace makes every container created from now on belong to seed namespace ns (empty: no
// namespace). Namespaces let a long-lived tenant rotate its seeded data (PRD F-SEED-07): each run
// or period seeds into a new namespace, and RemoveNamespaces deletes old ones. A namespace is a
// simulator control, like SetProfile; it is not part of the API and changes no response.
func (s *Server) SetNamespace(ns string) error {
	if ns != "" && !NamespacePattern.MatchString(ns) {
		return fmt.Errorf("sim: namespace %q must match %s", ns, NamespacePattern)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.namespace = ns
	return nil
}

// NamespaceInfo describes one seed namespace of a tenant.
type NamespaceInfo struct {
	Name       string `json:"name"`
	Containers int    `json:"containers"`
	Items      int    `json:"items"`
}

// Namespaces lists the tenant's seed namespaces that hold containers, in the order each was
// first used ("" is containers created without a namespace, listed first if there are any).
func (s *Server) Namespaces() []NamespaceInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	counts := map[string]*NamespaceInfo{}
	for _, c := range s.conts {
		ni := counts[c.Namespace]
		if ni == nil {
			ni = &NamespaceInfo{Name: c.Namespace}
			counts[c.Namespace] = ni
		}
		ni.Containers++
	}
	for _, it := range s.items {
		if c, ok := s.conts[it.Container]; ok {
			counts[c.Namespace].Items++
		}
	}
	var out []NamespaceInfo
	if ni := counts[""]; ni != nil {
		out = append(out, *ni)
	}
	for _, ns := range s.namespaces {
		if ni := counts[ns]; ni != nil {
			out = append(out, *ni)
		}
	}
	return out
}

// ResetReport says what RemoveNamespaces removed.
type ResetReport struct {
	Namespaces []string `json:"namespaces"`
	Containers int      `json:"containers"`
	Items      int      `json:"items"`
	Blobs      int      `json:"blobs"`
}

// RemoveNamespaces deletes every container of the given seed namespaces with every item in it
// (deleted, moved-in and reply items included), then every blob no remaining item, version or
// attachment refers to. It is the simulator's tenant reset (PRD F-SEED-07): the tenant forgets
// the seeded data; evidence packs and the drift ledger, which hold the history, are not touched.
// The ID sequence and the clock go on, so new IDs never repeat removed ones.
func (s *Server) RemoveNamespaces(names []string) ResetReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	drop := map[string]bool{}
	for _, n := range names {
		drop[n] = true
	}
	rep := ResetReport{Namespaces: []string{}}
	for _, ns := range append([]string{""}, s.namespaces...) {
		if drop[ns] {
			rep.Namespaces = append(rep.Namespaces, ns)
		}
	}
	for id, c := range s.conts {
		if !drop[c.Namespace] {
			continue
		}
		delete(s.conts, id)
		delete(s.listed, id)
		rep.Containers++
	}
	for id, it := range s.items {
		if _, ok := s.conts[it.Container]; !ok {
			delete(s.items, id)
			rep.Items++
		}
	}
	keep := map[string]bool{}
	mark := func(f map[string]string) {
		if h := f["sha256"]; h != "" {
			keep[h] = true
		}
	}
	for _, it := range s.items {
		mark(it.Fields)
		for _, h := range it.History {
			mark(h)
		}
		for _, c := range it.Children {
			mark(c.Fields)
		}
	}
	for h := range s.blobs {
		if !keep[h] {
			delete(s.blobs, h)
			rep.Blobs++
		}
	}
	var left []string
	for _, ns := range s.namespaces {
		if !drop[ns] {
			left = append(left, ns)
		}
	}
	s.namespaces = left
	return rep
}
