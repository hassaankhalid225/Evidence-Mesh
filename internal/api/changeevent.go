package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/hassaankhalid225/evidence-mesh/internal/changeevent"
	"github.com/hassaankhalid225/evidence-mesh/internal/templates"
)

// Change Event export (PRD F-DRF-07, FR-DRF-08, UJ-2 step 8):
// GET /api/v1/drift/issues/change-event?stream=&signature=&format=json|html.
//
// The same bytes as `emctl changeevent --store` for the same verified inputs and trust material:
// the issue, its history and the configuration comparison from the verified ledger; the run pack
// of every run that recorded a transition, each verified on this request and matched to the
// ledger; the linked provider change entries from the change watcher's verified logs when the
// server has a watch directory. Unlike the issue detail, nothing unverified is shown with a
// caveat: if a pack or a watcher log does not verify, no Change Event is produced.
//
// Permission: read (ADR-0013 §7, "Change Event export"). The export renders data a reader can
// already see; it signs, stores and records nothing.

const (
	changeEventJSON = "json"
	changeEventHTML = "html"
)

func (s *orgServer) handleChangeEvent(w http.ResponseWriter, r *http.Request) *Problem {
	q, p := query(r, "stream", "signature", "format")
	if p != nil {
		return p
	}
	stream, sig, format := q.Get("stream"), q.Get("signature"), q.Get("format")
	if stream == "" || sig == "" {
		return badRequest("stream and signature are both required (as in GET /api/v1/drift/issues)")
	}
	switch format {
	case "":
		format = changeEventJSON
	case changeEventJSON, changeEventHTML:
	default:
		return badRequest("format must be json or html")
	}
	snap, p := s.loadSnapshot()
	if p != nil {
		return p
	}
	if _, found := findIssue(snap, stream, sig); !found {
		for _, st := range snap.streams {
			if st.Stream == stream {
				return notFound("the ledger tracks no drift issue with this signature in stream " + stream)
			}
		}
		return notFound("the ledger has no stream " + stream)
	}
	opts, _, p := s.verifyOptions()
	if p != nil {
		return p
	}
	release, p := s.acquire(r)
	if p != nil {
		return p
	}
	defer release()
	runs, err := changeevent.VerifyRuns(snap.ledger, s.store, stream, sig, opts)
	if err != nil {
		if errors.Is(err, templates.ErrNotVerified) {
			return newProblem(http.StatusConflict, ProblemPackNotVerified,
				"a Change Event is built only from run packs that verify, and the pack of a run that recorded a transition "+
					"of this issue is missing, does not match the ledger or does not verify; GET /api/v1/drift/issues/detail "+
					"shows each pack's state")
		}
		s.log.Error("verifying the issue's run packs", "stream", stream, "signature", sig, "err", err)
		return internalError()
	}
	in := changeevent.Input{Ledger: snap.ledger, LedgerSHA256: snap.state.SHA256, Stream: stream, Signature: sig,
		Runs: runs, RunPacksVerified: true}
	if s.opts.WatchDir != "" {
		if in.Watch, err = changeevent.ReadWatch(s.opts.WatchDir, stream, sig); err != nil {
			s.log.Warn("change watcher logs do not verify", "err", err)
			return watchUnverified(err)
		}
	}
	ev, err := changeevent.Build(in)
	if err != nil {
		s.log.Error("building change event", "stream", stream, "signature", sig, "err", err)
		return internalError()
	}
	var body []byte
	media := mediaJSON
	if format == changeEventHTML {
		body, err = changeevent.RenderHTML(ev)
		media = mediaHTML
		w.Header().Set(headerContentSecurityPolicy, cspReport) // inline styles only, no scripts
	} else {
		body, err = changeevent.JSON(ev)
	}
	if err != nil {
		s.log.Error("rendering change event", "stream", stream, "signature", sig, "format", format, "err", err)
		return internalError()
	}
	h := w.Header()
	etag := etagOf(body)
	h.Set(headerETag, etag)
	if noneMatchHits(r, etag) {
		w.WriteHeader(http.StatusNotModified)
		return nil
	}
	h.Set("Content-Type", media)
	h.Set("Content-Disposition", `attachment; filename="`+changeevent.FileStem(ev)+"."+format+`"`)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
	return nil
}
