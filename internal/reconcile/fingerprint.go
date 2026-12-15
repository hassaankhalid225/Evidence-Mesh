package reconcile

import (
	"bytes"
	"encoding/json"
	"sort"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// Fingerprint returns the sorted set of JSON "path:type" pairs seen across the raw list/page
// responses of a collection, e.g. "$.items[].fields.subject:string". Array indices are collapsed
// and map keys that look like provider data (inside "fields") are kept, because a field
// disappearing from responses is exactly the drift we want to see.
//
// Only successful (HTTP 200) JSON responses are fingerprinted; binary downloads are skipped.
func Fingerprint(col *provider.Collection, store capture.Store) ([]string, error) {
	seen := map[string]bool{}
	done := map[string]bool{}
	for _, r := range col.Telemetry.Requests {
		if r.Status != 200 || r.CaptureRef == "" || done[r.CaptureRef] {
			continue
		}
		done[r.CaptureRef] = true
		b, err := store.Get(r.CaptureRef)
		if err != nil {
			return nil, err
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			continue // not JSON (e.g. attachment content)
		}
		walk("$", v, seen)
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}

func walk(path string, v any, seen map[string]bool) {
	switch t := v.(type) {
	case map[string]any:
		seen[path+":object"] = true
		for k, c := range t {
			walk(path+"."+k, c, seen)
		}
	case []any:
		seen[path+":array"] = true
		for _, c := range t {
			walk(path+"[]", c, seen)
		}
	case string:
		seen[path+":string"] = true
	case json.Number:
		seen[path+":number"] = true
	case bool:
		seen[path+":bool"] = true
	case nil:
		seen[path+":null"] = true
	}
}
