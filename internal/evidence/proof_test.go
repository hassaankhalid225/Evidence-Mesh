package evidence_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

func proofFromDir(t *testing.T, dir string, sel evidence.ItemSelector) *evidence.ItemProof {
	t.Helper()
	p, err := evidence.BuildItemProofFS(os.DirFS(dir), sel)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func marshalProof(t *testing.T, p *evidence.ItemProof) []byte {
	t.Helper()
	b, err := p.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func proofFailed(r *evidence.ProofReport) []string {
	var out []string
	for _, c := range r.Checks {
		if !c.OK {
			out = append(out, c.ID+" "+c.Title+": "+c.Detail)
		}
	}
	return out
}

func proofCheck(r *evidence.ProofReport, id string) (evidence.Check, bool) {
	for _, c := range r.Checks {
		if c.ID == id {
			return c, true
		}
	}
	return evidence.Check{}, false
}

// mustFail asserts that verification fails and that check id is among the failures.
func mustFail(t *testing.T, name string, r *evidence.ProofReport, id string) {
	t.Helper()
	if r.OK {
		t.Errorf("%s: proof verified", name)
		return
	}
	if c, ok := proofCheck(r, id); !ok || c.OK {
		t.Errorf("%s: expected %s to fail; failures: %v", name, id, proofFailed(r))
	}
}

func clone(p *evidence.ItemProof) *evidence.ItemProof {
	q := *p
	q.Item = append(json.RawMessage(nil), p.Item...)
	q.AuditPath = append([]string{}, p.AuditPath...)
	q.Files = map[string]string{}
	for k, v := range p.Files {
		q.Files[k] = v
	}
	return &q
}

// Every item of both trees of a real pack gets a proof that verifies with independent trust, and
// the proof carries only the signed plan and manifest, their time-stamps and the public keys.
func TestItemProofVerifiesForEveryLeaf(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	if rep := evidence.Verify(b.dir, b.strict()); !rep.OK {
		t.Fatalf("pack does not verify: %v", failed(rep))
	}
	for _, tree := range []string{evidence.TreeCollection, evidence.TreeGroundTruth} {
		var n int
		for i := 0; ; i++ {
			p, err := evidence.BuildItemProofFS(os.DirFS(b.dir), evidence.ItemSelector{Tree: tree, Index: i})
			if err != nil {
				if i == 0 || !strings.Contains(err.Error(), "out of range") {
					t.Fatalf("%s leaf %d: %v", tree, i, err)
				}
				break
			}
			n = p.TreeSize
			for name := range p.Files {
				if strings.HasPrefix(name, "captures/") || name == evidence.FileCollection || name == evidence.FileGroundTruth {
					t.Fatalf("proof carries %s", name)
				}
			}
			var it model.Item
			if err := json.Unmarshal(p.Item, &it); err != nil {
				t.Fatal(err)
			}
			key := evidence.ItemKey(it, b.out.Manifest.Fixture.SourceHash)
			if key == "" {
				t.Fatalf("%s leaf %d has no fixture key (key or marker)", tree, i)
			}
			rep := evidence.VerifyItemProof(marshalProof(t, p), b.strict(), evidence.ProofExpect{Key: key, RunID: b.out.Manifest.RunID})
			if !rep.OK {
				t.Fatalf("%s leaf %d: %v", tree, i, proofFailed(rep))
			}
			for _, c := range rep.Checks {
				if c.Warning {
					t.Errorf("%s leaf %d: unexpected warning with independent trust: %s %s", tree, i, c.ID, c.Detail)
				}
			}
			for k := 1; k <= 12; k++ {
				if _, ok := proofCheck(rep, fmt.Sprintf("I%02d", k)); !ok {
					t.Errorf("%s leaf %d: check I%02d not run", tree, i, k)
				}
			}
			if rep.Item == nil || rep.ItemKey != key || rep.LeafIndex != i || rep.Verdict != "PASS" {
				t.Errorf("%s leaf %d: report %+v", tree, i, rep)
			}
			if !strings.Contains(rep.Text(), "RESULT: item inclusion proven") {
				t.Errorf("text: %s", rep.Text())
			}
		}
		if n < 3 {
			t.Fatalf("%s tree too small for the test: %d", tree, n)
		}
	}
}

// Selecting by key gives the same proof as selecting by the leaf index; export is deterministic.
func TestItemProofDeterministicAndSelectedByKey(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	byIndex := proofFromDir(t, b.dir, evidence.ItemSelector{Index: 2})
	var it model.Item
	if err := json.Unmarshal(byIndex.Item, &it); err != nil {
		t.Fatal(err)
	}
	key := evidence.ItemKey(it, b.out.Manifest.Fixture.SourceHash)
	if it.Key != "" || key == "" || it.ProviderID == "" {
		t.Fatalf("a collected item carries a marker and a provider ID, not a key: %+v", it)
	}
	byKey := proofFromDir(t, b.dir, evidence.ItemSelector{Tree: evidence.TreeCollection, Key: key, Index: -1})
	byPID := proofFromDir(t, b.dir, evidence.ItemSelector{ProviderID: it.ProviderID, Index: -1})
	a, c := marshalProof(t, byIndex), marshalProof(t, byKey)
	if !bytes.Equal(a, c) || !bytes.Equal(a, marshalProof(t, byPID)) {
		t.Fatal("proofs by key, provider ID and index differ")
	}
	if again := marshalProof(t, proofFromDir(t, b.dir, evidence.ItemSelector{Index: 2})); !bytes.Equal(a, again) {
		t.Fatal("two exports of the same proof differ")
	}
	// Round trip: parse and re-render gives the same bytes.
	var back evidence.ItemProof
	if err := json.Unmarshal(a, &back); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(marshalProof(t, &back), a) {
		t.Fatal("proof does not round-trip")
	}
	if !bytes.HasSuffix(a, []byte("}\n")) || !strings.Contains(string(a), `"schema": "`+evidence.ItemProofSchema+`"`) {
		t.Fatalf("unexpected rendering:\n%s", a)
	}
	for _, sel := range []evidence.ItemSelector{
		{Key: "no-such-key", Index: -1},
		{Index: 10_000},
		{Key: "no-such-key", Index: 2},
		{Index: -1},
		{Tree: "captures", Index: 0},
	} {
		if _, err := evidence.BuildItemProofFS(os.DirFS(b.dir), sel); err == nil {
			t.Errorf("selector %+v accepted", sel)
		}
	}
}

func TestItemProofShippedTrustWarns(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	rep := evidence.VerifyItemProof(marshalProof(t, proofFromDir(t, b.dir, evidence.ItemSelector{Index: 0})), evidence.VerifyOptions{}, evidence.ProofExpect{})
	if !rep.OK {
		t.Fatalf("shipped trust: %v", proofFailed(rep))
	}
	for _, id := range []string{"I02", "I05"} {
		if c, _ := proofCheck(rep, id); !c.Warning || !strings.Contains(c.Detail, "proof") {
			t.Errorf("%s should warn about trust shipped in the proof: %+v", id, c)
		}
	}
	if _, ok := proofCheck(rep, "I12"); ok {
		t.Error("I12 run without expectations")
	}
}

// The negative cases the format must catch.
func TestItemProofTamperingIsCaught(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	other := buildPack(t, sim.DefaultProfile(), nil) // same fixture, same key: a different run
	good := proofFromDir(t, b.dir, evidence.ItemSelector{Index: 1})
	strict := b.strict()
	verify := func(p *evidence.ItemProof, want evidence.ProofExpect) *evidence.ProofReport {
		return evidence.VerifyItemProof(marshalProof(t, p), strict, want)
	}
	if r := verify(good, evidence.ProofExpect{}); !r.OK {
		t.Fatalf("baseline: %v", proofFailed(r))
	}

	// Wrong item: one field of the item changed.
	p := clone(good)
	p.Item = bytes.Replace(p.Item, []byte(`"kind":"`), []byte(`"kind":"x`), 1)
	mustFail(t, "changed item", verify(p, evidence.ProofExpect{}), "I11")

	// Wrong item: a genuine item of the same pack presented at another leaf's index.
	p = clone(good)
	p.Item = proofFromDir(t, b.dir, evidence.ItemSelector{Index: 0}).Item
	mustFail(t, "item of another leaf", verify(p, evidence.ProofExpect{}), "I11")

	// Tampered sibling hash, removed and added audit path components.
	for i := range good.AuditPath {
		p = clone(good)
		h, _ := hex.DecodeString(p.AuditPath[i])
		h[31] ^= 0x01
		p.AuditPath[i] = hex.EncodeToString(h)
		mustFail(t, fmt.Sprintf("sibling %d flipped", i), verify(p, evidence.ProofExpect{}), "I11")
	}
	p = clone(good)
	p.AuditPath = p.AuditPath[:len(p.AuditPath)-1]
	mustFail(t, "path truncated", verify(p, evidence.ProofExpect{}), "I11")
	p = clone(good)
	p.AuditPath = append(p.AuditPath, p.AuditPath[0])
	mustFail(t, "path extended", verify(p, evidence.ProofExpect{}), "I11")

	// Wrong position or size.
	p = clone(good)
	p.LeafIndex = 0
	mustFail(t, "wrong index", verify(p, evidence.ProofExpect{}), "I11")
	p = clone(good)
	p.TreeSize++
	mustFail(t, "wrong tree size", verify(p, evidence.ProofExpect{}), "I11")

	// Wrong tree: a collection proof relabelled as a ground-truth proof.
	p = clone(good)
	p.Tree = evidence.TreeGroundTruth
	mustFail(t, "wrong tree", verify(p, evidence.ProofExpect{}), "I11")

	// Wrong root: the key holder re-signs and re-stamps a manifest with another collection root.
	p = clone(good)
	manEnv, err := evidence.UnmarshalEnvelope(mustB64(t, p.Files[evidence.FileManifestEnvelope]))
	if err != nil {
		t.Fatal(err)
	}
	var man evidence.Manifest
	if err := json.Unmarshal(mustB64(t, manEnv.Payload), &man); err != nil {
		t.Fatal(err)
	}
	man.Evidence.CollectionRoot = strings.Repeat("ab", 32)
	payload, _, err := evidence.CanonicalSHA256(&man)
	if err != nil {
		t.Fatal(err)
	}
	envJSON, tok, err := evidence.SignAndStamp(context.Background(), b.signer, b.tsa, evidence.PayloadTypeManifest, payload)
	if err != nil {
		t.Fatal(err)
	}
	p.Files[evidence.FileManifestEnvelope] = base64.StdEncoding.EncodeToString(envJSON)
	p.Files[evidence.FileManifestTS] = base64.StdEncoding.EncodeToString(tok)
	r := verify(p, evidence.ProofExpect{})
	mustFail(t, "re-signed manifest with another root", r, "I11")
	if c, _ := proofCheck(r, "I04"); !c.OK {
		t.Errorf("the re-signed manifest's signature itself is valid: %+v", c)
	}

	// Manifest payload changed without re-signing.
	p = clone(good)
	env, _ := evidence.UnmarshalEnvelope(mustB64(t, p.Files[evidence.FileManifestEnvelope]))
	env.Payload = base64.StdEncoding.EncodeToString(payload)
	ej, _ := evidence.MarshalEnvelope(env)
	p.Files[evidence.FileManifestEnvelope] = base64.StdEncoding.EncodeToString(ej)
	mustFail(t, "manifest edited", verify(p, evidence.ProofExpect{}), "I04")

	// Time-stamp of another envelope.
	p = clone(good)
	p.Files[evidence.FileManifestTS] = p.Files[evidence.FilePlanTimestamp]
	mustFail(t, "time-stamp swapped", verify(p, evidence.ProofExpect{}), "I07")

	// Wrong key: verified against a key that did not sign.
	wrong := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32)).Public().(ed25519.PublicKey)
	r = evidence.VerifyItemProof(marshalProof(t, good), evidence.VerifyOptions{TrustedKeys: []ed25519.PublicKey{wrong}, TSARoots: strict.TSARoots}, evidence.ProofExpect{})
	mustFail(t, "wrong key (manifest)", r, "I04")
	mustFail(t, "wrong key (plan)", r, "I03")

	// Pack from another run: the other run's signed plan and manifest put under this item.
	otherProof := proofFromDir(t, other.dir, evidence.ItemSelector{Index: 1})
	p = clone(good)
	for _, f := range []string{evidence.FilePlanEnvelope, evidence.FilePlanTimestamp, evidence.FileManifestEnvelope, evidence.FileManifestTS} {
		p.Files[f] = otherProof.Files[f]
	}
	r = verify(p, evidence.ProofExpect{})
	mustFail(t, "other run's manifest", r, "I10")
	// Same fixture, so the item itself may be identical; the collection root still differs
	// (raw references and times differ between runs) unless the two collections are equal.
	if otherProof.Files[evidence.FileManifestEnvelope] == good.Files[evidence.FileManifestEnvelope] {
		t.Fatal("two runs produced the same manifest")
	}
	// The other run's own proof is valid, but not for the run the recipient expects.
	mustFail(t, "proof for another run", evidence.VerifyItemProof(marshalProof(t, otherProof), strict,
		evidence.ProofExpect{RunID: b.out.Manifest.RunID}), "I12")

	// Wrong item key expected by the recipient.
	mustFail(t, "another item expected", verify(good, evidence.ProofExpect{Key: "not-this-item"}), "I12")

	// Malformed proofs fail I01 and nothing else runs.
	raw := marshalProof(t, good)
	for name, data := range map[string][]byte{
		"not JSON":      []byte("{"),
		"unknown field": bytes.Replace(raw, []byte(`"schema"`), []byte(`"extra": 1, "schema"`), 1),
		"wrong schema":  bytes.Replace(raw, []byte(evidence.ItemProofSchema), []byte("https://evidencemesh.io/schemas/item-proof/v2"), 1),
		"trailing data": append(append([]byte(nil), raw...), []byte("{}")...),
	} {
		r := evidence.VerifyItemProof(data, strict, evidence.ProofExpect{})
		mustFail(t, name, r, "I01")
		if len(r.Checks) != 1 {
			t.Errorf("%s: %d checks run after I01 failed", name, len(r.Checks))
		}
	}
	for name, mutate := range map[string]func(p *evidence.ItemProof){
		"extra file":        func(p *evidence.ItemProof) { p.Files["captures/ab/x"] = "" },
		"collection inside": func(p *evidence.ItemProof) { p.Files[evidence.FileCollection] = "" },
		"missing tsr":       func(p *evidence.ItemProof) { delete(p.Files, evidence.FileManifestTS) },
		"bad base64":        func(p *evidence.ItemProof) { p.Files[evidence.FilePlanTimestamp] = "%%%" },
		"bad hex":           func(p *evidence.ItemProof) { p.AuditPath[0] = strings.ToUpper(p.AuditPath[0]) },
		"index past size":   func(p *evidence.ItemProof) { p.LeafIndex = p.TreeSize },
		"item not object":   func(p *evidence.ItemProof) { p.Item = json.RawMessage(`[1]`) },
		"item fraction":     func(p *evidence.ItemProof) { p.Item = json.RawMessage(`{"position":1.5}`) },
		"no path":           func(p *evidence.ItemProof) { p.AuditPath = nil },
		"unknown tree":      func(p *evidence.ItemProof) { p.Tree = "captures" },
	} {
		p := clone(good)
		mutate(p)
		r := evidence.VerifyItemProof(marshalProof(t, p), strict, evidence.ProofExpect{})
		mustFail(t, name, r, "I01")
	}
}

func mustB64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A pack signed by a signer with a message limit (ADR-0008) signs digest statements: the proof
// then carries plan.json / manifest.json, and a changed copy fails.
func TestItemProofWithDigestStatements(t *testing.T) {
	// A drift run: its manifest (with findings) is over the 4096-byte limit.
	b := buildPackSigned(t, sim.NamedProfiles()["edit-flag-removed"], nil, &kmsLikeSigner{FileSigner: fixedSigner(t)})
	p := proofFromDir(t, b.dir, evidence.ItemSelector{Index: 0})
	if _, ok := p.Files[evidence.FileManifest]; !ok {
		t.Fatal("digest-statement pack: manifest.json not in the proof")
	}
	if r := evidence.VerifyItemProof(marshalProof(t, p), b.strict(), evidence.ProofExpect{}); !r.OK {
		t.Fatalf("digest-statement proof: %v", proofFailed(r))
	}
	q := clone(p)
	m := mustB64(t, q.Files[evidence.FileManifest])
	m = bytes.Replace(m, []byte(`"verdict":"FAIL"`), []byte(`"verdict":"PASS"`), 1)
	q.Files[evidence.FileManifest] = base64.StdEncoding.EncodeToString(m)
	mustFail(t, "manifest.json changed", evidence.VerifyItemProof(marshalProof(t, q), b.strict(), evidence.ProofExpect{}), "I04")

	// An inline-signed pack's proof carries no readable copies.
	inline := proofFromDir(t, buildPack(t, sim.DefaultProfile(), nil).dir, evidence.ItemSelector{Index: 0})
	if _, ok := inline.Files[evidence.FileManifest]; ok {
		t.Error("inline pack: manifest.json shipped needlessly")
	}
}

// V11/V12 now also require the item counts the proofs use as tree sizes to be the real ones.
func TestSignedItemCountsAreChecked(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	dir := copyDir(t, b.dir)
	m := *b.out.Manifest
	m.Evidence.CollectionItems++
	resign(t, dir, b, &m)
	rep := evidence.Verify(dir, b.strict())
	if c := checkOf(rep, "V12"); c.OK {
		t.Errorf("V12 accepted a wrong collectionItems: %+v", c)
	}
}

// synthPack builds the parts of a pack an item proof is made from, with the given collection and
// ground-truth items, signed and time-stamped.
func synthPack(t *testing.T, b built, col, gt []model.Item) fstest.MapFS {
	t.Helper()
	gtRoot, err := evidence.ItemsRoot(gt)
	if err != nil {
		t.Fatal(err)
	}
	colRoot, err := evidence.ItemsRoot(col)
	if err != nil {
		t.Fatal(err)
	}
	plan := evidence.Plan{Schema: evidence.PlanSchema, PlanID: "plan_synthetic", GroundTruthRoot: gtRoot, GroundTruthItems: len(gt)}
	planPayload, planHash, err := evidence.CanonicalSHA256(&plan)
	if err != nil {
		t.Fatal(err)
	}
	man := evidence.Manifest{Schema: evidence.ManifestSchema, RunID: "run_synthetic", PlanPayloadSHA256: planHash,
		GroundTruthRoot: gtRoot, Evidence: evidence.EvidenceRoots{CollectionRoot: colRoot, CollectionItems: len(col)}}
	manPayload, _, err := evidence.CanonicalSHA256(&man)
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{}
	put := func(name string, data []byte) { fsys[name] = &fstest.MapFile{Data: data} }
	for _, d := range []struct {
		typ, payload, env, tsr string
		data                   []byte
	}{
		{evidence.PayloadTypePlan, evidence.FilePlan, evidence.FilePlanEnvelope, evidence.FilePlanTimestamp, planPayload},
		{evidence.PayloadTypeManifest, evidence.FileManifest, evidence.FileManifestEnvelope, evidence.FileManifestTS, manPayload},
	} {
		envJSON, tok, err := evidence.SignAndStamp(context.Background(), b.signer, b.tsa, d.typ, d.data)
		if err != nil {
			t.Fatal(err)
		}
		put(d.payload, d.data)
		put(d.env, envJSON)
		put(d.tsr, tok)
	}
	c, _ := canon.Marshal(provider.Collection{Items: col})
	put(evidence.FileCollection, c)
	g, _ := canon.Marshal(provider.GroundTruth{Items: gt})
	put(evidence.FileGroundTruth, g)
	pem, err := evidence.PublicKeyPEM(b.signer.Public())
	if err != nil {
		t.Fatal(err)
	}
	put("keys/"+b.signer.KeyID()+".pub.pem", pem)
	put(evidence.FileTSARoot, b.tsa.RootPEM)
	return fsys
}

func randomItems(r *rand.Rand, n int) []model.Item {
	items := make([]model.Item, n)
	for i := range items {
		items[i] = model.Item{
			Key: fmt.Sprintf("k%03d", r.Intn(1000)), Kind: []string{"message", "file", "reply"}[r.Intn(3)],
			Fields:  map[string]string{"subject": fmt.Sprintf("s-%x-ü<&>", r.Int63()), "body": strings.Repeat("x", r.Intn(40))},
			Deleted: r.Intn(5) == 0, Position: r.Intn(100) - 1,
			Children: nil,
		}
		if r.Intn(4) == 0 {
			items[i].Children = []model.Item{{Key: "child", Kind: "attachment", Fields: map[string]string{"sha256": fmt.Sprint(r.Int())}, Position: -1}}
		}
	}
	return items
}

// Property: for random trees of every size 1..N (odd and even, including powers of two and their
// neighbours) and every leaf, the exported proof verifies against the signed manifest; changing
// the leaf, its index, the tree size or one sibling hash makes it fail.
func TestItemProofProperty(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil) // for its signer and TSA
	r := rand.New(rand.NewSource(20261216))      // fixed seed: the test is reproducible
	strict := b.strict()
	sizes := []int{}
	for n := 1; n <= 33; n++ {
		sizes = append(sizes, n)
	}
	sizes = append(sizes, 63, 64, 65, 127, 129)
	for _, n := range sizes {
		col := randomItems(r, n)
		gt := randomItems(r, 1+r.Intn(9))
		fsys := synthPack(t, b, col, gt)
		for i := 0; i < n; i++ {
			if n > 33 && i%7 != 0 && i != n-1 {
				continue // large trees: a sample of leaves, always including the last
			}
			p, err := evidence.BuildItemProofFS(fsys, evidence.ItemSelector{Index: i})
			if err != nil {
				t.Fatalf("size %d leaf %d: %v", n, i, err)
			}
			if rep := evidence.VerifyItemProof(marshalProof(t, p), strict, evidence.ProofExpect{}); !rep.OK {
				t.Fatalf("size %d leaf %d: %v", n, i, proofFailed(rep))
			}
			q := clone(p)
			q.Item = bytes.Replace(q.Item, []byte(`"kind":"`), []byte(`"kind":"x`), 1)
			mustFail(t, fmt.Sprintf("size %d leaf %d changed item", n, i), evidence.VerifyItemProof(marshalProof(t, q), strict, evidence.ProofExpect{}), "I11")
			if n > 1 {
				q = clone(p)
				q.LeafIndex = (i + 1) % n
				mustFail(t, fmt.Sprintf("size %d leaf %d moved", n, i), evidence.VerifyItemProof(marshalProof(t, q), strict, evidence.ProofExpect{}), "I11")
				q = clone(p)
				k := r.Intn(len(q.AuditPath))
				h, _ := hex.DecodeString(q.AuditPath[k])
				h[r.Intn(32)] ^= byte(1 << r.Intn(8))
				q.AuditPath[k] = hex.EncodeToString(h)
				mustFail(t, fmt.Sprintf("size %d leaf %d sibling %d", n, i, k), evidence.VerifyItemProof(marshalProof(t, q), strict, evidence.ProofExpect{}), "I11")
			}
			q = clone(p)
			q.TreeSize = n + 1
			mustFail(t, fmt.Sprintf("size %d leaf %d size+1", n, i), evidence.VerifyItemProof(marshalProof(t, q), strict, evidence.ProofExpect{}), "I11")
		}
		// Ground-truth tree of the same synthetic pack: every leaf.
		for i := range gt {
			p, err := evidence.BuildItemProofFS(fsys, evidence.ItemSelector{Tree: evidence.TreeGroundTruth, Index: i})
			if err != nil {
				t.Fatal(err)
			}
			if rep := evidence.VerifyItemProof(marshalProof(t, p), strict, evidence.ProofExpect{}); !rep.OK {
				t.Fatalf("ground truth size %d leaf %d: %v", len(gt), i, proofFailed(rep))
			}
		}
	}
}

// A key that names several leaves (a duplicated item) must be narrowed by leaf index.
func TestItemProofDuplicateKey(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	items := randomItems(rand.New(rand.NewSource(1)), 5)
	items[1].Key, items[3].Key = "dup", "dup"
	fsys := synthPack(t, b, items, items[:1])
	_, err := evidence.BuildItemProofFS(fsys, evidence.ItemSelector{Key: "dup", Index: -1})
	if err == nil || !strings.Contains(err.Error(), "indices 1, 3") {
		t.Fatalf("duplicate key: %v", err)
	}
	p, err := evidence.BuildItemProofFS(fsys, evidence.ItemSelector{Key: "dup", Index: 3})
	if err != nil {
		t.Fatal(err)
	}
	if rep := evidence.VerifyItemProof(marshalProof(t, p), b.strict(), evidence.ProofExpect{Key: "dup"}); !rep.OK || rep.LeafIndex != 3 {
		t.Fatalf("duplicate by index: %v", proofFailed(rep))
	}
}

// A pack whose files disagree with its signed roots yields no proof.
func TestItemProofRefusesInconsistentPack(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	dir := copyDir(t, b.dir)
	path := filepath.Join(dir, evidence.FileCollection)
	data, err := os.ReadFile(path) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte(`"kind":"`), []byte(`"kind":"x`), 1)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := evidence.BuildItemProofFS(os.DirFS(dir), evidence.ItemSelector{Index: 0}); err == nil || !strings.Contains(err.Error(), "signed root") {
		t.Fatalf("inconsistent pack: %v", err)
	}
}
