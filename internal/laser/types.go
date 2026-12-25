package laser

import "time"

type Direction string

const (
	DirectionNone       Direction = "none"
	DirectionBoth       Direction = "both"
	DirectionUpstream   Direction = "upstream"
	DirectionDownstream Direction = "downstream"
)

type Format string

const (
	FormatMarkdown   Format = "markdown"
	FormatJSON       Format = "json"
	FormatCompact    Format = "compact"
	FormatStacktrace Format = "stacktrace"
)

type Verbosity string

const (
	VerbosityBrief  Verbosity = "brief"
	VerbosityNormal Verbosity = "normal"
	VerbosityFull   Verbosity = "full"
)

type SourceMode string

const (
	SourceAuto      SourceMode = "auto"
	SourceNone      SourceMode = "none"
	SourceTarget    SourceMode = "target"
	SourceNeighbors SourceMode = "neighbors"
)

type SectionState string

const (
	SectionOK           SectionState = "ok"
	SectionPartial      SectionState = "partial"
	SectionUnsupported  SectionState = "unsupported"
	SectionFailed       SectionState = "failed"
	SectionNotRequested SectionState = "not_requested"
)

type Config struct {
	Input              string
	Direction          Direction
	Depth              int
	MaxNodes           int
	MaxEdges           int
	MaxBytes           int
	MaxSourceLines     int
	Format             Format
	Verbosity          Verbosity
	Source             SourceMode
	OutFile            string
	Root               string
	IncludeExternal    bool
	IncludeReads       bool
	IncludeWrites      bool
	IncludeProjectName bool
	NoLimitations      bool
	ShowAbsPath        bool
	NoFallback         bool
	Debug              bool
	InitTimeout        time.Duration
	IndexTimeout       time.Duration
	RequestTimeout     time.Duration
	TraversalTimeout   time.Duration
	Timeout            time.Duration
	LockWait           time.Duration
}

type SourceLocation struct {
	AbsFile string
	RelFile string
	Line1   int
	Col1    int
}

type ProjectInfo struct {
	Name           string `json:"name,omitempty"`
	Root           string `json:"root"`
	Language       string `json:"language"`
	Backend        string `json:"backend"`
	BackendVersion string `json:"backend_version,omitempty"`
}

type ReportStatus struct {
	Mode       string `json:"mode"`
	Backend    string `json:"backend"`
	Confidence string `json:"confidence"`
	Complete   bool   `json:"complete"`
	Reason     string `json:"reason,omitempty"`
}

type Symbol struct {
	Name      string       `json:"name"`
	Detail    string       `json:"detail,omitempty"`
	File      string       `json:"file"`
	StartLine int          `json:"start_line"`
	StartCol  int          `json:"start_col,omitempty"`
	EndLine   int          `json:"end_line"`
	EndCol    int          `json:"end_col,omitempty"`
	Selection *SourceRange `json:"selection,omitempty"`
	identity  string
}

// SourceRange uses one-based Unicode scalar positions and an exclusive end.
// A zero column means the source was unavailable for position conversion.
type SourceRange struct {
	StartLine int `json:"start_line"`
	StartCol  int `json:"start_col,omitempty"`
	EndLine   int `json:"end_line"`
	EndCol    int `json:"end_col,omitempty"`
}

type Edge struct {
	From             Symbol           `json:"from"`
	To               Symbol           `json:"to"`
	CallSiteFile     string           `json:"call_site_file,omitempty"`
	CallSiteLine     int              `json:"call_site_line,omitempty"`
	CallSites        []CallSite       `json:"call_sites,omitempty"`
	CallSiteEvidence CallSiteEvidence `json:"call_site_evidence"`
	Confidence       string           `json:"confidence"`
	Cycle            bool             `json:"cycle,omitempty"`
	Truncated        bool             `json:"truncated,omitempty"`
}

type CallSiteEvidence struct {
	State      string `json:"state"`
	Validation string `json:"validation"`
	Reason     string `json:"reason,omitempty"`
	Rejected   int    `json:"rejected,omitempty"`
	Unreadable int    `json:"unreadable,omitempty"`
}

type CallSite struct {
	File      string `json:"file"`
	StartLine int    `json:"start_line"`
	StartCol  int    `json:"start_col,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
	EndCol    int    `json:"end_col,omitempty"`
}

type SectionStatus struct {
	State    SectionState `json:"state"`
	Evidence string       `json:"evidence,omitempty"`
	Reason   string       `json:"reason,omitempty"`
}

type ScopeInfo struct {
	Direction       Direction `json:"direction"`
	Depth           int       `json:"depth"`
	IncludeExternal bool      `json:"include_external"`
	MaxNodes        int       `json:"max_nodes"`
	MaxEdges        int       `json:"max_edges"`
}

type SourceExcerpt struct {
	SymbolID  string   `json:"symbol_id,omitempty"`
	File      string   `json:"file"`
	StartLine int      `json:"start_line"`
	EndLine   int      `json:"end_line"`
	Lines     []string `json:"lines"`
}

type OutputInfo struct {
	Verbosity              Verbosity       `json:"verbosity"`
	Source                 SourceMode      `json:"source"`
	MaxBytes               int             `json:"max_bytes"`
	Truncated              bool            `json:"truncated"`
	TruncationReason       string          `json:"truncation_reason,omitempty"`
	ExcerptsOmitted        int             `json:"excerpts_omitted,omitempty"`
	EdgesOmitted           int             `json:"edges_omitted,omitempty"`
	UpstreamEdgesOmitted   int             `json:"upstream_edges_omitted,omitempty"`
	DownstreamEdgesOmitted int             `json:"downstream_edges_omitted,omitempty"`
	ReadsOmitted           int             `json:"reads_omitted,omitempty"`
	WritesOmitted          int             `json:"writes_omitted,omitempty"`
	TargetSource           *SourceCoverage `json:"target_source,omitempty"`
}

type LineRange struct {
	StartLine int `json:"start_line"`
	EndLine   int `json:"end_line"`
}

type SourceCoverage struct {
	ShownRanges  []LineRange `json:"shown_ranges"`
	LinesShown   int         `json:"lines_shown"`
	LinesOmitted int         `json:"lines_omitted"`
	Reason       string      `json:"reason,omitempty"`
}

type VariableAccess struct {
	Function string `json:"function"`
	Name     string `json:"name"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Kind     string `json:"kind"`
}

type Report struct {
	SchemaVersion int       `json:"schema_version"`
	Tool          string    `json:"tool"`
	Version       string    `json:"version"`
	GeneratedAt   time.Time `json:"generated_at"`
	Input         struct {
		File string `json:"file"`
		Line int    `json:"line"`
	} `json:"input"`
	Project  ProjectInfo  `json:"project"`
	Status   ReportStatus `json:"status"`
	Scope    ScopeInfo    `json:"scope"`
	Sections struct {
		Upstream   SectionStatus `json:"upstream"`
		Downstream SectionStatus `json:"downstream"`
		Reads      SectionStatus `json:"reads"`
		Writes     SectionStatus `json:"writes"`
	} `json:"sections"`
	Target      Symbol           `json:"target"`
	Downstream  []Edge           `json:"downstream,omitempty"`
	Upstream    []Edge           `json:"upstream,omitempty"`
	Reads       []VariableAccess `json:"reads,omitempty"`
	Writes      []VariableAccess `json:"writes,omitempty"`
	Excerpts    []SourceExcerpt  `json:"excerpts,omitempty"`
	Output      OutputInfo       `json:"output"`
	Limitations []string         `json:"limitations,omitempty"`
	Warnings    []string         `json:"warnings,omitempty"`
	Stats       struct {
		NodesVisited int `json:"nodes_visited"`
		MaxNodes     int `json:"max_nodes"`
		Depth        int `json:"depth"`
		EdgesEmitted int `json:"edges_emitted"`
		MaxEdges     int `json:"max_edges"`
	} `json:"stats"`
}
