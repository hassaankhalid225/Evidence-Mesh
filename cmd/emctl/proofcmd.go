package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/packzip"
)

// cmdProof exports the inclusion proof of one item of a run pack (FR-EVD-13): a small JSON file
// that lets a recipient check, with `emverify --proof`, that this one item record was part of the
// sealed run, without receiving the other items. The pack (a directory or a ZIP archive of one)
// is verified first; no proof is exported from a pack that does not verify.
func cmdProof(_ context.Context, args []string, stdout, stderr io.Writer) error {
	fl := flag.NewFlagSet("proof", flag.ContinueOnError)
	fl.SetOutput(stderr)
	pack := fl.String("pack", "", "run evidence pack: directory or ZIP archive")
	item := fl.String("item", "", "fixture key of the item (a collected item is found by the key in its marker)")
	providerID := fl.String("provider-id", "", "provider ID of the item (also reaches collected items that match no fixture item)")
	index := fl.Int("index", -1, "leaf index in the tree (to choose between items that share a key)")
	tree := fl.String("tree", evidence.TreeCollection, "tree to prove against: collection (what was collected) or ground-truth (what was expected)")
	out := fl.String("out", "", "output file (default: <pack>.<tree>-<leaf index>.proof.json next to the pack)")
	key := fl.String("key", "", "independently obtained publisher (root) public key (PEM), to verify the pack first")
	root := fl.String("tsa-root", "", "trusted TSA root certificate (PEM), to verify the pack first")
	history := fl.String("key-history", "", "independently obtained publisher key history (history.jsonl)")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if *pack == "" || fl.NArg() != 0 || (*item == "" && *providerID == "" && *index < 0) {
		fmt.Fprintln(stderr, "usage: emctl proof --pack DIR|ZIP (--item KEY | --provider-id ID | --index N)... [--tree collection|ground-truth] [--out FILE] [--key PUB.pem] [--tsa-root ROOT.pem] [--key-history FILE]")
		fl.PrintDefaults()
		return errUsage
	}
	if *tree != evidence.TreeCollection && *tree != evidence.TreeGroundTruth {
		fmt.Fprintf(stderr, "--tree %q: use %s or %s\n", *tree, evidence.TreeCollection, evidence.TreeGroundTruth)
		return errUsage
	}
	opts, err := verifyOptions(*key, *root, *history)
	if err != nil {
		return err
	}
	fsys, err := openRunPack(*pack)
	if err != nil {
		return err
	}
	if rep := evidence.VerifyFS(fsys, opts); !rep.OK {
		var bad []string
		for _, c := range rep.Checks {
			if !c.OK {
				bad = append(bad, c.ID+" "+c.Title)
			}
		}
		return fmt.Errorf("%s does not verify (%s); no proof exported", *pack, strings.Join(bad, ", "))
	}
	p, err := evidence.BuildItemProofFS(fsys, evidence.ItemSelector{Tree: *tree, Key: *item, ProviderID: *providerID, Index: *index})
	if err != nil {
		return err
	}
	data, err := p.Marshal()
	if err != nil {
		return err
	}
	// The exported proof must verify with the same trust inputs the pack verified with.
	check := evidence.VerifyItemProof(data, opts, evidence.ProofExpect{Key: *item, RunID: p.RunID})
	if !check.OK {
		return fmt.Errorf("internal error: the exported proof does not verify:\n%s", check.Text())
	}
	dst := *out
	if dst == "" {
		dst = fmt.Sprintf("%s.%s-%d.proof.json", strings.TrimSuffix(filepath.Clean(*pack), ".zip"), p.Tree, p.LeafIndex)
	}
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wrote %s (item %q, leaf %d of %d of the %s tree of run %s, %d bytes)\n",
		dst, check.ItemKey, p.LeafIndex, p.TreeSize, p.Tree, p.RunID, len(data))
	fmt.Fprintf(stdout, "verify with: emverify --proof %s --item %q --key <publisher root key> --tsa-root <TSA root>\n", dst, check.ItemKey)
	return nil
}

// openRunPack opens a run pack directory, or reads a ZIP archive of one under packzip's rules and
// limits (the same reader emverify uses).
func openRunPack(target string) (fs.FS, error) {
	st, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return os.DirFS(target), nil
	}
	zp, err := packzip.Open(target, packzip.Limits{})
	if errors.Is(err, packzip.ErrNotZip) {
		return nil, fmt.Errorf("%s: neither a pack directory nor a ZIP archive", target)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", target, err)
	}
	if zp.Kind != packzip.KindRun {
		return nil, fmt.Errorf("%s: a %s, not a run pack", target, zp.Kind)
	}
	if len(zp.ChecksumMismatch) > 0 {
		return nil, fmt.Errorf("%s: CRC-32 mismatch in %s", target, strings.Join(zp.ChecksumMismatch, ", "))
	}
	return zp.FS, nil
}
