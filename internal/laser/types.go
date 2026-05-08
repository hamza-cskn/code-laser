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
	FormatMarkdown Format = "markdown"
	FormatJSON     Format = "json"
	FormatCompact  Format = "compact"
)

type Config struct {
	Input              string
	Direction          Direction
	Depth              int
	MaxNodes           int
	Format             Format
	OutFile            string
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
	LockWait           time.Duration
}

type SourceLocation struct {
	AbsFile string
	RelFile string
	Line1   int
	Col1    int
}

type ProjectInfo struct {
	Name     string `json:"name,omitempty"`
	Root     string `json:"root"`
	Language string `json:"language"`
	Backend  string `json:"backend"`
}

type ReportStatus struct {
	Mode       string `json:"mode"`
	Backend    string `json:"backend"`
	Confidence string `json:"confidence"`
	Complete   bool   `json:"complete"`
	Reason     string `json:"reason,omitempty"`
}

type Symbol struct {
	Name      string `json:"name"`
	Detail    string `json:"detail,omitempty"`
	File      string `json:"file"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}

type Edge struct {
	From         Symbol `json:"from"`
	To           Symbol `json:"to"`
	CallSiteFile string `json:"call_site_file,omitempty"`
	CallSiteLine int    `json:"call_site_line,omitempty"`
	Confidence   string `json:"confidence"`
	Cycle        bool   `json:"cycle,omitempty"`
	Truncated    bool   `json:"truncated,omitempty"`
}

type VariableAccess struct {
	Function string `json:"function"`
	Name     string `json:"name"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Kind     string `json:"kind"`
}

type Report struct {
	Tool        string    `json:"tool"`
	Version     string    `json:"version"`
	GeneratedAt time.Time `json:"generated_at"`
	Input       struct {
		File string `json:"file"`
		Line int    `json:"line"`
	} `json:"input"`
	Project     ProjectInfo      `json:"project"`
	Status      ReportStatus     `json:"status"`
	Target      Symbol           `json:"target"`
	Downstream  []Edge           `json:"downstream,omitempty"`
	Upstream    []Edge           `json:"upstream,omitempty"`
	Reads       []VariableAccess `json:"reads,omitempty"`
	Writes      []VariableAccess `json:"writes,omitempty"`
	Limitations []string         `json:"limitations,omitempty"`
	Warnings    []string         `json:"warnings,omitempty"`
	Stats       struct {
		NodesVisited int `json:"nodes_visited"`
		MaxNodes     int `json:"max_nodes"`
		Depth        int `json:"depth"`
	} `json:"stats"`
}
