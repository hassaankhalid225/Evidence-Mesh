package evidence

import (
	"strings"
	"testing"
)

func TestPackPathAllowed(t *testing.T) {
	hex64 := strings.Repeat("ab", 32)
	for _, p := range []string{FilePlan, FileManifestTS, FileTSARoot, FileKeyHistory,
		FileVerifyGuide, "keys/abc.pub.pem", "captures/ab/" + hex64,
		"archive-timestamps/0001.json", "archive-timestamps/0001.tsr", "archive-timestamps/9999.tsr"} {
		if !PackPathAllowed(p) {
			t.Errorf("%s refused", p)
		}
	}
	for _, p := range []string{"", ".", "../plan.json", "plan.json/x", "notes.txt", "keys/abc.pem", "keys/x/abc.pub.pem",
		"captures/" + hex64, "captures/cd/" + hex64, "captures/ab/" + strings.ToUpper(hex64), "captures/ab/" + hex64 + "/x",
		"tsa/other.pem", "keys/../plan.json",
		// Archive timestamps (ADR-0022): four digits from 0001, .json or .tsr, directly in the directory.
		"archive-timestamps/0000.json", "archive-timestamps/1.json", "archive-timestamps/00001.tsr",
		"archive-timestamps/0001.txt", "archive-timestamps/0001", "archive-timestamps/x/0001.tsr",
		"archive-timestamps/000a.tsr", "archive/0001.tsr", "archive-timestamps"} {
		if PackPathAllowed(p) {
			t.Errorf("%s allowed", p)
		}
	}
}
