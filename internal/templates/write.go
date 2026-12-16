package templates

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// Check runs Validate and Lint. Renderers refuse a template that fails either.
func Check(d *Document) error {
	if err := Validate(d); err != nil {
		return err
	}
	if ps := Lint(d); len(ps) > 0 {
		return fmt.Errorf("templates: %s: EvidenceMesh-authored wording breaks the wording rules (FR-EVD-10, FR-EVD-12): %q in %q (%s)",
			d.ID, ps[0].Term, ps[0].Sentence, ps[0].Where)
	}
	return nil
}

// IndexFileName is the index written next to the templates.
const IndexFileName = "templates.json"

// IndexSchema identifies the index format.
const IndexSchema = "https://evidencemesh.io/schemas/customer-templates/v1"

// Index lists the written files with their SHA-256 and the facts' sources.
type Index struct {
	Schema      string      `json:"schema"`
	TemplateSet string      `json:"templateSet"`
	Notice      string      `json:"notice"`
	Inputs      IndexInputs `json:"inputs"`
	Files       []IndexFile `json:"files"`
}

// IndexInputs identifies the verified records the facts were copied from.
type IndexInputs struct {
	RunPacks []IndexRun   `json:"runPacks"`
	Period   *IndexPeriod `json:"periodPack,omitempty"`
	Issue    *IndexIssue  `json:"driftIssue,omitempty"`
	Changes  []string     `json:"changeEntries"`
}

// IndexRun identifies one run pack.
type IndexRun struct {
	RunID          string `json:"runId"`
	ManifestSHA256 string `json:"manifestSha256"`
}

// IndexPeriod identifies the period pack.
type IndexPeriod struct {
	BundleID    string `json:"bundleId"`
	IndexSHA256 string `json:"indexSha256"`
}

// IndexIssue identifies the drift issue.
type IndexIssue struct {
	Stream    string `json:"stream"`
	Signature string `json:"signature"`
	Source    string `json:"source"`
}

// IndexFile is one written file.
type IndexFile struct {
	Name     string `json:"name"`
	Template string `json:"template"`
	Format   string `json:"format"`
	Bytes    int    `json:"bytes"`
	SHA256   string `json:"sha256"`
}

// File is one rendered output file.
type File struct {
	Name     string
	Template string
	Format   string
	Data     []byte
}

// Render builds, checks and renders the four templates (DOCX and Markdown each) and the index.
// The result depends only on in.
func Render(in Inputs) ([]File, *Index, error) {
	var files []File
	for _, d := range Build(in) {
		x, err := RenderDOCX(d)
		if err != nil {
			return nil, nil, err
		}
		m, err := RenderMarkdown(d)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, File{d.ID + ".docx", d.ID, "docx", x}, File{d.ID + ".md", d.ID, "md", m})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	idx := &Index{Schema: IndexSchema, TemplateSet: SetVersion, Notice: Notice, Inputs: IndexInputs{RunPacks: []IndexRun{}, Changes: []string{}}}
	for _, r := range sortedRuns(in.Runs) {
		idx.Inputs.RunPacks = append(idx.Inputs.RunPacks, IndexRun{r.RunID, r.ManifestSHA256})
	}
	if p := in.Period; p != nil {
		idx.Inputs.Period = &IndexPeriod{p.BundleID, p.IndexSHA256}
	}
	if is := in.Issue; is != nil {
		idx.Inputs.Issue = &IndexIssue{is.Stream, is.Signature, is.Source}
	}
	for _, c := range in.Changes {
		idx.Inputs.Changes = append(idx.Inputs.Changes, c.ID)
	}
	for _, f := range files {
		s := sha256.Sum256(f.Data)
		idx.Files = append(idx.Files, IndexFile{f.Name, f.Template, f.Format, len(f.Data), hex.EncodeToString(s[:])})
	}
	b, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	files = append(files, File{IndexFileName, "", "json", append(b, '\n')})
	return files, idx, nil
}

// ErrExists is returned when an output file already exists: a completed template is never
// overwritten.
var ErrExists = errors.New("templates: output file already exists (completed templates are never overwritten)")

// Write renders the templates into dir (created if needed). It refuses to overwrite any existing
// file and writes nothing in that case.
func Write(dir string, in Inputs) (*Index, error) {
	files, idx, err := Render(in)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if _, err := os.Lstat(filepath.Join(dir, f.Name)); err == nil {
			return nil, fmt.Errorf("%w: %s", ErrExists, filepath.Join(dir, f.Name))
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	for _, f := range files {
		h, err := os.OpenFile(filepath.Join(dir, f.Name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, err
		}
		_, werr := h.Write(f.Data)
		if cerr := h.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return nil, werr
		}
	}
	return idx, nil
}
