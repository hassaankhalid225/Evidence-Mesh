package bundle

import (
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// PathAllowed reports whether rel (slash-separated, relative to the period pack root) is a file
// name of the period pack layout (EVIDENCE_PACK_SPEC.md §12): the signed index, the ledger, the
// reader's guide, the shipped keys and TSA root, and run packs under runs/<runId>/, whose own
// files follow evidence.PackPathAllowed. It is the same layout as P09 and, inside each run pack,
// V13 accept; P09 additionally requires every run directory to be listed in the index. The ZIP
// reader (internal/packzip) uses it to refuse an archive entry outside the layout before anything
// is verified.
func PathAllowed(rel string) bool {
	switch rel {
	case FileIndex, FileIndexEnvelope, FileIndexTS, FileLedger, FileGuide, evidence.FileKeyHistory, evidence.FileTSARoot:
		return true
	}
	parts := strings.SplitN(rel, "/", 3)
	switch {
	case len(parts) == 2 && parts[0] == evidence.DirKeys:
		return strings.HasSuffix(parts[1], ".pub.pem")
	case len(parts) == 2 && parts[0] == evidence.DirArchiveTimestamps:
		// Archive timestamps added after sealing (ADR-0022); P12 checks numbering and pairing.
		return evidence.IsArchiveTimestampPath(rel)
	case len(parts) == 3 && parts[0] == DirRuns:
		return runIDRE.MatchString(parts[1]) && evidence.PackPathAllowed(parts[2])
	}
	return false
}
