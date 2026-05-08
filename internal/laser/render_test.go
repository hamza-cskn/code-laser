package laser

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRenderMarkdownUsesCompactTree(t *testing.T) {
	var r Report
	r.Tool = "code-laser"
	r.Version = version
	r.GeneratedAt = time.Now()
	r.Input.File = "src/main/java/mc/obliviate/arenacore/match/AbstractMatch.java"
	r.Input.Line = 56
	r.Project.Root = "/repo"
	r.Project.Language = "java"
	r.Project.Backend = "jdtls"
	r.Target = Symbol{Name: "addAsParticipant(UUID) : boolean", File: "src/main/java/mc/obliviate/arenacore/match/AbstractMatch.java", StartLine: 56}
	r.Limitations = []string{"dynamic calls may be incomplete"}

	parent := r.Target
	check := Symbol{Name: "notNull(T, Object) <T> : T", File: "src/main/java/mc/obliviate/arenacore/util/Check.java", StartLine: 13}
	ready := Symbol{Name: "isReadyToStart() : boolean", File: "src/main/java/mc/obliviate/arenacore/match/IMatch.java", StartLine: 34}
	guest := Symbol{Name: "addAsGuest(UUID) : boolean", File: "src/main/java/mc/obliviate/arenacore/match/AbstractMatch.java", StartLine: 78}
	r.Downstream = []Edge{
		{From: parent, To: check, CallSiteFile: parent.File, CallSiteLine: 58},
		{From: parent, To: check, CallSiteFile: parent.File, CallSiteLine: 58},
		{From: parent, To: ready, CallSiteFile: parent.File, CallSiteLine: 72},
		{From: ready, To: guest, CallSiteFile: ready.File, CallSiteLine: 72},
	}
	r.Reads = []VariableAccess{{Function: parent.Name, Name: "game.Started", File: parent.File, Line: 60, Kind: "field"}}
	r.Writes = []VariableAccess{{Function: parent.Name, Name: "this.started", File: parent.File, Line: 61, Kind: "field"}}

	out := renderMarkdown(r)
	if strings.Count(out, "notNull(T, Object)") != 1 {
		t.Fatalf("expected duplicate edge to render once:\n%s", out)
	}
	if strings.Contains(out, "src/main/java") {
		t.Fatalf("expected markdown symbol paths to use basenames:\n%s", out)
	}
	want := "  - `isReadyToStart() : boolean IMatch.java:34`"
	if !strings.Contains(out, want) {
		t.Fatalf("expected indented child %q in output:\n%s", want, out)
	}
	wantNested := "    - `addAsGuest(UUID) : boolean AbstractMatch.java:78`"
	if !strings.Contains(out, wantNested) {
		t.Fatalf("expected nested child %q in output:\n%s", wantNested, out)
	}
	if !strings.Contains(out, "## Reads") || !strings.Contains(out, "`game.Started` `AbstractMatch.java:60`") {
		t.Fatalf("expected reads section in output:\n%s", out)
	}
	if !strings.Contains(out, "## Writes") || !strings.Contains(out, "`this.started` `AbstractMatch.java:61`") {
		t.Fatalf("expected writes section in output:\n%s", out)
	}
}

func TestNormalizeArgsAllowsFlagsAfterInput(t *testing.T) {
	flags, input := normalizeArgs([]string{"Example.java:10", "--variables", "--depth", "3"})
	if input != "Example.java:10" {
		t.Fatalf("input = %q", input)
	}
	got := strings.Join(flags, " ")
	want := "--variables --depth 3"
	if got != want {
		t.Fatalf("flags = %q, want %q", got, want)
	}
}

func TestParseArgsAcceptsSingularReadWriteAliases(t *testing.T) {
	cfg, err := parseArgs([]string{"/tmp/Example.java:10", "--read", "--write", "--variables", "--project-name", "--no-limitations", "--show-abs-path"})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.IncludeReads || !cfg.IncludeWrites {
		t.Fatalf("expected read/write analysis enabled: %#v", cfg)
	}
	if !cfg.IncludeProjectName || !cfg.NoLimitations || !cfg.ShowAbsPath {
		t.Fatalf("expected output flags enabled: %#v", cfg)
	}
}

func TestParseArgsAcceptsCompactFormat(t *testing.T) {
	cfg, err := parseArgs([]string{"/tmp/Example.java:10", "--compact"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Format != FormatCompact {
		t.Fatalf("format = %q, want %q", cfg.Format, FormatCompact)
	}

	cfg, err = parseArgs([]string{"/tmp/Example.java:10", "--format", "compact"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Format != FormatCompact {
		t.Fatalf("format = %q, want %q", cfg.Format, FormatCompact)
	}
}

func TestParseArgsDirectionFlagsAreOptIn(t *testing.T) {
	cfg, err := parseArgs([]string{"/tmp/Example.java:10"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Direction != DirectionNone {
		t.Fatalf("default direction = %q, want %q", cfg.Direction, DirectionNone)
	}

	cfg, err = parseArgs([]string{"/tmp/Example.java:10", "--upstream"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Direction != DirectionUpstream {
		t.Fatalf("--upstream direction = %q", cfg.Direction)
	}

	cfg, err = parseArgs([]string{"/tmp/Example.java:10", "--downstream"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Direction != DirectionDownstream {
		t.Fatalf("--downstream direction = %q", cfg.Direction)
	}

	cfg, err = parseArgs([]string{"/tmp/Example.java:10", "--both"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Direction != DirectionBoth {
		t.Fatalf("--both direction = %q", cfg.Direction)
	}
}

func TestParseArgsHelp(t *testing.T) {
	_, err := parseArgs([]string{"--help"})
	if err != errHelp {
		t.Fatalf("expected help error, got %v", err)
	}
}

func TestRenderMarkdownAbsPathProjectNameNoLimitations(t *testing.T) {
	abs := filepath.ToSlash(filepath.Join("/", "repo", "src", "App.java"))
	var r Report
	r.Tool = "code-laser"
	r.Version = version
	r.GeneratedAt = time.Now()
	r.Input.File = abs
	r.Input.Line = 10
	r.Project.Name = "repo"
	r.Project.Root = filepath.ToSlash(filepath.Join("/", "repo"))
	r.Project.Language = "java"
	r.Project.Backend = "jdtls"
	r.Target = Symbol{Name: "run() : void", File: abs, StartLine: 10, EndLine: 12}
	r.Reads = []VariableAccess{{Function: "run() : void", Name: "this.value", File: abs, Line: 11, Kind: "field"}}

	out := renderMarkdown(r)
	if !strings.Contains(out, "- Name: `repo`") {
		t.Fatalf("expected project name:\n%s", out)
	}
	if !strings.Contains(out, abs+":10-12") || !strings.Contains(out, abs+":11") {
		t.Fatalf("expected absolute paths:\n%s", out)
	}
	if strings.Contains(out, "## Limitations") {
		t.Fatalf("expected limitations omitted:\n%s", out)
	}
}

func TestRenderCompactIncludesStatusAndEdges(t *testing.T) {
	var r Report
	r.Input.File = "src/App.java"
	r.Input.Line = 10
	r.Project.Root = "/repo"
	r.Project.Language = "java"
	r.Project.Backend = "jdtls"
	r.Status = ReportStatus{Mode: "lsp", Backend: "jdtls", Confidence: "high", Complete: true}
	r.Target = Symbol{Name: "run() : void", File: "src/App.java", StartLine: 10}
	r.Downstream = []Edge{{
		From:         r.Target,
		To:           Symbol{Name: "ping() : void", File: "src/Util.java", StartLine: 4},
		CallSiteFile: "src/App.java",
		CallSiteLine: 11,
	}}
	r.Reads = []VariableAccess{{Function: "run() : void", Name: "this.value", File: "src/App.java", Line: 10, Kind: "field"}}

	out := renderCompact(r)
	if !strings.Contains(out, "STATUS mode=lsp confidence=high complete=true") {
		t.Fatalf("missing status:\n%s", out)
	}
	if !strings.Contains(out, "DOWN run() : void App.java:10 -> ping() : void Util.java:4 @ App.java:11") {
		t.Fatalf("missing downstream edge:\n%s", out)
	}
	if !strings.Contains(out, "READS this.value App.java:10 [field]") {
		t.Fatalf("missing reads:\n%s", out)
	}
}
