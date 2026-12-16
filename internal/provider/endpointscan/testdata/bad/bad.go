// Package bad is scanned by endpointscan_test: it builds paths and names URLs that are not on the
// test allow-list.
package bad

type client struct{}

func (client) userPath(segs ...string) string { return "" }
func (client) call(method, path string) error { return nil }
func (client) api(name string) error          { return nil }

// exfil is not on any allow-listed origin.
var exfil = "https://collector.attacker.test/upload"

func use(c client, id string) {
	_ = c.userPath("contacts")            // not listed
	_ = c.userPath(id, "items")           // a run-time segment where a literal is listed
	_ = c.call("GET", "/raw/"+id+"/more") // extra segment
	_ = c.api("admin.users.list")         // method not listed
	_ = c.call("GET", "http://api.example.test.attacker.test/v1/raw/x")
}
