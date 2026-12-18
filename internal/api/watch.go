package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

// Change watcher endpoints (docs/architecture/CHANGE_WATCHER.md). Both read the hash-chained logs
// of the watch directory given in Options.WatchDir and verify them on every request; a broken
// chain is a 503, never a partial list.

const (
	mediaAtom          = "application/atom+xml"
	mediaJSONFeed      = "application/feed+json" // https://www.jsonfeed.org/version/1.1/ (accessed 2026-12-16)
	defaultChangeLimit = 50
	maxChangeLimit     = 200
	// FeedName is the name (and ID suffix) of the drift feed the server publishes.
	FeedName = "default"
)

// ChangeDiff is one changed leaf of an API description.
type ChangeDiff struct {
	Path string `json:"path"`
	Op   string `json:"op"`
	Old  string `json:"old,omitempty"`
	New  string `json:"new,omitempty"`
}

// ChangeEntry is one entry of the change log.
type ChangeEntry struct {
	Seq          int          `json:"seq"`
	ID           string       `json:"id"`
	Source       string       `json:"source"`
	Providers    []string     `json:"providers"`
	Kind         string       `json:"kind"`
	Title        string       `json:"title"`
	Link         string       `json:"link,omitempty"`
	Published    string       `json:"published,omitempty"`
	Summary      string       `json:"summary,omitempty"`
	Categories   []string     `json:"categories,omitempty"`
	Revision     string       `json:"revision,omitempty"`
	PrevRevision string       `json:"prevRevision,omitempty"`
	SpecSHA256   string       `json:"specSha256,omitempty"`
	DiffCount    int          `json:"diffCount,omitempty"`
	Diffs        []ChangeDiff `json:"diffs,omitempty"`
	Candidate    []string     `json:"candidate"`
	ObservedAt   string       `json:"observedAt"`
}

// ChangeLogState describes the verified change log.
type ChangeLogState struct {
	Verified bool   `json:"verified"`
	Entries  int    `json:"entries"`
	HeadHash string `json:"headHash"`
}

// ChangesResponse is GET /api/v1/changes.
type ChangesResponse struct {
	Log     ChangeLogState `json:"log"`
	Changes []ChangeEntry  `json:"changes"`
	// NextBefore, when present, is the before= value of the next (older) page.
	NextBefore *int `json:"nextBefore,omitempty"`
}

func watchUnverified(err error) *Problem {
	return newProblem(http.StatusServiceUnavailable, ProblemWatchUnverified,
		fmt.Sprintf("the change watcher's log does not verify: %v", err))
}

func (s *orgServer) noWatcher() *Problem {
	return notFound("no change watcher is configured on this server (emserver --watch-dir)")
}

func (s *orgServer) handleChanges(w http.ResponseWriter, r *http.Request) *Problem {
	q, p := query(r, "source", "candidates", "limit", "before")
	if p != nil {
		return p
	}
	if s.opts.WatchDir == "" {
		return s.noWatcher()
	}
	limit := defaultChangeLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxChangeLimit {
			return badRequest(fmt.Sprintf("limit must be an integer from 1 to %d", maxChangeLimit))
		}
		limit = n
	}
	candidatesOnly := false
	switch q.Get("candidates") {
	case "", "false":
	case "true":
		candidatesOnly = true
	default:
		return badRequest("candidates must be true or false")
	}
	chain, err := watch.LoadChain(watch.ChangeLogPath(s.opts.WatchDir))
	if err != nil {
		s.log.Warn("change log does not verify", "err", err)
		return watchUnverified(err)
	}
	before := len(chain.Records)
	if v := q.Get("before"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return badRequest("before must be a non-negative integer (a seq value)")
		}
		before = min(n, before)
	}
	resp := ChangesResponse{Log: ChangeLogState{Verified: true, Entries: len(chain.Records)}, Changes: []ChangeEntry{}}
	if n := len(chain.Records); n > 0 {
		resp.Log.HeadHash = chain.Records[n-1].Hash
	}
	source := q.Get("source")
	// Newest first.
	for i := before - 1; i >= 0; i-- {
		rec := chain.Records[i]
		var c watch.Change
		if err := json.Unmarshal(rec.Body, &c); err != nil {
			return watchUnverified(fmt.Errorf("entry %d: %w", rec.Seq, err))
		}
		if (source != "" && c.Source != source) || (candidatesOnly && len(c.Candidate) == 0) {
			continue
		}
		if len(resp.Changes) == limit {
			next := rec.Seq + 1
			resp.NextBefore = &next
			break
		}
		resp.Changes = append(resp.Changes, toChangeEntry(rec.Seq, c))
	}
	return writeJSONTagged(w, r, resp)
}

func toChangeEntry(seq int, c watch.Change) ChangeEntry {
	e := ChangeEntry{Seq: seq, ID: c.ID, Source: c.Source, Providers: c.Providers, Kind: c.Kind, Title: c.Title, Link: c.Link,
		Published: c.Published, Summary: c.Summary, Categories: c.Categories, Revision: c.Revision, PrevRevision: c.PrevRevision,
		SpecSHA256: c.SpecSHA256, DiffCount: c.DiffCount, Candidate: c.Candidate, ObservedAt: c.ObservedAt}
	if e.Providers == nil {
		e.Providers = []string{}
	}
	if e.Candidate == nil {
		e.Candidate = []string{}
	}
	for _, d := range c.Diffs {
		e.Diffs = append(e.Diffs, ChangeDiff(d))
	}
	return e
}

// handleFeed serves the Atom drift feed (FR-DRF-07): drift events from the verified ledger and,
// when a watcher is configured, provider drift candidates and recorded links.
func (s *orgServer) handleFeed(w http.ResponseWriter, r *http.Request) *Problem {
	site := s.feedSite("/api/v1/feed.atom")
	return s.serveFeed(w, r, func(name string, ev []drift.Event, ch []watch.Change, l []watch.Link) ([]byte, error) {
		return watch.RenderDriftFeed(name, site, ev, ch, l)
	}, mediaAtom)
}

// feedSite is the configured public site and the given feed's own URL (empty when no public URL
// is configured: nothing is taken from the request's Host header).
func (s *orgServer) feedSite(path string) watch.FeedSite {
	if s.opts.PublicURL == "" {
		return watch.FeedSite{}
	}
	site := watch.FeedSite{Home: s.opts.PublicURL + "/", Self: s.opts.PublicURL + path}
	if s.opts.SPA != nil {
		// The web app is served here: drift items link to their issue page in it (FR-ALR-02).
		site.App = s.opts.PublicURL
	}
	return site
}

// handleJSONFeed serves the same drift feed as JSON Feed 1.1 (F-FEED-02).
func (s *orgServer) handleJSONFeed(w http.ResponseWriter, r *http.Request) *Problem {
	site := s.feedSite("/api/v1/feed.json")
	return s.serveFeed(w, r, func(name string, ev []drift.Event, ch []watch.Change, l []watch.Link) ([]byte, error) {
		return watch.RenderDriftJSONFeed(name, site, ev, ch, l)
	}, mediaJSONFeed)
}

// handleRSSFeed serves the same drift feed as RSS 2.0 (F-FEED-02). RSS requires an absolute
// channel link, so without a configured public URL the feed does not exist here (404).
func (s *orgServer) handleRSSFeed(w http.ResponseWriter, r *http.Request) *Problem {
	if s.opts.PublicURL == "" {
		if _, p := query(r); p != nil {
			return p
		}
		return notFound("the RSS feed needs the server's public URL (emserver --public-url)")
	}
	site := s.feedSite("/api/v1/feed.rss")
	return s.serveFeed(w, r, func(name string, ev []drift.Event, ch []watch.Change, l []watch.Link) ([]byte, error) {
		return watch.RenderDriftRSS(name, site, ev, ch, l)
	}, watch.MediaRSS)
}

type feedRenderer func(name string, events []drift.Event, changes []watch.Change, links []watch.Link) ([]byte, error)

func (s *orgServer) serveFeed(w http.ResponseWriter, r *http.Request, render feedRenderer, media string) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	snap, p := s.loadSnapshot()
	if p != nil {
		return p
	}
	var events []drift.Event
	for _, e := range snap.ledger.Entries {
		events = append(events, e.Events...)
	}
	var changes []watch.Change
	var links []watch.Link
	if s.opts.WatchDir != "" {
		var err error
		if changes, err = watch.LoadChanges(s.opts.WatchDir); err != nil {
			s.log.Warn("change log does not verify", "err", err)
			return watchUnverified(err)
		}
		if links, err = watch.LoadLinks(s.opts.WatchDir); err != nil {
			s.log.Warn("link log does not verify", "err", err)
			return watchUnverified(err)
		}
	}
	b, err := render(FeedName, events, changes, links)
	if err != nil {
		s.log.Error("render feed", "err", err)
		return internalError()
	}
	w.Header().Set("Content-Type", media)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
	return nil
}
