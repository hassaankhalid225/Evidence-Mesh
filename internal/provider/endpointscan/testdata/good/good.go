// Package good is scanned by endpointscan_test: every path it builds is on the test allow-list.
package good

import "net/url"

// DocList is documentation; URLs in Doc constants are never requested.
const DocList = "https://docs.example.test/list"

// ScopeRead is an OAuth scope identifier, not an endpoint.
const ScopeRead = "https://auth.example.test/scope/read"

// DefaultBaseURL is on an allow-listed origin.
const DefaultBaseURL = "https://api.example.test/v1"

const itemsSeg = "items"

type client struct{}

func (client) userPath(segs ...string) string      { return "" }
func (client) call(method, path string) error      { return nil }
func (client) api(name string, v url.Values) error { return nil }

func use(c client, id, next string) {
	_ = c.userPath(itemsSeg)
	_ = c.userPath("items", id, "$value")
	_ = c.call("GET", "/raw/"+url.PathEscape(id)+"?x=1")
	p := "/raw/" + id
	_ = c.call("DELETE", p)
	_ = c.call("GET", next) // entirely run-time data: left to the runtime guard
	m := "conversations.history"
	if id == "" {
		m = "conversations.replies"
	}
	_ = c.api(m, nil)
	_ = c.api("conversations.history", nil)
}
