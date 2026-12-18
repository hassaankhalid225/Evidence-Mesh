package evidence

import "strings"

// PackPathAllowed reports whether rel (slash-separated, relative to the pack root) is a file name
// of the evidence pack layout (EVIDENCE_PACK_SPEC.md §2). It is the one definition of the layout
// shared by the verifier (check V13), the server that serves a pack as a ZIP
// (GET /api/v1/runs/{runId}/pack) and the reader of such archives (internal/packzip), so the
// three cannot drift apart.
func PackPathAllowed(rel string) bool {
	switch rel {
	case FilePlan, FilePlanEnvelope, FilePlanTimestamp, FileManifest, FileManifestEnvelope, FileManifestTS,
		FileGroundTruth, FileCollection, FileTSARoot, FileVerifyGuide, FileKeyHistory,
		FilePreRegistration, FilePreRegistrationEnvelope, FilePreRegistrationTimestamp:
		return true
	}
	parts := strings.Split(rel, "/")
	switch {
	case len(parts) == 2 && parts[0] == DirKeys:
		return strings.HasSuffix(parts[1], ".pub.pem")
	case len(parts) == 2 && parts[0] == DirArchiveTimestamps:
		// Archive timestamps added after sealing (ADR-0022); V21 checks numbering and pairing.
		return IsArchiveTimestampPath(rel)
	case len(parts) == 3 && parts[0] == DirCaptures:
		return isLowerHex64(parts[2]) && parts[1] == parts[2][:2]
	}
	return false
}
