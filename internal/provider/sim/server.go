// Package sim is EvidenceMesh's offline simulated provider: an in-memory SaaS tenant with a small
// REST API, plus a Seeder and Collector that talk to it over real HTTP.
//
// It exists so the whole pipeline (seed → collect → reconcile → sign → verify) can be tested and
// demonstrated without credentials. Its behaviour is controlled by a Profile, which lets tests and
// demos emulate a provider *changing* (e.g. no longer exposing edit history, truncating timestamps,
// an off-by-one at page boundaries). It never claims to imitate any real provider exactly.
package sim

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Profile describes simulated provider behaviour. The zero value is not useful; start from
// DefaultProfile and change fields.
type Profile struct {
	Name           string        `json:"name"`
	MaxPageSize    int           `json:"maxPageSize"`
	ExposeEditFlag bool          `json:"exposeEditFlag"`
	ExposeHistory  bool          `json:"exposeHistory"`
	DeletedVisible bool          `json:"deletedVisible"` // includeDeleted=true returns deleted items
	TimePrecision  time.Duration `json:"timePrecision"`  // timestamps are truncated on output
	// SettleOps makes new items invisible to listings until this many further API requests
	// (reads included) have happened — emulates search-index / eventual-consistency delay.
	SettleOps int `json:"settleOps"`
	// Regressions that a real provider might ship:
	DropLastOfFullPage bool   `json:"dropLastOfFullPage"` // off-by-one: last item of every full page lost
	ReactionsDropped   bool   `json:"reactionsDropped"`   // reactions no longer returned
	BodyTruncateAt     int    `json:"bodyTruncateAt"`     // >0: mail bodies truncated to N bytes
	TimezoneShiftHours int    `json:"timezoneShiftHours"` // sentAt rendered with a wrong offset
	APIVersion         string `json:"apiVersion"`
	// Tenant-side data loss after seeding (not a collection regression): a lost item is gone
	// from the tenant, so listings, reads by ID and every other operation on it behave as if it
	// never existed. It exercises seed verification (PRD FR-SEED-02, SEED_INCOMPLETE).
	//
	// LostItemsPerContainer loses the first N items created in each container (by creation
	// order in the container the item was created in); LostItemID loses exactly that item.
	LostItemsPerContainer int    `json:"lostItemsPerContainer,omitempty"`
	LostItemID            string `json:"lostItemId,omitempty"`
	// LostAtFirstListing loses the first N items created in each container from the tenant when
	// the first listing request for the container they are in arrives: the items are still there
	// for the seed read-back before collection and gone during and after it. It exercises the stability re-read (PRD
	// FR-SEED-05, tenant-instability-suspected).
	LostAtFirstListing int `json:"lostAtFirstListing,omitempty"`
	// VisibilityDelay hides each new item from reads by ID and from listings until this long
	// after it was created, by the server's visibility clock (SetVisibilityClock; default the
	// wall clock). It emulates eventual consistency for the seed read-back's settle window
	// (PRD FR-SEED-02). Writes to the item work at once. Zero: items are visible at once.
	VisibilityDelay time.Duration `json:"visibilityDelay,omitempty"`
	// SilentListingCap > 0 is a silent cap (PRD F-FIX-04): one listing of a container returns at
	// most this many items in total, across all its pages (the oldest first, in listing order),
	// and nothing signals the rest: no next cursor, no error, and a total that agrees with what
	// is returned. Only a count against ground truth shows it (COMP-001 per item not returned).
	// Reads by ID are unaffected.
	SilentListingCap int `json:"silentListingCap,omitempty"`
	// ExtraScopes are granted by the token endpoint on top of a role's declared scopes, and
	// WithheldScopes are left out of them (role name → scopes). They emulate a misconfigured
	// identity for the scope manifest check (PRD FR-SEED-04, SCOPE_EXCESS); they change nothing
	// else, because the simulator's API does not enforce scopes.
	ExtraScopes    map[string][]string `json:"extraScopes,omitempty"`
	WithheldScopes map[string][]string `json:"withheldScopes,omitempty"`
	// ExportDropsNewest makes the export path (GET /api/containers/{id}/export, the simulator's
	// second official path) silently omit the most recently created item of every container,
	// with a total that agrees with what is returned; the listing still returns it. It emulates
	// one official path losing an item another path returns (dual-path runs, ADR-0017).
	ExportDropsNewest bool `json:"exportDropsNewest,omitempty"`
}

// DefaultProfile is the "correct" behaviour baseline.
func DefaultProfile() Profile {
	return Profile{
		Name: "baseline", MaxPageSize: 100, ExposeEditFlag: true, ExposeHistory: true,
		DeletedVisible: true, TimePrecision: time.Millisecond, APIVersion: "sim-2026-01",
	}
}

// Server is an in-memory tenant.
type Server struct {
	mu      sync.Mutex
	profile Profile
	tenant  string
	clock   time.Time
	seq     int
	writes  int
	reqs    int              // every API request, reads included (drives eventual-consistency emulation)
	listed  map[string]bool  // container IDs a listing request has been served for (LostAtFirstListing)
	wallNow func() time.Time // visibility clock (VisibilityDelay)
	conts   map[string]*container
	items   map[string]*item
	blobs   map[string][]byte
	// namespace is the seed namespace new containers get (SetNamespace); namespaces lists every
	// namespace used, in the order each was first used (snapshot.go, PRD F-SEED-07).
	namespace  string
	namespaces []string
}

type container struct {
	ID, Name, Kind string
	Namespace      string   // seed namespace the container was created in (SetNamespace)
	order          []string // item IDs in creation order
	created        int      // items ever created in this container
}

type item struct {
	ID        string
	Kind      string
	Container string
	ParentID  string
	Fields    map[string]string
	History   []map[string]string
	Edited    bool
	EditedAt  time.Time
	Deleted   bool
	DeletedAt time.Time
	CreatedAt time.Time
	VisibleAt int // request counter at which the item becomes listable
	// CreatedWall is the visibility-clock time of creation (VisibilityDelay).
	CreatedWall time.Time
	// CreatedIndex is the item's zero-based creation index in the container it was created in.
	CreatedIndex int
	Children     []*child
}

type child struct {
	ID     string
	Kind   string
	Fields map[string]string
}

// NewServer creates a tenant with a deterministic clock starting at start.
func NewServer(tenant string, p Profile, start time.Time) *Server {
	return &Server{
		profile: p, tenant: tenant, clock: start.UTC(),
		conts: map[string]*container{}, items: map[string]*item{}, blobs: map[string][]byte{}, wallNow: time.Now,
		listed: map[string]bool{},
	}
}

// SetVisibilityClock sets the clock VisibilityDelay is measured with (tests inject a fake one).
func (s *Server) SetVisibilityClock(now func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wallNow = now
}

// settling reports whether the item is still hidden by VisibilityDelay.
func (s *Server) settling(it *item) bool {
	return s.profile.VisibilityDelay > 0 && s.wallNow().Before(it.CreatedWall.Add(s.profile.VisibilityDelay))
}

// SetProfile changes behaviour (simulates the provider shipping a change).
func (s *Server) SetProfile(p Profile) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.profile = p
}

// Tenant returns the tenant's name.
func (s *Server) Tenant() string { return s.tenant }

// Profile returns the current behaviour profile.
func (s *Server) Profile() Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.profile
}

// newID returns a deterministic, opaque identifier.
func (s *Server) newID(prefix string) string {
	s.seq++
	h := sha256.Sum256([]byte(s.tenant + "/" + strconv.Itoa(s.seq)))
	return prefix + "_" + hex.EncodeToString(h[:8])
}

func (s *Server) tick() time.Time {
	s.clock = s.clock.Add(1517 * time.Millisecond) // odd step so sub-second parts are exercised
	s.writes++
	return s.clock
}

// ServeHTTP implements the simulated REST API (JSON over HTTP):
//
//	POST   /api/containers                         {name, kind} → {id}
//	POST   /api/containers/{cid}/items             {kind, parentId, fields, children[]} → item
//	GET    /api/items/{id}                         item + containerId (read back by ID; 404 when absent)
//	PATCH  /api/items/{id}                         {fields} → item (edit)
//	DELETE /api/items/{id}                         soft delete
//	POST   /api/items/{id}/restore
//	POST   /api/items/{id}/move                    {containerId}
//	POST   /api/items/{id}/children                {kind, fields, content}
//	DELETE /api/items/{id}/children/{childId}
//	GET    /api/containers/{cid}/items?limit=&cursor=&includeDeleted=&includeHistory=
//	GET    /api/containers/{cid}/export?includeDeleted=&includeHistory=   (every item, one response)
//	GET    /api/blobs/{sha256}
//	POST   /oauth/token                            form grant_type, role → {access_token, scope, …}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == tokenPath {
		s.serveToken(w, r) // not an API request: SettleOps counts API requests only
		return
	}
	s.reqs++
	w.Header().Set("X-Sim-Api-Version", s.profile.APIVersion)
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 2 || parts[0] != "api" {
		httpErr(w, http.StatusNotFound, "not found")
		return
	}
	switch {
	case r.Method == http.MethodPost && len(parts) == 2 && parts[1] == "containers":
		s.createContainer(w, r)
	case r.Method == http.MethodPost && len(parts) == 4 && parts[1] == "containers" && parts[3] == "items":
		s.createItem(w, r, parts[2])
	case r.Method == http.MethodGet && len(parts) == 4 && parts[1] == "containers" && parts[3] == "items":
		s.listItems(w, r, parts[2])
	case r.Method == http.MethodGet && len(parts) == 4 && parts[1] == "containers" && parts[3] == "export":
		s.exportItems(w, r, parts[2])
	case len(parts) >= 3 && parts[1] == "items":
		s.itemOp(w, r, parts[2:])
	case r.Method == http.MethodGet && len(parts) == 3 && parts[1] == "blobs":
		b, ok := s.blobs[parts[2]]
		if !ok {
			httpErr(w, http.StatusNotFound, "no blob")
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(b)
	default:
		httpErr(w, http.StatusNotFound, "no route")
	}
}

func httpErr(w http.ResponseWriter, code int, msg string) {
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 32<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func (s *Server) createContainer(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name, Kind string }
	if err := decode(r, &req); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	c := &container{ID: s.newID("c"), Name: req.Name, Kind: req.Kind, Namespace: s.namespace}
	s.conts[c.ID] = c
	if c.Namespace != "" && !slices.Contains(s.namespaces, c.Namespace) {
		s.namespaces = append(s.namespaces, c.Namespace)
	}
	s.tick()
	_ = json.NewEncoder(w).Encode(map[string]string{"id": c.ID})
}

type childReq struct {
	Kind    string            `json:"kind"`
	Fields  map[string]string `json:"fields"`
	Content *string           `json:"content,omitempty"` // nil = no content; "" = empty file
}

func (s *Server) addChild(it *item, cr childReq) {
	f := copyFields(cr.Fields)
	if cr.Content != nil {
		f["sha256"], f["size"] = s.putBlob(*cr.Content)
	}
	it.Children = append(it.Children, &child{ID: s.newID("ch"), Kind: cr.Kind, Fields: f})
}

func (s *Server) createItem(w http.ResponseWriter, r *http.Request, cid string) {
	c, ok := s.conts[cid]
	if !ok {
		httpErr(w, http.StatusNotFound, "no container")
		return
	}
	var req struct {
		Kind     string            `json:"kind"`
		ParentID string            `json:"parentId"`
		Fields   map[string]string `json:"fields"`
		Content  *string           `json:"content"`
		Children []childReq        `json:"children"`
	}
	if err := decode(r, &req); err != nil {
		httpErr(w, http.StatusBadRequest, err.Error())
		return
	}
	now := s.tick()
	it := &item{
		ID: s.newID("i"), Kind: req.Kind, Container: cid, ParentID: req.ParentID,
		Fields: copyFields(req.Fields), CreatedAt: now, VisibleAt: s.reqs + s.profile.SettleOps,
		CreatedIndex: c.created, CreatedWall: s.wallNow(),
	}
	c.created++
	if req.Content != nil {
		it.Fields["sha256"], it.Fields["size"] = s.putBlob(*req.Content)
	}
	switch req.Kind { // server-assigned fields
	case "mail.message":
		it.Fields["receivedAt"] = fmtTime(now, s.profile.TimePrecision)
		it.Fields["messageId"] = "<" + it.ID + "@sim.evidencemesh.test>"
	case "chat.message":
		it.Fields["postedAt"] = fmtTime(now, s.profile.TimePrecision)
	case "file.document":
		it.Fields["modifiedAt"] = fmtTime(now, s.profile.TimePrecision)
	}
	for _, cr := range req.Children {
		s.addChild(it, cr)
	}
	s.items[it.ID] = it
	c.order = append(c.order, it.ID)
	_ = json.NewEncoder(w).Encode(s.render(it, true))
}

// lost reports whether the profile says the item was lost from the tenant after seeding.
func (s *Server) lost(it *item) bool {
	return it.CreatedIndex < s.profile.LostItemsPerContainer || (s.profile.LostItemID != "" && it.ID == s.profile.LostItemID) ||
		(s.listed[it.Container] && it.CreatedIndex < s.profile.LostAtFirstListing)
}

// readBack is the response of GET /api/items/{id}: the item as listings render it, plus the ID of
// the container it is in now (listings are per container, so they do not carry it).
type readBack struct {
	wireItem
	ContainerID string `json:"containerId"`
}

func (s *Server) itemOp(w http.ResponseWriter, r *http.Request, p []string) {
	it, ok := s.items[p[0]]
	if !ok || s.lost(it) {
		httpErr(w, http.StatusNotFound, "no item")
		return
	}
	switch {
	case r.Method == http.MethodGet && len(p) == 1:
		// A read by ID is a different path from listing: deleted items are returned (flagged)
		// whatever DeletedVisible says, and items still settling by SettleOps are returned too.
		// Items hidden by VisibilityDelay are not (eventual consistency of the whole tenant).
		if s.settling(it) {
			httpErr(w, http.StatusNotFound, "no item")
			return
		}
		_ = json.NewEncoder(w).Encode(readBack{wireItem: s.render(it, true), ContainerID: it.Container})
		return
	case r.Method == http.MethodPatch && len(p) == 1:
		var req struct {
			Fields  map[string]string `json:"fields"`
			Content *string           `json:"content"`
			Version bool              `json:"version"`
		}
		if err := decode(r, &req); err != nil {
			httpErr(w, http.StatusBadRequest, err.Error())
			return
		}
		now := s.tick()
		it.History = append(it.History, copyFields(it.Fields))
		for k, v := range req.Fields {
			it.Fields[k] = v
		}
		if req.Content != nil {
			it.Fields["sha256"], it.Fields["size"] = s.putBlob(*req.Content)
		}
		if req.Version {
			s.addChild(it, childReq{Kind: "file.version", Fields: map[string]string{"sha256": it.Fields["sha256"], "size": it.Fields["size"]}})
			it.Fields["modifiedAt"] = fmtTime(now, s.profile.TimePrecision)
		} else {
			it.Edited, it.EditedAt = true, now
		}
	case r.Method == http.MethodDelete && len(p) == 1:
		it.Deleted, it.DeletedAt = true, s.tick()
	case r.Method == http.MethodPost && len(p) == 2 && p[1] == "restore":
		it.Deleted = false
		s.tick()
	case r.Method == http.MethodPost && len(p) == 2 && p[1] == "move":
		var req struct {
			ContainerID string `json:"containerId"`
		}
		if err := decode(r, &req); err != nil {
			httpErr(w, http.StatusBadRequest, err.Error())
			return
		}
		dst, ok := s.conts[req.ContainerID]
		if !ok {
			httpErr(w, http.StatusNotFound, "no container")
			return
		}
		src := s.conts[it.Container]
		src.order = remove(src.order, it.ID)
		dst.order = append(dst.order, it.ID)
		it.Container = dst.ID
		s.tick()
	case r.Method == http.MethodPost && len(p) == 2 && p[1] == "children":
		var req childReq
		if err := decode(r, &req); err != nil {
			httpErr(w, http.StatusBadRequest, err.Error())
			return
		}
		s.addChild(it, req)
		s.tick()
	case r.Method == http.MethodDelete && len(p) == 3 && p[1] == "children":
		for i, c := range it.Children {
			if c.ID == p[2] {
				it.Children = append(it.Children[:i], it.Children[i+1:]...)
				break
			}
		}
		s.tick()
	default:
		httpErr(w, http.StatusMethodNotAllowed, "unsupported")
		return
	}
	_ = json.NewEncoder(w).Encode(s.render(it, true))
}

// wireItem is the simulated API's JSON representation (deliberately not the canonical model, so
// the collector's normalisation step is exercised).
type wireItem struct {
	ID        string              `json:"id"`
	Kind      string              `json:"kind"`
	ParentID  string              `json:"parentId,omitempty"`
	Fields    map[string]string   `json:"fields"`
	IsEdited  *bool               `json:"isEdited,omitempty"`
	EditedAt  string              `json:"editedAt,omitempty"`
	IsDeleted bool                `json:"isDeleted,omitempty"`
	DeletedAt string              `json:"deletedAt,omitempty"`
	History   []map[string]string `json:"history,omitempty"`
	Children  []wireChild         `json:"children,omitempty"`
}

type wireChild struct {
	ID         string            `json:"id"`
	Kind       string            `json:"kind"`
	Fields     map[string]string `json:"fields"`
	ContentURL string            `json:"contentUrl,omitempty"`
}

func (s *Server) render(it *item, history bool) wireItem {
	p := s.profile
	f := copyFields(it.Fields)
	if p.BodyTruncateAt > 0 && len(f["body"]) > p.BodyTruncateAt {
		f["body"] = f["body"][:p.BodyTruncateAt]
	}
	if v, ok := f["sentAt"]; ok && p.TimezoneShiftHours != 0 {
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			f["sentAt"] = t.Add(time.Duration(p.TimezoneShiftHours) * time.Hour).UTC().Format(time.RFC3339Nano)
		}
	}
	for _, k := range []string{"sentAt", "receivedAt", "postedAt", "modifiedAt"} {
		if v, ok := f[k]; ok {
			if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
				f[k] = fmtTime(t, p.TimePrecision)
			}
		}
	}
	w := wireItem{ID: it.ID, Kind: it.Kind, ParentID: it.ParentID, Fields: f}
	if p.ExposeEditFlag {
		e := it.Edited
		w.IsEdited = &e
		if it.Edited {
			w.EditedAt = fmtTime(it.EditedAt, p.TimePrecision)
		}
	}
	if it.Deleted {
		w.IsDeleted = true
		w.DeletedAt = fmtTime(it.DeletedAt, p.TimePrecision)
	}
	if history && p.ExposeHistory && it.Kind == "chat.message" {
		w.History = it.History
	}
	for _, c := range it.Children {
		if p.ReactionsDropped && c.Kind == "chat.reaction" {
			continue
		}
		wc := wireChild{ID: c.ID, Kind: c.Kind, Fields: copyFields(c.Fields)}
		if c.Fields["sha256"] != "" {
			wc.ContentURL = "/api/blobs/" + c.Fields["sha256"]
		}
		w.Children = append(w.Children, wc)
	}
	return w
}

type listResp struct {
	Items      []wireItem `json:"items"`
	NextCursor string     `json:"nextCursor,omitempty"`
	Total      int        `json:"total"`
	PageSize   int        `json:"pageSize"` // effective page size after the provider's cap
}

func (s *Server) listItems(w http.ResponseWriter, r *http.Request, cid string) {
	c, ok := s.conts[cid]
	if !ok {
		httpErr(w, http.StatusNotFound, "no container")
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	maxPS := s.profile.MaxPageSize
	if maxPS <= 0 { // an unset cap means the default, never a zero-size page
		maxPS = DefaultProfile().MaxPageSize
	}
	if limit <= 0 || limit > maxPS {
		limit = maxPS
	}
	offset := 0
	if cur := q.Get("cursor"); cur != "" {
		n, err := strconv.Atoi(strings.TrimPrefix(cur, "o"))
		if err != nil || n < 0 {
			httpErr(w, http.StatusBadRequest, "bad cursor")
			return
		}
		offset = n
	}
	includeDeleted := q.Get("includeDeleted") == "true" && s.profile.DeletedVisible
	includeHistory := q.Get("includeHistory") == "true"
	s.listed[cid] = true

	visible := s.visibleItems(c, includeDeleted)
	if limitCap := s.profile.SilentListingCap; limitCap > 0 && len(visible) > limitCap {
		visible = visible[:limitCap] // simulated silent cap: the rest is simply not there
	}

	end := min(offset+limit, len(visible))
	resp := listResp{Total: len(visible), Items: []wireItem{}, PageSize: limit}
	for i := offset; i < end; i++ {
		if s.profile.DropLastOfFullPage && end-offset == limit && i == end-1 {
			continue // simulated provider regression
		}
		resp.Items = append(resp.Items, s.render(visible[i], includeHistory))
	}
	if end < len(visible) {
		resp.NextCursor = "o" + strconv.Itoa(end)
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// visibleItems returns the items of container c a read path may return now, oldest first: not
// lost, visible, settled, and live unless includeDeleted.
func (s *Server) visibleItems(c *container, includeDeleted bool) []*item {
	var visible []*item
	for _, id := range c.order {
		it := s.items[id]
		if it.VisibleAt > s.reqs || s.lost(it) || s.settling(it) {
			continue
		}
		if it.Deleted && !includeDeleted {
			continue
		}
		visible = append(visible, it)
	}
	sort.SliceStable(visible, func(i, j int) bool { return visible[i].CreatedAt.Before(visible[j].CreatedAt) })
	return visible
}

// exportResp is the export path's response: every item of the container in one response.
type exportResp struct {
	Items []wireItem `json:"items"`
	Total int        `json:"total"`
}

// exportItems serves the simulator's second official path: every item of a container, oldest
// first, in one response (no paging, no listing cap). Lost and not yet visible items are absent,
// as for the listing. Under ExportDropsNewest the newest item is silently left out.
func (s *Server) exportItems(w http.ResponseWriter, r *http.Request, cid string) {
	c, ok := s.conts[cid]
	if !ok {
		httpErr(w, http.StatusNotFound, "no container")
		return
	}
	q := r.URL.Query()
	visible := s.visibleItems(c, q.Get("includeDeleted") == "true" && s.profile.DeletedVisible)
	if s.profile.ExportDropsNewest && len(visible) > 0 {
		visible = visible[:len(visible)-1] // simulated path regression: nothing signals the loss
	}
	resp := exportResp{Total: len(visible), Items: []wireItem{}}
	for _, it := range visible {
		resp.Items = append(resp.Items, s.render(it, q.Get("includeHistory") == "true"))
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// putBlob stores content and returns its SHA-256 hex and size.
func (s *Server) putBlob(content string) (string, string) {
	sum := sha256.Sum256([]byte(content))
	h := hex.EncodeToString(sum[:])
	s.blobs[h] = []byte(content)
	return h, strconv.Itoa(len(content))
}

func fmtTime(t time.Time, prec time.Duration) string {
	if prec > 0 {
		t = t.Truncate(prec)
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func copyFields(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func remove(xs []string, s string) []string {
	out := xs[:0:0]
	for _, x := range xs {
		if x != s {
			out = append(out, x)
		}
	}
	return out
}

// String describes the server for logs.
func (s *Server) String() string { return fmt.Sprintf("sim tenant %s (%s)", s.tenant, s.profile.Name) }
