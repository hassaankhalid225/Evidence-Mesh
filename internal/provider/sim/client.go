package sim

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// markerRE finds an EvidenceMesh marker embedded as " [EM1-xxxxxxxx-key]".
var markerRE = regexp.MustCompile(`\[(EM1-[0-9a-f]{8}-[a-z0-9][a-z0-9-]*)\]`)

// Provider is the simulated provider client (seeder + collector).
type Provider struct {
	BaseURL string
	Client  *http.Client
	Tenant  string
	// Backoff returns how long to wait before retry n (1-based). Defaults to no wait (simulator).
	Backoff func(n int) time.Duration
	// MaxRetries for 429/5xx responses during collection.
	MaxRetries int
}

var (
	_ provider.Provider     = (*Provider)(nil)
	_ provider.SeedVerifier = (*Provider)(nil)
	_ provider.SeedSettler  = (*Provider)(nil)
)

// SeedSettle is the simulator's documented settle window for the seed read-back (PRD FR-SEED-02):
// unreadable items are re-read for up to 2 s, waiting 100 ms, then 200 ms, then 400 ms, then
// 500 ms between rounds. It is a property of this simulator (Profile.VisibilityDelay), not of any
// real provider.
var SeedSettle = provider.SeedSettle{WindowMillis: 2000, FirstBackoffMillis: 100, MaxBackoffMillis: 500,
	Source: "EvidenceMesh simulator (internal/provider/sim, Profile.VisibilityDelay); not a real provider"}

// SeedSettleWindow implements provider.SeedSettler with SeedSettle.
func (p *Provider) SeedSettleWindow() *provider.SeedSettle {
	w := SeedSettle
	return &w
}

// Name implements provider.Provider.
func (p *Provider) Name() string { return "sim" }

// Catalogue implements provider.Provider.
func (p *Provider) Catalogue() model.Catalogue { return Catalogue() }

func (p *Provider) client() *http.Client {
	if p.Client != nil {
		return p.Client
	}
	return http.DefaultClient
}

// call performs one JSON request for role and returns status, body. path is relative to BaseURL
// and is refused before anything is sent unless it is on the allow-list for role (FR-REC-02).
func (p *Provider) call(ctx context.Context, role provider.Role, method, path string, body any) (int, []byte, http.Header, error) {
	u, err := url.Parse(path)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("sim: bad path: %w", err)
	}
	if err := Endpoints().Check(role, provider.OriginAPI, method, u.EscapedPath()); err != nil {
		return 0, nil, nil, err
	}
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.BaseURL+path, rdr)
	if err != nil {
		return 0, nil, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := p.client().Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return resp.StatusCode, nil, resp.Header, err
	}
	return resp.StatusCode, b, resp.Header, nil
}

// Seed implements provider.Seeder: it executes the seeding plan step by step.
func (p *Provider) Seed(ctx context.Context, exp *fixture.Expanded, store capture.Store) (*provider.GroundTruth, error) {
	gt := &provider.GroundTruth{
		Tenant: p.Tenant, Provider: p.Name(), FixtureSet: exp.Metadata,
		SourceHash: exp.SourceHash, ExpectedHash: exp.ExpectedHash,
		ContainerIDs: map[string]string{}, ContainerKinds: provider.ContainerKinds(exp), Cat: p.Catalogue(),
	}
	itemIDs := map[string]string{}             // item key → provider ID
	childIDs := map[string]map[string]string{} // item key → child key → provider ID
	last := map[string]wireItem{}              // item key → last server representation

	record := func(step fixture.Step, status int, body []byte, id string) error {
		ref := ""
		if store != nil && len(body) > 0 {
			d, err := store.Put(body)
			if err != nil {
				return err
			}
			ref = d
		}
		gt.Log = append(gt.Log, provider.SeedLogEntry{Seq: step.Seq, Action: step.Action, Key: firstNonEmpty(step.Key, step.Container), ProviderID: id, Status: status, CaptureRef: ref})
		if status >= 300 {
			return fmt.Errorf("sim seed: step %d %s %s: HTTP %d: %s", step.Seq, step.Action, step.Key, status, body)
		}
		return nil
	}

	for _, st := range exp.Steps {
		var (
			status int
			body   []byte
			err    error
		)
		switch st.Action {
		case "createContainer":
			status, body, _, err = p.call(ctx, provider.RoleSeed, http.MethodPost, "/api/containers", map[string]string{"name": st.Name, "kind": st.Kind})
			if err == nil && status < 300 {
				var r struct{ ID string }
				if err = json.Unmarshal(body, &r); err == nil {
					gt.ContainerIDs[st.Container] = r.ID
				}
			}
			if err == nil {
				err = record(st, status, body, gt.ContainerIDs[st.Container])
			}
		case "create":
			fields, content := splitContent(st.Fields, exp.Blobs)
			req := map[string]any{"kind": st.Kind, "fields": fields, "content": content}
			if st.Parent != "" {
				req["parentId"] = itemIDs[st.Parent]
			}
			var children []childReq
			for _, c := range st.Children {
				cf, cc := splitContent(c.Fields, exp.Blobs)
				children = append(children, childReq{Kind: c.Kind, Fields: cf, Content: cc})
			}
			req["children"] = children
			status, body, _, err = p.call(ctx, provider.RoleSeed, http.MethodPost, "/api/containers/"+gt.ContainerIDs[st.Container]+"/items", req)
			if err == nil && status < 300 {
				var w wireItem
				if err = json.Unmarshal(body, &w); err == nil {
					itemIDs[st.Key] = w.ID
					last[st.Key] = w
					childIDs[st.Key] = map[string]string{}
					for i, c := range st.Children {
						if i < len(w.Children) {
							childIDs[st.Key][c.Key] = w.Children[i].ID
						}
					}
				}
			}
			if err == nil {
				err = record(st, status, body, itemIDs[st.Key])
			}
		default:
			status, body, err = p.lifecycle(ctx, st, exp, gt, itemIDs, childIDs)
			if err == nil && status < 300 {
				var w wireItem
				if err = json.Unmarshal(body, &w); err == nil {
					last[st.Key] = w
				}
			}
			if err == nil {
				err = record(st, status, body, itemIDs[st.Key])
			}
		}
		if err != nil {
			return nil, err
		}
	}

	// Build ground truth: expected items + provider IDs + values captured from the server.
	cat := p.Catalogue()
	for _, exp := range exp.Items {
		it := exp
		it.Fields = copyFields(exp.Fields)
		it.ProviderID = itemIDs[exp.Key]
		w := last[exp.Key]
		spec := cat[it.Kind]
		for _, fs := range spec.Fields {
			if fs.Mode == model.Captured {
				it.Fields[fs.Name] = w.Fields[fs.Name]
			}
		}
		it.Children = make([]model.Item, len(exp.Children))
		for i, c := range exp.Children {
			c.Fields = copyFields(c.Fields)
			c.ProviderID = childIDs[exp.Key][c.Key]
			it.Children[i] = c
		}
		gt.Items = append(gt.Items, it)
	}
	model.SortItems(gt.Items)
	gt.SeededAt = time.Unix(0, 0).UTC().Format(time.RFC3339) // overwritten by the campaign with real time
	return gt, nil
}

func (p *Provider) lifecycle(ctx context.Context, st fixture.Step, exp *fixture.Expanded, gt *provider.GroundTruth,
	itemIDs map[string]string, childIDs map[string]map[string]string,
) (int, []byte, error) {
	id := itemIDs[st.Key]
	var (
		status int
		body   []byte
		err    error
	)
	switch st.Action {
	case "edit":
		status, body, _, err = p.call(ctx, provider.RoleSeed, http.MethodPatch, "/api/items/"+id, map[string]any{"fields": st.Fields})
	case "addVersion":
		fields, content := splitContent(st.Fields, exp.Blobs)
		status, body, _, err = p.call(ctx, provider.RoleSeed, http.MethodPatch, "/api/items/"+id, map[string]any{"fields": fields, "content": content, "version": true})
		if err == nil && status < 300 {
			var w wireItem
			if json.Unmarshal(body, &w) == nil && len(w.Children) > 0 && len(st.Children) == 1 {
				childIDs[st.Key][st.Children[0].Key] = w.Children[len(w.Children)-1].ID
			}
		}
	case "delete":
		status, body, _, err = p.call(ctx, provider.RoleSeed, http.MethodDelete, "/api/items/"+id, nil)
	case "restore":
		status, body, _, err = p.call(ctx, provider.RoleSeed, http.MethodPost, "/api/items/"+id+"/restore", nil)
	case "move":
		status, body, _, err = p.call(ctx, provider.RoleSeed, http.MethodPost, "/api/items/"+id+"/move", map[string]string{"containerId": gt.ContainerIDs[st.Container]})
	case "react":
		c := st.Children[0]
		status, body, _, err = p.call(ctx, provider.RoleSeed, http.MethodPost, "/api/items/"+id+"/children", childReq{Kind: c.Kind, Fields: c.Fields})
		if err == nil && status < 300 {
			var w wireItem
			if json.Unmarshal(body, &w) == nil && len(w.Children) > 0 {
				childIDs[st.Key][c.Key] = w.Children[len(w.Children)-1].ID
			}
		}
	case "unreact":
		status, body, _, err = p.call(ctx, provider.RoleSeed, http.MethodDelete, "/api/items/"+id+"/children/"+childIDs[st.Key][st.ChildKey], nil)
	default:
		return 0, nil, fmt.Errorf("sim seed: unsupported action %q", st.Action)
	}
	return status, body, err
}

// splitContent turns sha256/size fields back into raw content for upload (the server recomputes
// them). It returns nil content when the fields carry no content reference.
func splitContent(fields map[string]string, blobs map[string]string) (map[string]string, *string) {
	out := copyFields(fields)
	sha, ok := out["sha256"]
	if !ok {
		return out, nil
	}
	content, ok := blobs[sha]
	if !ok {
		return out, nil
	}
	delete(out, "sha256")
	delete(out, "size")
	return out, &content
}

// Collection methods of the simulator: two official paths to the same items.
const (
	// MethodList pages through GET /api/containers/{id}/items (the default).
	MethodList = "list"
	// MethodExport reads GET /api/containers/{id}/export: every item of a container in one
	// response. It is the simulator's second official path for dual-path runs (ADR-0017).
	MethodExport = "export"
)

// Collect implements provider.Collector: page through every container (method list) or export
// every container (method export), and normalise.
func (p *Provider) Collect(ctx context.Context, gt *provider.GroundTruth, r provider.Recipe, store capture.Store) (*provider.Collection, error) {
	switch r.Method {
	case "", MethodList:
	case MethodExport:
		return p.collectExport(ctx, gt, r, store)
	default:
		return nil, fmt.Errorf("sim collect: method %q not supported (%q or %q)", r.Method, MethodList, MethodExport)
	}
	if r.PageSize <= 0 {
		return nil, fmt.Errorf("sim collect: recipe pageSize must be > 0")
	}
	keys := r.Containers
	if len(keys) == 0 {
		for k := range gt.ContainerIDs {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	col := &provider.Collection{Recipe: r, PageSize: r.PageSize, Telemetry: provider.Telemetry{ReportedTotals: map[string]int{}, APIMeta: map[string]string{}}}
	seq, reportedPS := 0, 0
	for _, ck := range keys {
		cid, ok := gt.ContainerIDs[ck]
		if !ok {
			return nil, fmt.Errorf("sim collect: unknown container %q", ck)
		}
		cursor, page, pos := "", 0, 0
		seenCursors := map[string]bool{}
		for {
			q := url.Values{}
			q.Set("limit", strconv.Itoa(r.PageSize))
			if cursor != "" {
				q.Set("cursor", cursor)
			}
			q.Set("includeDeleted", strconv.FormatBool(r.IncludeDeleted))
			q.Set("includeHistory", strconv.FormatBool(r.IncludeHistory))
			path := "/api/containers/" + cid + "/items?" + q.Encode()

			var (
				status int
				body   []byte
				hdr    http.Header
				err    error
			)
			for attempt := 0; ; attempt++ {
				started := time.Now()
				status, body, hdr, err = p.call(ctx, provider.RoleCollect, http.MethodGet, path, nil)
				elapsed := time.Since(started)
				if err != nil {
					return nil, fmt.Errorf("sim collect: %s: %w", path, err)
				}
				ref, perr := store.Put(body)
				if perr != nil {
					return nil, perr
				}
				rec := provider.RequestRecord{Seq: seq, Method: http.MethodGet, Endpoint: path, Status: status, Container: ck, Page: page, CaptureRef: ref, Retry: attempt > 0,
					StartedAt: started.UTC().Format(time.RFC3339Nano), DurationMillis: elapsed.Milliseconds(), Headers: provider.SafeResponseHeaders(hdr),
					// PRD FR-REC-03: the hash of the cursor this page continues from, and the API
					// version the response states.
					PageTokenHash: provider.PageTokenHash(cursor), APIVersion: hdr.Get("X-Sim-Api-Version")}
				seq++
				if status == http.StatusTooManyRequests {
					col.Telemetry.Throttled++
				} else if status >= 500 {
					col.Telemetry.ServerErrors++
				}
				retryable := status == http.StatusTooManyRequests || status >= 500
				if retryable && attempt < p.MaxRetries {
					col.Telemetry.Requests = append(col.Telemetry.Requests, rec)
					col.Telemetry.Retries++
					if p.Backoff != nil {
						select {
						case <-time.After(p.Backoff(attempt + 1)):
						case <-ctx.Done():
							return nil, ctx.Err()
						}
					}
					continue
				}
				if status != http.StatusOK {
					col.Telemetry.Requests = append(col.Telemetry.Requests, rec)
					return nil, fmt.Errorf("sim collect: %s: HTTP %d", path, status)
				}
				var lr listResp
				if err := json.Unmarshal(body, &lr); err != nil {
					col.Telemetry.Requests = append(col.Telemetry.Requests, rec)
					return nil, fmt.Errorf("sim collect: decode page: %w", err)
				}
				rec.Items = len(lr.Items)
				col.Telemetry.Requests = append(col.Telemetry.Requests, rec)
				if v := hdr.Get("X-Sim-Api-Version"); v != "" {
					col.Telemetry.APIMeta["X-Sim-Api-Version"] = v
				}
				if page == 0 {
					col.Telemetry.ReportedTotals[ck] = lr.Total
				}
				// Record the page size the provider says it applied (it may cap the request);
				// page-boundary analysis (COMP-005) must use the real page size.
				if lr.PageSize > 0 {
					if reportedPS != 0 && reportedPS != lr.PageSize {
						col.Telemetry.APIMeta["pageSizeInconsistent"] = "true"
					}
					reportedPS, col.PageSize = lr.PageSize, lr.PageSize
				}
				for _, w := range lr.Items {
					it, err := p.normalise(ctx, w, ck, ref, pos, r, store, col, &seq)
					if err != nil {
						return nil, err
					}
					col.Items = append(col.Items, it)
					pos++
				}
				// A cursor the provider has already handed out means the listing would loop
				// forever: stop with an error rather than hang or silently truncate.
				if lr.NextCursor != "" {
					if seenCursors[lr.NextCursor] {
						return nil, fmt.Errorf("sim collect: %s: provider repeated cursor %q (pagination loop)", path, lr.NextCursor)
					}
					seenCursors[lr.NextCursor] = true
				}
				cursor = lr.NextCursor
				break
			}
			page++
			if cursor == "" {
				break
			}
		}
	}
	return col, nil
}

// collectExport reads every container through the export path: one request per container, no
// paging (every request is page 0 and the collection's page size is 0, so page-boundary analysis,
// COMP-005, does not apply). Transport errors are retried as for the listing.
func (p *Provider) collectExport(ctx context.Context, gt *provider.GroundTruth, r provider.Recipe, store capture.Store) (*provider.Collection, error) {
	keys := r.Containers
	if len(keys) == 0 {
		for k := range gt.ContainerIDs {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	col := &provider.Collection{Recipe: r, Telemetry: provider.Telemetry{ReportedTotals: map[string]int{}, APIMeta: map[string]string{}}}
	seq := 0
	for _, ck := range keys {
		cid, ok := gt.ContainerIDs[ck]
		if !ok {
			return nil, fmt.Errorf("sim collect: unknown container %q", ck)
		}
		q := url.Values{}
		q.Set("includeDeleted", strconv.FormatBool(r.IncludeDeleted))
		q.Set("includeHistory", strconv.FormatBool(r.IncludeHistory))
		path := "/api/containers/" + cid + "/export?" + q.Encode()
		for attempt := 0; ; attempt++ {
			started := time.Now()
			status, body, hdr, err := p.call(ctx, provider.RoleCollect, http.MethodGet, path, nil)
			elapsed := time.Since(started)
			if err != nil {
				return nil, fmt.Errorf("sim collect: %s: %w", path, err)
			}
			ref, err := store.Put(body)
			if err != nil {
				return nil, err
			}
			rec := provider.RequestRecord{Seq: seq, Method: http.MethodGet, Endpoint: path, Status: status, Container: ck, CaptureRef: ref, Retry: attempt > 0,
				StartedAt: started.UTC().Format(time.RFC3339Nano), DurationMillis: elapsed.Milliseconds(), Headers: provider.SafeResponseHeaders(hdr),
				APIVersion: hdr.Get("X-Sim-Api-Version")}
			seq++
			if status == http.StatusTooManyRequests {
				col.Telemetry.Throttled++
			} else if status >= 500 {
				col.Telemetry.ServerErrors++
			}
			if (status == http.StatusTooManyRequests || status >= 500) && attempt < p.MaxRetries {
				col.Telemetry.Requests = append(col.Telemetry.Requests, rec)
				col.Telemetry.Retries++
				if p.Backoff != nil {
					select {
					case <-time.After(p.Backoff(attempt + 1)):
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				continue
			}
			if status != http.StatusOK {
				col.Telemetry.Requests = append(col.Telemetry.Requests, rec)
				return nil, fmt.Errorf("sim collect: %s: HTTP %d", path, status)
			}
			var er struct {
				Items []wireItem `json:"items"`
				Total int        `json:"total"`
			}
			if err := json.Unmarshal(body, &er); err != nil {
				col.Telemetry.Requests = append(col.Telemetry.Requests, rec)
				return nil, fmt.Errorf("sim collect: decode export: %w", err)
			}
			rec.Items = len(er.Items)
			col.Telemetry.Requests = append(col.Telemetry.Requests, rec)
			if v := hdr.Get("X-Sim-Api-Version"); v != "" {
				col.Telemetry.APIMeta["X-Sim-Api-Version"] = v
			}
			col.Telemetry.ReportedTotals[ck] = er.Total
			for pos, w := range er.Items {
				it, err := p.normalise(ctx, w, ck, ref, pos, r, store, col, &seq)
				if err != nil {
					return nil, err
				}
				col.Items = append(col.Items, it)
			}
			break
		}
	}
	return col, nil
}

// normalise maps the simulator's wire format onto the canonical model. For collected items,
// Item.Parent holds the provider ID of the parent (the engine maps it to a key during matching).
func (p *Provider) normalise(ctx context.Context, w wireItem, ck string, ref string, pos int,
	r provider.Recipe, store capture.Store, col *provider.Collection, seq *int,
) (model.Item, error) {
	it := model.Item{
		Kind: w.Kind, Container: ck, Parent: w.ParentID, ProviderID: w.ID,
		Fields: copyFields(w.Fields), Deleted: w.IsDeleted, RawRef: ref, Position: pos,
		History: w.History,
	}
	if w.IsEdited != nil {
		it.Edited = *w.IsEdited
	}
	if mf := Catalogue()[w.Kind].MarkerField(); mf != "" {
		if m := markerRE.FindStringSubmatch(it.Fields[mf]); m != nil {
			it.Marker = m[1]
		}
	}
	for i, c := range w.Children {
		ci := model.Item{Kind: c.Kind, ProviderID: c.ID, Fields: copyFields(c.Fields), RawRef: ref, Position: i}
		if r.DownloadContent && c.ContentURL != "" {
			status, body, _, err := p.call(ctx, provider.RoleCollect, http.MethodGet, c.ContentURL, nil)
			if err != nil {
				return model.Item{}, fmt.Errorf("sim collect: download %s: %w", c.ContentURL, err)
			}
			d, err := store.Put(body)
			if err != nil {
				return model.Item{}, err
			}
			col.Telemetry.Requests = append(col.Telemetry.Requests, provider.RequestRecord{Seq: *seq, Method: http.MethodGet, Endpoint: c.ContentURL, Status: status, Container: ck, CaptureRef: d})
			*seq++
			if status == http.StatusOK {
				// Hash what we actually received, not what the API claims.
				ci.Fields["sha256"] = d
				ci.Fields["size"] = strconv.Itoa(len(body))
			} else {
				delete(ci.Fields, "sha256")
			}
		}
		it.Children = append(it.Children, ci)
	}
	return it, nil
}

// SeedReadMethod is the read path the simulator's seed verification uses.
const SeedReadMethod = "GET /api/items/{id}"

// VerifySeed implements provider.SeedVerifier: it reads every ground-truth item back with
// GET /api/items/{id}, in key order, retrying 429/5xx like collection does. A 404, or any other
// status once retries are used up, is recorded as not found; only a transport or capture-store
// error stops the verification.
func (p *Provider) VerifySeed(ctx context.Context, gt *provider.GroundTruth, store capture.Store) (*provider.SeedReadBack, error) {
	items := append([]model.Item(nil), gt.Items...)
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Key != items[j].Key {
			return items[i].Key < items[j].Key
		}
		return items[i].ProviderID < items[j].ProviderID
	})
	rb := &provider.SeedReadBack{Method: SeedReadMethod, Items: []provider.SeedRead{},
		Compared: []string{provider.SeedFieldContainer, provider.SeedFieldDeleted, provider.SeedFieldKind, provider.SeedFieldParent}}
	for _, it := range items {
		rd := provider.SeedRead{Key: it.Key, ProviderID: it.ProviderID}
		if it.ProviderID == "" {
			rb.Items = append(rb.Items, rd)
			continue
		}
		path := "/api/items/" + url.PathEscape(it.ProviderID)
		for attempt := 0; ; attempt++ {
			status, body, _, err := p.call(ctx, provider.RoleVerify, http.MethodGet, path, nil)
			if err != nil {
				return nil, fmt.Errorf("sim seed verification: %s: %w", path, err)
			}
			rd.Status = status
			rd.CaptureRef = ""
			if store != nil && len(body) > 0 {
				if rd.CaptureRef, err = store.Put(body); err != nil {
					return nil, err
				}
			}
			if (status == http.StatusTooManyRequests || status >= 500) && attempt < p.MaxRetries {
				if p.Backoff != nil {
					select {
					case <-time.After(p.Backoff(attempt + 1)):
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				continue
			}
			if status == http.StatusOK {
				var w struct {
					wireItem
					ContainerID string `json:"containerId"`
				}
				if err := json.Unmarshal(body, &w); err == nil && w.ID == it.ProviderID {
					rd.Found, rd.Kind, rd.ContainerID, rd.ParentID, rd.Deleted = true, w.Kind, w.ContainerID, w.ParentID, w.IsDeleted
				}
			}
			break
		}
		rb.Items = append(rb.Items, rd)
	}
	return rb, nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
