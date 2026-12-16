// Package fixture implements the EvidenceMesh Fixture Definition Language (FDL) v1:
// parsing and validating fixture sets, and expanding them deterministically into the expected
// final state of every evidence item plus an ordered seeding plan.
//
// Specification: docs/architecture/FIXTURE_LANGUAGE.md.
package fixture

// APIVersion is the only FDL version this package accepts.
const APIVersion = "evidencemesh.io/v1"

// Set is a fixture set as written in YAML.
type Set struct {
	APIVersion string   `yaml:"apiVersion" json:"apiVersion"`
	Kind       string   `yaml:"kind" json:"kind"`
	Metadata   Metadata `yaml:"metadata" json:"metadata"`
	Spec       Spec     `yaml:"spec" json:"spec"`
}

// Metadata identifies a fixture set.
type Metadata struct {
	Name         string `yaml:"name" json:"name"`
	Version      string `yaml:"version" json:"version"`
	Provider     string `yaml:"provider" json:"provider"`
	EvidenceType string `yaml:"evidenceType" json:"evidenceType"`
	Description  string `yaml:"description,omitempty" json:"description,omitempty"`
}

// Spec holds the fixture content.
type Spec struct {
	Seed       int64       `yaml:"seed" json:"seed"`
	Containers []Container `yaml:"containers,omitempty" json:"containers,omitempty"`
	Items      []ItemDef   `yaml:"items,omitempty" json:"items,omitempty"`
	Generators []Generator `yaml:"generators,omitempty" json:"generators,omitempty"`
}

// Container is a mailbox folder, channel, drive folder, etc.
type Container struct {
	Key  string `yaml:"key" json:"key"`
	Kind string `yaml:"kind" json:"kind"`
	Name string `yaml:"name" json:"name"`
}

// ItemDef defines one item, its children and its lifecycle.
type ItemDef struct {
	Key       string            `yaml:"key" json:"key"`
	Kind      string            `yaml:"kind" json:"kind"`
	Container string            `yaml:"container,omitempty" json:"container,omitempty"`
	Parent    string            `yaml:"parent,omitempty" json:"parent,omitempty"`
	Fields    map[string]any    `yaml:"fields,omitempty" json:"fields,omitempty"`
	Expect    map[string]string `yaml:"expect,omitempty" json:"expect,omitempty"` // field → ExpectMode override
	Children  []ItemDef         `yaml:"children,omitempty" json:"children,omitempty"`
	Lifecycle []Op              `yaml:"lifecycle,omitempty" json:"lifecycle,omitempty"`
}

// Op is one lifecycle operation applied after creation.
//
//	edit        fields: new values (marker is re-applied automatically)
//	delete      (no args)
//	restore     (no args)
//	move        to: target container key
//	react       child: a reaction ItemDef (added as a child)
//	unreact     childKey: key of a reaction to remove
//	addVersion  child: a version ItemDef; fields: the item's new current fields
type Op struct {
	Op       string         `yaml:"op" json:"op"`
	Fields   map[string]any `yaml:"fields,omitempty" json:"fields,omitempty"`
	To       string         `yaml:"to,omitempty" json:"to,omitempty"`
	Child    *ItemDef       `yaml:"child,omitempty" json:"child,omitempty"`
	ChildKey string         `yaml:"childKey,omitempty" json:"childKey,omitempty"`
}

// Generator produces many items deterministically.
type Generator struct {
	Key  string `yaml:"key" json:"key"`
	Kind string `yaml:"kind" json:"kind"`
	// Container receives generated items (unless PageEdges creates its own containers).
	Container string `yaml:"container,omitempty" json:"container,omitempty"`
	// ContainerKind is required with PageEdges: the kind of the containers it creates.
	ContainerKind string     `yaml:"containerKind,omitempty" json:"containerKind,omitempty"`
	Count         int        `yaml:"count,omitempty" json:"count,omitempty"`
	PageEdges     *PageEdges `yaml:"pageEdges,omitempty" json:"pageEdges,omitempty"`
	// Corpus selects a built-in corpus: "unicode" or "dst". One item per corpus entry.
	Corpus string `yaml:"corpus,omitempty" json:"corpus,omitempty"`
	// Sizes creates one item per offset around a size threshold the kind catalogue declares.
	Sizes *Sizes `yaml:"sizes,omitempty" json:"sizes,omitempty"`
	// Caps creates one container per offset holding a documented count cap + offset items: a
	// silent-cap probe (FIXTURE_LANGUAGE.md §5.1). Needs ContainerKind.
	Caps *CapEdges `yaml:"caps,omitempty" json:"caps,omitempty"`
	// Template maps field → template; placeholders: {{index}} {{word}} {{sentence}} {{unicode}}
	// {{time}}, and {{size}} (content bytes) for the sizes generator.
	Template map[string]string `yaml:"template,omitempty" json:"template,omitempty"`
	// BaseTime is the RFC 3339 start for {{time}}; each item adds StepSeconds.
	BaseTime    string `yaml:"baseTime,omitempty" json:"baseTime,omitempty"`
	StepSeconds int64  `yaml:"stepSeconds,omitempty" json:"stepSeconds,omitempty"`
}

// PageEdges creates one container per offset holding PageSize+offset items, plus an optional
// container with ManyPages*PageSize+1 items.
type PageEdges struct {
	PageSize  int   `yaml:"pageSize" json:"pageSize"`
	Offsets   []int `yaml:"offsets" json:"offsets"`
	ManyPages int   `yaml:"manyPages,omitempty" json:"manyPages,omitempty"`
}

// CapEdges creates one container per offset holding Items+offset items, where Items is the
// documented count cap called Cap in the known-limitations registry (a model.CountCap). The
// loader checks the shape; `emctl fixtures validate` and the registry's coverage check
// (internal/limits) check that Cap names a registered cap of this provider, kind and container
// kind with exactly this number of items.
type CapEdges struct {
	Cap     string `yaml:"cap" json:"cap"`
	Items   int    `yaml:"items" json:"items"`
	Offsets []int  `yaml:"offsets" json:"offsets"`
}

// Sizes creates one item per offset whose content is exactly Threshold+offset bytes, where
// Threshold names a model.SizeThreshold declared by the sized kind in the provider's catalogue
// (FIXTURE_LANGUAGE.md §6.1). The sized kind is Child.Kind when Child is set (the content goes in
// one child, e.g. an attachment), otherwise the generator's own kind.
type Sizes struct {
	Threshold string      `yaml:"threshold" json:"threshold"`
	Offsets   []int       `yaml:"offsets" json:"offsets"`
	Child     *SizedChild `yaml:"child,omitempty" json:"child,omitempty"`
}

// SizedChild is the child that carries the sized content. Template placeholders are those of
// Generator.Template; the child's key is "content".
type SizedChild struct {
	Kind     string            `yaml:"kind" json:"kind"`
	Template map[string]string `yaml:"template,omitempty" json:"template,omitempty"`
}
