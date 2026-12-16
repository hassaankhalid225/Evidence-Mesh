package evidence

import (
	"strings"
	"testing"
)

func TestPackPathAllowed(t *testing.T) {
	hex64 := strings.Repeat("ab", 32)
	for _, p := range []string{FilePlan, FileManifestTS, FileTSARoot, FileKeyHistory,
		FileVerifyGuide, "keys/abc.pub.pem", "captures/ab/" + hex64} {
		if !PackPathAllowed(p) {
			t.Errorf("%s refused", p)
		}
	}
	for _, p := range []string{"", ".", "../plan.json", "plan.json/x", "notes.txt", "keys/abc.pem", "keys/x/abc.pub.pem",
		"captures/" + hex64, "captures/cd/" + hex64, "captures/ab/" + strings.ToUpper(hex64), "captures/ab/" + hex64 + "/x",
		"tsa/other.pem", "keys/../plan.json"} {
		if PackPathAllowed(p) {
			t.Errorf("%s allowed", p)
		}
	}
}
