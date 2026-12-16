package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Pagination of the ledger-derived lists GET /api/v1/drift/events, /api/v1/drift/issues and
// /api/v1/gaps.
//
// A page cursor names the last item of the previous page by its position in the ledger, together
// with the hash of a ledger entry (the "anchor"). The next page starts strictly after that
// position. Before serving the next page the server checks that the ledger it now serves still
// holds the anchor entry with the same hash. If it does not (the ledger was replaced, rebuilt or
// truncated since the cursor was issued), the answer is 409 ledger-changed: the client must start
// again from the first page. A page is therefore never computed against a different history from
// the one the earlier pages came from, and no item is skipped without the client being told.
// Each entry's hash covers the previous entry's hash, so a matching anchor also proves that every
// entry before it is unchanged: the pages already returned are still part of the served ledger.
//
// Cursors are not signed. Forging one can only pick another starting point in the same verified
// ledger, which a client could ask for anyway; the anchor hash is what catches a cursor that
// comes from a different ledger.
//
// Cursor fields, joined with "|" and encoded as base64url without padding:
//
//	v1 | list | filter | seq | index | hash
//
//   - list: "events", "issues" or "gaps"; a cursor only works on the list that issued it.
//   - filter: the first 16 hex digits of the SHA-256 of the list's filters (stream, status); a
//     cursor only works with the filters it was issued for.
//   - events: seq is the ledger entry of the last event returned, index the event's position
//     within that entry, hash that entry's hash.
//   - gaps: seq is the ledger entry of the last gap returned, index is 0, hash that entry's hash.
//   - issues: the issue list is the drift state after the whole ledger, so any new ledger entry
//     can change it. The anchor is the ledger's last entry when the first page was served: seq is
//     that entry, hash its hash, and index the position of the last issue returned in the list of
//     all issues (sorted by stream, then signature). A ledger that has grown since then gives 409.
//
// Events and gaps are listed in ledger order, oldest first, and the ledger is append-only, so a
// ledger that has only grown keeps every earlier position: new entries simply appear on later
// pages.

// Page size limits for the paginated ledger lists.
const (
	defaultPageLimit = 100
	maxPageLimit     = 500
)

// Lists that take a page cursor.
const (
	listEvents = "events"
	listIssues = "issues"
	listGaps   = "gaps"
)

const cursorVersion = "v1"

var (
	hex16RE = regexp.MustCompile(`^[0-9a-f]{16}$`)
	hex64RE = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// pageCursor is a decoded page cursor; see the comment at the top of this file.
type pageCursor struct {
	list   string
	filter string
	seq    int
	index  int
	hash   string
}

func (c pageCursor) encode() string {
	raw := strings.Join([]string{cursorVersion, c.list, c.filter, strconv.Itoa(c.seq), strconv.Itoa(c.index), c.hash}, "|")
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// filterKey binds a cursor to the filters of the request that issued it. The values are given
// in a fixed order per list, so equal filters give equal keys.
func filterKey(list string, values ...string) string {
	h := sha256.New()
	h.Write([]byte(list))
	for _, v := range values {
		h.Write([]byte{0})
		h.Write([]byte(v))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// nonNegInt parses a decimal integer written the way strconv.Itoa writes it (no sign, no
// leading zeros), so every cursor has exactly one valid spelling.
func nonNegInt(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || strconv.Itoa(n) != s {
		return 0, false
	}
	return n, true
}

// decodePageCursor checks a cursor's form and that it belongs to this list and these filters.
// Whether it matches the served ledger is checked later, against the snapshot.
func decodePageCursor(s, list, filter string) (pageCursor, *Problem) {
	bad := func(why string) (pageCursor, *Problem) {
		return pageCursor{}, badRequest("cursor " + why + "; pass back the nextCursor of the previous page unchanged")
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return bad("is not base64url without padding")
	}
	parts := strings.Split(string(b), "|")
	if len(parts) != 6 || parts[0] != cursorVersion {
		return bad("is malformed")
	}
	c := pageCursor{list: parts[1], filter: parts[2], hash: parts[5]}
	var ok1, ok2 bool
	c.seq, ok1 = nonNegInt(parts[3])
	c.index, ok2 = nonNegInt(parts[4])
	if !ok1 || !ok2 || !hex16RE.MatchString(c.filter) || !hex64RE.MatchString(c.hash) {
		return bad("is malformed")
	}
	if c.encode() != s { // one spelling per cursor
		return bad("is not in canonical form")
	}
	if c.list != list {
		return bad(fmt.Sprintf("was issued by another list (%s)", c.list))
	}
	if c.filter != filter {
		return bad("was issued for different filters (stream or status); use the same filters on every page")
	}
	return c, nil
}

// ledgerChanged is the answer when a cursor's anchor entry is not in the served ledger.
func ledgerChanged(detail string) *Problem {
	return newProblem(http.StatusConflict, ProblemLedgerChanged, detail+"; start again from the first page (without cursor)")
}

// checkAnchor checks that the served ledger still holds the cursor's anchor entry, unchanged.
func checkAnchor(snap *snapshot, c pageCursor) *Problem {
	entries := snap.ledger.Entries
	if c.seq >= len(entries) {
		return ledgerChanged(fmt.Sprintf("the cursor refers to ledger entry %d, but the served ledger has only %d entries (it was replaced or truncated since the cursor was issued)",
			c.seq, len(entries)))
	}
	if entries[c.seq].Hash != c.hash {
		return ledgerChanged(fmt.Sprintf("ledger entry %d no longer has the hash the cursor was issued for (the ledger was replaced or rebuilt since then)", c.seq))
	}
	return nil
}

// pageLimit parses the limit query parameter of a paginated ledger list.
func pageLimit(q url.Values) (int, *Problem) {
	v := q.Get("limit")
	if v == "" {
		return defaultPageLimit, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > maxPageLimit {
		return 0, badRequest(fmt.Sprintf("limit must be an integer from 1 to %d", maxPageLimit))
	}
	return n, nil
}

// pageRequest is the parsed limit and cursor of one paginated request.
type pageRequest struct {
	limit  int
	filter string
	after  *pageCursor // nil on the first page
}

// parsePage reads limit and cursor for list with the given filter values.
func parsePage(q url.Values, list string, filters ...string) (pageRequest, *Problem) {
	pr := pageRequest{filter: filterKey(list, filters...)}
	var p *Problem
	if pr.limit, p = pageLimit(q); p != nil {
		return pr, p
	}
	if v := q.Get("cursor"); v != "" {
		c, p := decodePageCursor(v, list, pr.filter)
		if p != nil {
			return pr, p
		}
		pr.after = &c
	}
	return pr, nil
}

// pageEvents returns one page of snap.events (ledger order) matching keep, and the cursor of the
// next page (nil on the last page).
func pageEvents(snap *snapshot, pr pageRequest, keep func(DriftEvent) bool) ([]DriftEvent, *string, *Problem) {
	start := 0
	if c := pr.after; c != nil {
		if p := checkAnchor(snap, *c); p != nil {
			return nil, nil, p
		}
		if c.index >= len(snap.ledger.Entries[c.seq].Events) {
			return nil, nil, badRequest("cursor names an event the ledger entry does not have; pass back the nextCursor of the previous page unchanged")
		}
		start = sort.Search(len(snap.events), func(i int) bool {
			return snap.events[i].Seq > c.seq || (snap.events[i].Seq == c.seq && snap.eventIndex[i] > c.index)
		})
	}
	out, last := []DriftEvent{}, -1 // last: index in snap.events of the last item in out
	for i := start; i < len(snap.events); i++ {
		if !keep(snap.events[i]) {
			continue
		}
		if len(out) == pr.limit { // one more item matches: there is a next page
			e := snap.events[last]
			next := pageCursor{list: listEvents, filter: pr.filter, seq: e.Seq, index: snap.eventIndex[last],
				hash: snap.ledger.Entries[e.Seq].Hash}.encode()
			return out, &next, nil
		}
		out, last = append(out, snap.events[i]), i
	}
	return out, nil, nil
}

// pageGaps returns one page of snap.gaps (ledger order) matching keep and the next cursor.
func pageGaps(snap *snapshot, pr pageRequest, keep func(GapEntry) bool) ([]GapEntry, *string, *Problem) {
	start := 0
	if c := pr.after; c != nil {
		if p := checkAnchor(snap, *c); p != nil {
			return nil, nil, p
		}
		if snap.ledger.Entries[c.seq].Observation.Gap == nil || c.index != 0 {
			return nil, nil, badRequest("cursor names a ledger entry that is not a gap; pass back the nextCursor of the previous page unchanged")
		}
		start = sort.Search(len(snap.gaps), func(i int) bool { return snap.gaps[i].Seq > c.seq })
	}
	out := []GapEntry{}
	for i := start; i < len(snap.gaps); i++ {
		if !keep(snap.gaps[i]) {
			continue
		}
		if len(out) == pr.limit { // one more item matches: there is a next page
			g := out[len(out)-1]
			next := pageCursor{list: listGaps, filter: pr.filter, seq: g.Seq, hash: snap.ledger.Entries[g.Seq].Hash}.encode()
			return out, &next, nil
		}
		out = append(out, snap.gaps[i])
	}
	return out, nil, nil
}

// pageIssues returns one page of snap.issues (stream, then signature) matching keep and the next
// cursor. Issue cursors are anchored on the ledger's last entry, so they stop working as soon as
// the ledger grows (the issues' states may have changed).
func pageIssues(snap *snapshot, pr pageRequest, keep func(DriftIssue) bool) ([]DriftIssue, *string, *Problem) {
	start := 0
	if c := pr.after; c != nil {
		if p := checkAnchor(snap, *c); p != nil {
			return nil, nil, p
		}
		if n := len(snap.ledger.Entries); c.seq != n-1 {
			return nil, nil, ledgerChanged(fmt.Sprintf("the ledger has %d new entries since the first page, so the drift issues may have changed state", n-1-c.seq))
		}
		if c.index >= len(snap.issues) {
			return nil, nil, badRequest("cursor names an issue the ledger does not have; pass back the nextCursor of the previous page unchanged")
		}
		start = c.index + 1
	}
	out, last := []DriftIssue{}, -1 // last: index in snap.issues of the last item in out
	for i := start; i < len(snap.issues); i++ {
		if !keep(snap.issues[i]) {
			continue
		}
		if len(out) == pr.limit { // one more item matches: there is a next page
			head := len(snap.ledger.Entries) - 1
			next := pageCursor{list: listIssues, filter: pr.filter, seq: head, index: last,
				hash: snap.ledger.Entries[head].Hash}.encode()
			return out, &next, nil
		}
		out, last = append(out, snap.issues[i]), i
	}
	return out, nil, nil
}
