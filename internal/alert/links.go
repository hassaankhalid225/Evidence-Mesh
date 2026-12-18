package alert

import (
	"fmt"
	"net/url"
	"strings"
)

// Deep links (PRD FR-ALR-02: alerts "MUST contain … a deep link"). When the sender is given the
// web app's base URL (emctl alerts --app-url, emctl schedule --alert-app-url), every alert names
// the page where a person continues:
//
//	drift            <base>/drift/issue?stream=<stream>&signature=<signature>   (the drift issue)
//	seed-incomplete  <base>/runs/<runId>                                         (the run)
//	gap              <base>/gaps?stream=<stream>                                 (the stream's gaps)
//	watch-source     <base>/changes?source=<source id>                           (the source's changes)
//	test             <base>/alerts                                               (the delivery history)
//
// These are the web app's routes (web/src/router.tsx). Without a base URL no link is added: a
// link is never guessed from a request or a host name. The link is not part of the alert's
// identity (its ID and delivery IDs do not depend on it), and it carries only identifiers the
// alert already holds.

// LinkBase is the web app's absolute base URL, without a trailing slash; empty: no links.
type LinkBase struct{ Base string }

// NewLinkBase checks raw: an absolute http(s) URL with a host and no credentials, query or
// fragment. Empty is allowed (no links).
func NewLinkBase(raw string) (LinkBase, error) {
	if raw == "" {
		return LinkBase{}, nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" ||
		u.Fragment != "" || u.Opaque != "" || u.ForceQuery {
		return LinkBase{}, fmt.Errorf("alert: app URL %q must be an absolute http(s) URL without credentials, query or fragment", raw)
	}
	return LinkBase{Base: strings.TrimRight(raw, "/")}, nil
}

// queryValue encodes a query value with %20 for a space (not "+"), as browsers'
// encodeURIComponent does.
func queryValue(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

// For returns the deep link of a, or "" when no base is set or the alert names no page.
func (l LinkBase) For(a Alert) string {
	if l.Base == "" {
		return ""
	}
	switch {
	case a.Kind == KindDrift && a.Drift != nil:
		return l.Base + "/drift/issue?stream=" + queryValue(a.Drift.Stream) + "&signature=" + queryValue(a.Drift.Signature)
	case a.Kind == KindSeed && a.Seed != nil:
		return l.Base + "/runs/" + url.PathEscape(a.Seed.RunID)
	case a.Kind == KindGap:
		return l.Base + "/gaps?stream=" + queryValue(a.Stream)
	case a.Kind == KindWatch && a.Watch != nil:
		return l.Base + "/changes?source=" + queryValue(a.Watch.Source)
	case a.Kind == KindTest:
		return l.Base + "/alerts"
	}
	return ""
}

// Apply returns a with its deep link set (unchanged when no base is set).
func (l LinkBase) Apply(a Alert) Alert {
	if link := l.For(a); link != "" {
		a.Link = link
	}
	return a
}
