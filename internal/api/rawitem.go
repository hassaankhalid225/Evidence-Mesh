package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"unicode/utf8"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/allowlists"
	"github.com/hassaankhalid225/evidence-mesh/internal/rawjson"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Raw provider JSON of an affected item (PRD F-WEB-02, FR-WEB-02):
// GET /api/v1/drift/issues/raw?stream=&signature=&side=before|after[&providerId=].
//
// A pack keeps every provider response whole, as a content-addressed capture of the page
// (captures/<sha256>). This route takes the item the issue detail compares (the same matching:
// fixture key → collected item, or a provider ID the first run's findings name), opens the capture
// its canonical record came from, finds the item in it with internal/rawjson (by the provider ID,
// a fixed rule) and returns the exact bytes of that object as a JSON string, never parsed into
// the response and never as HTML. Along with it, the request metadata row: method, the
// allow-listed path template, status, page, the SHA-256 of the page token (never the token) and
// the time the request started.
//
// Only verified material is read: the run's pack is verified on this request (as the detail does),
// collection.json is read pinned to the manifest's hash, and the capture is re-hashed against its
// name, which the pinned collection names. Anything that is not available is a state of a 200
// answer that says why, like the detail's pack states; nothing is guessed.

// Raw item states (RawItem.State).
const (
	rawLocated       = "located"            // raw holds the item's bytes
	rawNoRun         = "no-run"             // before: the stream has no PASS run before the issue
	rawPackUnusable  = "pack-unusable"      // the run's pack is not verified (run.pack says why)
	rawNoItem        = "no-item"            // no collected item to show (see detail)
	rawNoCapture     = "no-capture"         // the canonical record names no raw capture
	rawCaptureBad    = "capture-unreadable" // the capture is missing or does not hash to its name
	rawNotJSON       = "capture-not-json"   // the capture is not one JSON value (or nests too deep)
	rawNotLocated    = "not-located"        // the capture holds no object with the item's ID
	rawTooLarge      = "too-large"          // the page or the item is over the server's limit
	rawNotUTF8       = "not-utf8"           // the item's bytes are not UTF-8, so not shown as text
	rawSideBefore    = "before"
	rawSideAfter     = "after"
	captureDigestLen = 64
)

// Size limits. Variables only so tests can lower them.
var (
	// maxRawPageBytes caps the capture read and walked for one request (a provider page; the
	// collectors accept responses up to 64 MiB, Gmail's raw format up to 256 MiB). A larger page
	// is in the evidence pack (ZIP download), not served here.
	maxRawPageBytes int64 = 16 << 20
	// maxRawItemBytes caps the item's bytes returned inline.
	maxRawItemBytes = 1 << 20
)

// pageTokenParams are the query parameters that carry a provider's page token in the requests our
// collectors record: "cursor" (the simulator; Slack conversations.history and .replies),
// "pageToken" (Gmail list and history), "$skiptoken" and "$deltatoken" (Microsoft Graph; the
// collector follows @odata.nextLink verbatim, so the parameter is whatever Graph put there). The
// value is never returned, only its SHA-256, so two requests can be compared without exposing a
// token that may still be usable.
var pageTokenParams = []string{"cursor", "pageToken", "$skiptoken", "$deltatoken"}

var captureDigestRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s *orgServer) handleDriftIssueRaw(w http.ResponseWriter, r *http.Request) *Problem {
	q, p := query(r, "stream", "signature", "side", "providerId")
	if p != nil {
		return p
	}
	stream, sig, side, pid := q.Get("stream"), q.Get("signature"), q.Get("side"), q.Get("providerId")
	if stream == "" || sig == "" {
		return badRequest("stream and signature are both required (as in GET /api/v1/drift/issues)")
	}
	if side != rawSideBefore && side != rawSideAfter {
		return badRequest(`side must be "before" (the baseline run) or "after" (the first run that saw the issue)`)
	}
	key := signatureKey(sig)
	if q.Has("providerId") && (pid == "" || key != "") {
		return badRequest("providerId names a collected item of an issue whose signature names no fixture item; leave it out when the signature has a fixture key")
	}
	snap, p := s.loadSnapshot()
	if p != nil {
		return p
	}
	issue, found := findIssue(snap, stream, sig)
	if !found {
		for _, st := range snap.streams {
			if st.Stream == stream {
				return notFound("the ledger tracks no drift issue with this signature in stream " + stream)
			}
		}
		return notFound("the ledger has no stream " + stream)
	}
	first, ok := snap.byRun[issue.FirstSeen]
	if !ok {
		s.log.Error("drift issue names a run the ledger does not hold", "stream", stream, "signature", sig)
		return internalError()
	}
	out := RawItem{Ledger: snap.state, Stream: stream, Signature: sig, Side: side, Key: key, ProviderID: pid,
		Limits: RawLimits{PageBytes: maxRawPageBytes, ItemBytes: maxRawItemBytes}}
	run := first
	if side == rawSideBefore {
		baseline, _ := baselineOf(snap.ledger, stream, issue.FirstSeen)
		if baseline == "" {
			out.State, out.Detail = rawNoRun, "the stream has no PASS run before the issue first appeared, so there is no earlier record"
			return writeJSONTagged(w, r, out)
		}
		run = snap.byRun[baseline]
	}
	switch {
	case key == "" && pid == "":
		out.State, out.Detail = rawNoItem, "the signature names no fixture item; ask for one of the issue detail's affected items with providerId"
		return writeJSONTagged(w, r, out)
	case key == "" && side == rawSideBefore:
		out.State, out.Detail = rawNoItem, "a collected item that matches no fixture item has no record in the baseline run"
		return writeJSONTagged(w, r, out)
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
	pk := s.readIssuePack(run, opts)
	out.Run = &RawRun{RunID: run.RunID, Seq: run.Seq, At: run.At, Verdict: run.Verdict, Pack: pk.state}
	if !pk.ok() {
		out.State, out.Detail = rawPackUnusable, "the run's pack cannot be used: "+pk.state.Detail
		return writeJSONTagged(w, r, out)
	}
	if pid != "" && !findingNames(pk, sig, pid) {
		// Only items the issue names can be asked for, so this route cannot read arbitrary items.
		return notFound("the issue's findings in the first run that saw it name no collected item with this providerId")
	}
	if _, _, _, _, _, path, ok := reconcile.SignatureParts(sig); ok && path == reconcile.PathB {
		pk = pathBPack(pk)
	}
	var rec *model.Item
	if key != "" {
		if sn := snapshotByKey(run.RunID, pk, key); sn != nil {
			rec, out.Matches = sn.Record, sn.Matches
		}
	} else {
		for i := range pk.col.Items {
			if c := &pk.col.Items[i]; c.ProviderID == pid {
				out.Matches++
				if rec == nil {
					rec = c
				}
			}
		}
	}
	if rec == nil {
		out.State, out.Detail = rawNoItem, "the run's collection returned no item matching the affected item"
		return writeJSONTagged(w, r, out)
	}
	out.ProviderID = rec.ProviderID
	if rec.RawRef == "" || !captureDigestRE.MatchString(rec.RawRef) {
		out.State, out.Detail = rawNoCapture, "the item's canonical record names no raw capture"
		return writeJSONTagged(w, r, out)
	}
	out.Request = rawRequestFor(pk.col, rec.RawRef)
	dir := s.store.RunDir(run.RunID)
	page, size, err := readCapture(dir, rec.RawRef)
	out.Capture = &RawCapture{SHA256: rec.RawRef, Bytes: size}
	switch {
	case errors.Is(err, errCaptureTooLarge):
		out.State, out.Detail = rawTooLarge, "the captured page is larger than this server serves inline; it is in the run's evidence pack (captures/)"
		return writeJSONTagged(w, r, out)
	case err != nil:
		s.log.Error("reading a verified pack's capture", "run", run.RunID, "err", err)
		out.State, out.Detail = rawCaptureBad, "the capture could not be read as verified; it may have changed after verification"
		return writeJSONTagged(w, r, out)
	}
	m, found, err := rawjson.Locate(page, rec.ProviderID)
	switch {
	case err != nil:
		out.State, out.Detail = rawNotJSON, "the captured page cannot be searched: "+err.Error()
		return writeJSONTagged(w, r, out)
	case !found:
		out.State, out.Detail = rawNotLocated, `the captured page holds no object whose "id" (or, for a "<container>/<ts>" ID, "ts") is the item's provider ID`
		return writeJSONTagged(w, r, out)
	}
	out.Location = &RawLocation{Pointer: m.Pointer, MatchedBy: m.MatchedBy, Matches: m.Matches}
	sum := sha256.Sum256(m.Raw)
	out.RawSHA256, out.RawBytes = hex.EncodeToString(sum[:]), len(m.Raw)
	switch {
	case len(m.Raw) > maxRawItemBytes:
		out.State, out.Detail = rawTooLarge, "the item's JSON is larger than this server serves inline; it is in the run's evidence pack (captures/)"
	case !utf8.Valid(m.Raw):
		// A JSON string must carry text: encoding invalid UTF-8 would change bytes (RFC 8259 §8.1).
		out.State, out.Detail = rawNotUTF8, "the item's bytes are not valid UTF-8, so they are not shown as text; they are in the run's evidence pack (captures/)"
	default:
		raw := string(m.Raw)
		out.Raw = &raw
		out.State, out.Detail = rawLocated, "the exact bytes of the item's object in the captured page, unchanged"
	}
	return writeJSONTagged(w, r, out)
}

// findingNames reports whether the verified pack's findings with this signature name provider ID
// pid (the first run that saw the issue: the only side read by provider ID).
func findingNames(pk *issuePack, sig, pid string) bool {
	for _, f := range pk.man.Results.Findings {
		if f.Signature() == sig && f.ProviderID == pid {
			return true
		}
	}
	return false
}

// rawRequestFor returns the request metadata row of the first recorded request whose raw capture
// is ref: method, the allow-list path template it matches, status, page, page-token hash and start.
func rawRequestFor(col *provider.Collection, ref string) *RawRequest {
	for _, rr := range col.Telemetry.Requests {
		if rr.CaptureRef != ref {
			continue
		}
		out := &RawRequest{Seq: rr.Seq, Method: rr.Method, Status: rr.Status, Page: rr.Page, StartedAt: rr.StartedAt,
			DurationMillis: rr.DurationMillis, Retry: rr.Retry}
		if al, ok := allowlists.ByProvider(col.Recipe.Provider); ok {
			if e, ok := al.Template(provider.RoleCollect, rr.Method, rr.Endpoint); ok {
				t, o := e.Path, e.Origin
				out.PathTemplate, out.Origin = &t, &o
			}
		}
		if u, err := url.Parse(rr.Endpoint); err == nil {
			if vals, err := url.ParseQuery(u.RawQuery); err == nil {
				for _, name := range pageTokenParams {
					if v := vals.Get(name); v != "" {
						sum := sha256.Sum256([]byte(v))
						n, h := name, hex.EncodeToString(sum[:])
						out.PageTokenParam, out.PageTokenSHA256 = &n, &h
						break
					}
				}
			}
		}
		return out
	}
	return nil
}

var errCaptureTooLarge = errors.New("capture larger than the inline limit")

// readCapture reads captures/<d[:2]>/<d> of a pack and checks that its SHA-256 is d. size is the
// file's size (also for a page over the limit, which is not read).
func readCapture(packDir, digest string) ([]byte, int64, error) {
	if len(digest) != captureDigestLen {
		return nil, 0, errors.New("bad capture digest")
	}
	f, err := os.Open(filepath.Join(packDir, evidence.DirCaptures, digest[:2], digest))
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	if !st.Mode().IsRegular() {
		return nil, 0, errors.New("capture is not a regular file")
	}
	if st.Size() > maxRawPageBytes {
		return nil, st.Size(), errCaptureTooLarge
	}
	b, err := io.ReadAll(io.LimitReader(f, maxRawPageBytes+1))
	if err != nil {
		return nil, st.Size(), err
	}
	if int64(len(b)) > maxRawPageBytes {
		return nil, int64(len(b)), errCaptureTooLarge
	}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != digest {
		return nil, int64(len(b)), errors.New("capture does not hash to its name")
	}
	return b, int64(len(b)), nil
}
