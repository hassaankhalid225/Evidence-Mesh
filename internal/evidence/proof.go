package evidence

// Item inclusion proofs (PRD F-EVD-11 / FR-EVD-13, ADR-0004): a small, self-contained file that
// shows one item record was part of a sealed run, without the rest of the pack.
//
// No new commitment is needed. The signed manifest already carries RFC 6962 Merkle roots over the
// canonical JSON of every top-level item: evidence.collectionRoot (collection.json, in collection
// order) and groundTruthRoot (ground-truth.json, sorted; also pre-registered in the signed plan).
// A proof carries one item, its leaf index, the tree size, the audit path, and the signed plan and
// manifest with their RFC 3161 time-stamps and the public keys, so any pack of format v1 can
// produce proofs. Format: EVIDENCE_PACK_SPEC.md §14; checks I01–I12: VERIFYING_EVIDENCE.md.

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strings"
	"testing/fstest"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/merkle"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// ItemProofSchema identifies format version 1 of an item inclusion proof.
const ItemProofSchema = "https://evidencemesh.io/schemas/item-proof/v1"

// The trees an item proof can refer to.
const (
	// TreeCollection is the tree over collection.json items (collection order), root
	// manifest.evidence.collectionRoot, size manifest.evidence.collectionItems.
	TreeCollection = "collection"
	// TreeGroundTruth is the tree over ground-truth.json items (sorted), root
	// manifest.groundTruthRoot (= plan.groundTruthRoot), size plan.groundTruthItems.
	TreeGroundTruth = "ground-truth"
)

// ProofWording states what an item proof shows and does not show.
const ProofWording = "Shows that this one item record is committed to by the signed manifest of one run. " +
	"It discloses no other item and says nothing about them. " + WordingText

// ItemProof is an item inclusion proof (schema item-proof/v1).
type ItemProof struct {
	Schema    string          `json:"schema"`
	RunID     string          `json:"runId"`
	Tree      string          `json:"tree"`
	LeafIndex int             `json:"leafIndex"`
	TreeSize  int             `json:"treeSize"`
	Item      json.RawMessage `json:"item"`      // the item; the leaf is its RFC 8785 canonical form
	AuditPath []string        `json:"auditPath"` // RFC 6962 audit path, leaf to root, lowercase hex
	// Files holds pack files by their pack path, as standard base64 of their exact bytes: the
	// signed plan and manifest envelopes and their time-stamps, plan.json / manifest.json when the
	// envelope signs a digest statement (ADR-0008), and the shipped keys/ and tsa/ files.
	Files   map[string]string `json:"files"`
	Wording string            `json:"wording"`
}

// proofRequiredFiles are the pack files every proof carries.
var proofRequiredFiles = []string{FilePlanEnvelope, FilePlanTimestamp, FileManifestEnvelope, FileManifestTS}

// ProofPathAllowed reports whether rel may appear in an item proof's files.
func ProofPathAllowed(rel string) bool {
	switch rel {
	case FilePlanEnvelope, FilePlanTimestamp, FileManifestEnvelope, FileManifestTS,
		FilePlan, FileManifest, FileKeyHistory, FileTSARoot:
		return true
	}
	parts := strings.Split(rel, "/")
	return len(parts) == 2 && parts[0] == DirKeys && strings.HasSuffix(parts[1], ".pub.pem") && parts[1] != ".pub.pem"
}

// ItemSelector chooses the leaf to prove. Every criterion given must hold; at least one is needed.
type ItemSelector struct {
	Tree string // TreeCollection (also when empty) or TreeGroundTruth
	// Key is the fixture item key (ItemKey): "" to select by the other criteria.
	Key string
	// ProviderID is the provider's ID of the item: "" to select by the other criteria. It also
	// reaches collected items that match no fixture item (no marker).
	ProviderID string
	Index      int // leaf index; -1 to select by the other criteria
}

// ItemKey returns the fixture key of an item: its key, or, for a collected item (which carries
// the marker the fixture planted, not the key), the key in its marker
// EM1-<sourceHash[0:8]>-<key>, where sourceHash is the plan's fixture.sourceHash. "" when neither.
func ItemKey(it model.Item, sourceHash string) string {
	if it.Key != "" {
		return it.Key
	}
	if len(sourceHash) < 8 {
		return ""
	}
	prefix := fixture.MarkerPrefix + sourceHash[:8] + "-"
	if strings.HasPrefix(it.Marker, prefix) && len(it.Marker) > len(prefix) {
		return it.Marker[len(prefix):]
	}
	return ""
}

// BuildItemProofFS builds the inclusion proof of one item of the pack held by fsys. The caller
// must have verified the pack (VerifyFS) first: this function trusts plan.json and manifest.json
// as the signed payloads (V15) and only re-checks that the tree it rebuilds has the signed root.
// Building is deterministic: the same pack and selector give the same proof.
func BuildItemProofFS(fsys fs.FS, sel ItemSelector) (*ItemProof, error) {
	if sel.Tree == "" {
		sel.Tree = TreeCollection
	}
	var plan Plan
	var man Manifest
	if err := readJSON(fsys, FilePlan, &plan); err != nil {
		return nil, err
	}
	if err := readJSON(fsys, FileManifest, &man); err != nil {
		return nil, err
	}
	var items []model.Item
	var wantRoot string
	var wantSize int
	switch sel.Tree {
	case TreeCollection:
		var col provider.Collection
		if err := readJSON(fsys, FileCollection, &col); err != nil {
			return nil, err
		}
		items, wantRoot, wantSize = col.Items, man.Evidence.CollectionRoot, man.Evidence.CollectionItems
	case TreeGroundTruth:
		var gt provider.GroundTruth
		if err := readJSON(fsys, FileGroundTruth, &gt); err != nil {
			return nil, err
		}
		items, wantRoot, wantSize = gt.Items, man.GroundTruthRoot, plan.GroundTruthItems
	default:
		return nil, fmt.Errorf("evidence: unknown tree %q (use %q or %q)", sel.Tree, TreeCollection, TreeGroundTruth)
	}
	if len(items) != wantSize {
		return nil, fmt.Errorf("evidence: %s tree has %d items but the signed count is %d", sel.Tree, len(items), wantSize)
	}
	idx, err := selectLeaf(items, sel, plan.Fixture.SourceHash)
	if err != nil {
		return nil, err
	}
	leaves := make([][]byte, len(items))
	hashes := make([]merkle.Hash, len(items))
	for i, it := range items {
		if leaves[i], err = canon.Marshal(it); err != nil {
			return nil, fmt.Errorf("evidence: canonicalise item %d: %w", i, err)
		}
		hashes[i] = merkle.LeafHash(leaves[i])
	}
	root := merkle.RootFromLeafHashes(hashes)
	if hex.EncodeToString(root[:]) != wantRoot {
		return nil, fmt.Errorf("evidence: %s tree root does not match the signed root; verify the pack", sel.Tree)
	}
	path, err := merkle.InclusionProof(hashes, idx)
	if err != nil {
		return nil, err
	}
	p := &ItemProof{
		Schema: ItemProofSchema, RunID: man.RunID, Tree: sel.Tree, LeafIndex: idx, TreeSize: len(items),
		Item: leaves[idx], AuditPath: make([]string, len(path)), Files: map[string]string{}, Wording: ProofWording,
	}
	for i, h := range path {
		p.AuditPath[i] = hex.EncodeToString(h[:])
	}
	add := func(rel string) error {
		b, err := fs.ReadFile(fsys, rel)
		if err != nil {
			return err
		}
		p.Files[rel] = base64.StdEncoding.EncodeToString(b)
		return nil
	}
	for _, rel := range proofRequiredFiles {
		if err := add(rel); err != nil {
			return nil, err
		}
	}
	// A digest-statement envelope (ADR-0008) signs plan.json / manifest.json by hash: ship the file.
	for env, payload := range map[string]string{FilePlanEnvelope: FilePlan, FileManifestEnvelope: FileManifest} {
		e, err := UnmarshalEnvelope(mustDecode(p.Files[env]))
		if err != nil {
			return nil, err
		}
		if e.PayloadType == PayloadTypeDigestStatement {
			if err := add(payload); err != nil {
				return nil, err
			}
		}
	}
	entries, _ := fs.ReadDir(fsys, DirKeys)
	for _, e := range entries {
		if rel := DirKeys + "/" + e.Name(); !e.IsDir() && ProofPathAllowed(rel) {
			if err := add(rel); err != nil {
				return nil, err
			}
		}
	}
	if _, err := fs.Stat(fsys, FileTSARoot); err == nil {
		if err := add(FileTSARoot); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func mustDecode(s string) []byte {
	b, _ := base64.StdEncoding.DecodeString(s)
	return b
}

func readJSON(fsys fs.FS, rel string, v any) error {
	b, err := fs.ReadFile(fsys, rel)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("evidence: %s: %w", rel, err)
	}
	return nil
}

// selectLeaf returns the leaf index chosen by sel. Criteria that name several leaves (a
// duplicated item, for example) must be narrowed, for example with Index.
func selectLeaf(items []model.Item, sel ItemSelector, sourceHash string) (int, error) {
	if sel.Key == "" && sel.ProviderID == "" && sel.Index < 0 {
		return 0, errors.New("evidence: select an item by key, provider ID or leaf index")
	}
	if sel.Index >= len(items) {
		return 0, fmt.Errorf("evidence: leaf index %d out of range: the %s tree has %d items", sel.Index, sel.Tree, len(items))
	}
	var match []string
	idx := -1
	for i, it := range items {
		if (sel.Index < 0 || i == sel.Index) && (sel.Key == "" || ItemKey(it, sourceHash) == sel.Key) &&
			(sel.ProviderID == "" || it.ProviderID == sel.ProviderID) {
			match = append(match, fmt.Sprint(i))
			idx = i
		}
	}
	switch len(match) {
	case 0:
		return 0, fmt.Errorf("evidence: no item in the %s tree (%d items) matches %s", sel.Tree, len(items), describeSelector(sel))
	case 1:
		return idx, nil
	}
	return 0, fmt.Errorf("evidence: %s matches %d leaves of the %s tree (indices %s); choose one by leaf index",
		describeSelector(sel), len(match), sel.Tree, strings.Join(match, ", "))
}

func describeSelector(sel ItemSelector) string {
	var parts []string
	if sel.Key != "" {
		parts = append(parts, fmt.Sprintf("key %q", sel.Key))
	}
	if sel.ProviderID != "" {
		parts = append(parts, fmt.Sprintf("provider ID %q", sel.ProviderID))
	}
	if sel.Index >= 0 {
		parts = append(parts, fmt.Sprintf("leaf index %d", sel.Index))
	}
	return strings.Join(parts, ", ")
}

// Marshal renders the proof as indented JSON with a trailing newline (deterministic: struct fields
// in a fixed order, files sorted by name, no HTML escaping).
func (p *ItemProof) Marshal() ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(p); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// ProofExpect is what the recipient expects a proof to be about. Empty fields are not checked.
type ProofExpect struct {
	Key   string // the item key the recipient was told about (emverify --item)
	RunID string // the run the recipient was told about (emverify --run)
}

// ProofReport is the outcome of verifying an item proof.
type ProofReport struct {
	OK           bool        `json:"ok"`
	Checks       []Check     `json:"checks"`
	RunID        string      `json:"runId,omitempty"`
	Tree         string      `json:"tree,omitempty"`
	LeafIndex    int         `json:"leafIndex"`
	TreeSize     int         `json:"treeSize"`
	Item         *model.Item `json:"item,omitempty"`
	ItemKey      string      `json:"itemKey,omitempty"` // fixture key (ItemKey), from the key or the marker
	Verdict      string      `json:"verdict,omitempty"` // the run's recorded verdict, from the verified manifest
	PlanTime     time.Time   `json:"planTime"`
	ManifestTime time.Time   `json:"manifestTime"`
}

// proofCheckIDs maps the shared signature checks (verifySignedCore) to their proof check IDs.
var proofCheckIDs = map[string]string{
	"V00": "I01", "V01": "I02", "V02": "I03", "V03": "I04", "V04": "I05",
	"V05": "I06", "V06": "I07", "V07": "I08", "V17": "I09",
}

// VerifyItemProof checks an item proof completely and offline: the proof's form (I01), the plan and
// manifest signatures, time-stamps and key history exactly as for a pack (I02–I09, the V01–V07
// and V17 rules), that the manifest belongs to the plan and to the run the proof names (I10), and
// that the item's leaf with the audit path reproduces the signed root at the signed tree size
// (I11). With expectations, I12 checks the item key and run ID. If I01 fails nothing else is run.
func VerifyItemProof(data []byte, opts VerifyOptions, want ProofExpect) *ProofReport {
	rep := &ProofReport{}
	core := &Report{}
	defer func() { rep.finish(core) }()

	p, files, leaf, problems := parseProof(data)
	if len(problems) > 0 {
		core.add("I01", "Proof file format", false, strings.Join(problems, "; "))
		return rep
	}
	core.add("I01", "Proof file format", true, fmt.Sprintf("%s, %d files", ItemProofSchema, len(files)))
	rep.RunID, rep.Tree, rep.LeafIndex, rep.TreeSize = p.RunID, p.Tree, p.LeafIndex, p.TreeSize
	var it model.Item
	if json.Unmarshal(leaf, &it) == nil {
		rep.Item = &it
	}

	fsys := fstest.MapFS{}
	for name, b := range files {
		fsys[name] = &fstest.MapFile{Data: b, Mode: 0o444}
	}
	read := func(rel string) []byte {
		b, err := fs.ReadFile(fsys, rel)
		if err != nil {
			core.add("V00", "read "+rel, false, err.Error())
			return nil
		}
		return b
	}
	sc := verifySignedCore(fsys, opts, core, read)
	rep.PlanTime, rep.ManifestTime = core.PlanTime, core.ManifestTime
	runID := p.RunID
	if sc.planPayload != nil && sc.manPayload != nil {
		var plan Plan
		var man Manifest
		perr, merr := json.Unmarshal(sc.planPayload, &plan), json.Unmarshal(sc.manPayload, &man)
		var bad []string
		if perr != nil || plan.Schema != PlanSchema {
			bad = append(bad, "plan payload is not a "+PlanSchema+" plan")
		}
		if merr != nil || man.Schema != ManifestSchema {
			bad = append(bad, "manifest payload is not a "+ManifestSchema+" manifest")
		}
		if sha256Hex(sc.planPayload) != man.PlanPayloadSHA256 {
			bad = append(bad, "manifest.planPayloadSha256 does not match the plan")
		}
		if plan.GroundTruthRoot != man.GroundTruthRoot {
			bad = append(bad, "plan and manifest groundTruthRoot differ")
		}
		if man.RunID != p.RunID {
			bad = append(bad, fmt.Sprintf("the manifest is for run %s, the proof names %s", man.RunID, p.RunID))
		}
		core.add("I10", "Manifest belongs to this plan and run", len(bad) == 0, orDetail(bad,
			fmt.Sprintf("run %s; planPayloadSha256 and groundTruthRoot match", man.RunID)))
		runID = man.RunID
		rep.Verdict = string(man.Results.Verdict)
		rep.ItemKey = ItemKey(it, plan.Fixture.SourceHash)

		root, size, field := man.Evidence.CollectionRoot, man.Evidence.CollectionItems, "manifest evidence.collectionRoot, evidence.collectionItems"
		if p.Tree == TreeGroundTruth {
			root, size, field = man.GroundTruthRoot, plan.GroundTruthItems, "manifest groundTruthRoot, plan groundTruthItems"
		}
		core.add("I11", "Item included in the signed Merkle tree", inclusionHolds(leaf, p, root, size),
			fmt.Sprintf("leaf %d of %d (signed size %d) in the %s tree; leaf hash %s; signed root %s (%s)",
				p.LeafIndex, p.TreeSize, size, p.Tree, short(leafHashHex(leaf)), short(root), field))
	}
	if want.Key != "" || want.RunID != "" {
		var bad []string
		if want.Key != "" && rep.ItemKey != want.Key {
			bad = append(bad, fmt.Sprintf("item key is %q, expected %q", rep.ItemKey, want.Key))
		}
		if want.RunID != "" && runID != want.RunID {
			bad = append(bad, fmt.Sprintf("run is %s, expected %s", runID, want.RunID))
		}
		core.add("I12", "Proof is for the expected item and run", len(bad) == 0, orDetail(bad,
			strings.TrimSpace(fmt.Sprintf("%s %s", labelIf("item", want.Key), labelIf("run", want.RunID)))))
	}
	return rep
}

func labelIf(label, v string) string {
	if v == "" {
		return ""
	}
	return fmt.Sprintf("%s %q", label, v)
}

func orDetail(problems []string, ok string) string {
	if len(problems) > 0 {
		return strings.Join(problems, "; ")
	}
	return ok
}

func leafHashHex(leaf []byte) string {
	h := merkle.LeafHash(leaf)
	return hex.EncodeToString(h[:])
}

// inclusionHolds is the I11 rule: the proof's tree size is the signed size, and the RFC 9162
// §2.1.3.2 verification of the leaf at LeafIndex with AuditPath gives the signed root.
func inclusionHolds(leaf []byte, p *ItemProof, rootHex string, size int) bool {
	if p.TreeSize != size {
		return false
	}
	rb, err := hex.DecodeString(rootHex)
	if err != nil || len(rb) != merkle.HashSize {
		return false
	}
	var root merkle.Hash
	copy(root[:], rb)
	path := make([]merkle.Hash, len(p.AuditPath))
	for i, s := range p.AuditPath {
		b, _ := hex.DecodeString(s) // I01 checked: 64 lowercase hex characters
		copy(path[i][:], b)
	}
	return merkle.VerifyInclusion(merkle.LeafHash(leaf), p.LeafIndex, p.TreeSize, path, root) == nil
}

// parseProof decodes a proof strictly. It returns the proof, its files decoded, the leaf (the
// canonical item) and every problem found (I01).
func parseProof(data []byte) (*ItemProof, map[string][]byte, []byte, []string) {
	var p ItemProof
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return nil, nil, nil, []string{"not an item proof: " + err.Error()}
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, nil, []string{"trailing data after the proof"}
	}
	var problems []string
	if p.Schema != ItemProofSchema {
		problems = append(problems, fmt.Sprintf("schema %q, want %q", p.Schema, ItemProofSchema))
	}
	if p.RunID == "" {
		problems = append(problems, "runId is empty")
	}
	if p.Tree != TreeCollection && p.Tree != TreeGroundTruth {
		problems = append(problems, fmt.Sprintf("tree %q, want %q or %q", p.Tree, TreeCollection, TreeGroundTruth))
	}
	if p.TreeSize < 1 || p.LeafIndex < 0 || p.LeafIndex >= p.TreeSize {
		problems = append(problems, fmt.Sprintf("leafIndex %d not in a tree of size %d", p.LeafIndex, p.TreeSize))
	}
	if p.AuditPath == nil {
		problems = append(problems, "auditPath is missing")
	}
	for i, h := range p.AuditPath {
		if !isLowerHex64(h) {
			problems = append(problems, fmt.Sprintf("auditPath[%d] is not 64 lowercase hex characters", i))
		}
	}
	leaf, err := canon.Canonicalize(p.Item)
	if err != nil || len(leaf) == 0 || leaf[0] != '{' {
		problems = append(problems, "item is not a JSON object in the EvidenceMesh RFC 8785 profile")
	}
	files := map[string][]byte{}
	names := make([]string, 0, len(p.Files))
	for name := range p.Files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !ProofPathAllowed(name) {
			problems = append(problems, fmt.Sprintf("file %q is not allowed in a proof", name))
			continue
		}
		b, err := base64.StdEncoding.DecodeString(p.Files[name])
		if err != nil {
			problems = append(problems, fmt.Sprintf("file %q is not standard base64", name))
			continue
		}
		files[name] = b
	}
	for _, name := range proofRequiredFiles {
		if _, ok := p.Files[name]; !ok {
			problems = append(problems, fmt.Sprintf("file %q is missing", name))
		}
	}
	return &p, files, leaf, problems
}

func (r *ProofReport) finish(core *Report) {
	r.Checks = r.Checks[:0]
	for _, c := range core.Checks {
		if id, ok := proofCheckIDs[c.ID]; ok {
			c.ID = id
			c.Detail = strings.NewReplacer("shipped inside the pack", "shipped inside the proof",
				"shipped in the pack", "shipped in the proof").Replace(c.Detail)
		}
		r.Checks = append(r.Checks, c)
	}
	sort.SliceStable(r.Checks, func(i, j int) bool { return r.Checks[i].ID < r.Checks[j].ID })
	// Inclusion is proven only if every check passed and I11 ran.
	r.OK = false
	for _, c := range r.Checks {
		if !c.OK {
			r.OK = false
			return
		}
		if c.ID == "I11" {
			r.OK = true
		}
	}
}

// Text renders the proof report for terminals.
func (r *ProofReport) Text() string {
	var b strings.Builder
	for _, c := range r.Checks {
		mark := "PASS"
		if !c.OK {
			mark = "FAIL"
		} else if c.Warning {
			mark = "WARN"
		}
		fmt.Fprintf(&b, "[%s] %s %s — %s\n", mark, c.ID, c.Title, c.Detail)
	}
	if !r.OK {
		b.WriteString("\nRESULT: ITEM PROOF VERIFICATION FAILED. Nothing is proven about this item.\n")
		return b.String()
	}
	key, kind, pid := r.ItemKey, "", ""
	if r.Item != nil {
		kind, pid = r.Item.Kind, r.Item.ProviderID
	}
	what := "collected record"
	if r.Tree == TreeGroundTruth {
		what = "expected (ground-truth) record, pre-registered in the signed plan"
	}
	fmt.Fprintf(&b, "\nRESULT: item inclusion proven. The %s with key %q (kind %s, provider ID %q) is leaf %d of %d of the %s tree of run %s, "+
		"whose manifest was time-stamped at %s. Recorded test verdict of that run: %s.\n",
		what, key, kind, pid, r.LeafIndex, r.TreeSize, r.Tree, r.RunID, r.ManifestTime.UTC().Format(time.RFC3339), r.Verdict)
	b.WriteString("This shows that the item record was part of the run's signed evidence. It discloses nothing about the other items, " +
		"and is not a statement that any method is valid.\n")
	return b.String()
}
