package laser

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetectLanguageMVPExtensions(t *testing.T) {
	tests := map[string][2]string{
		"main.go": {"go", "gopls"}, "App.java": {"java", "jdtls"},
		"App.cs": {"csharp", "csharp-ls"}, "app.js": {"javascript", "typescript-language-server"},
		"view.jsx": {"javascript", "typescript-language-server"}, "app.ts": {"typescript", "typescript-language-server"},
		"view.tsx": {"typescript", "typescript-language-server"}, "main.py": {"python", "pyright-langserver"},
	}
	for file, want := range tests {
		lang, backend, err := DetectLanguage(file)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if lang != want[0] || backend != want[1] {
			t.Fatalf("%s: got %s/%s, want %s/%s", file, lang, backend, want[0], want[1])
		}
	}
}

func TestMVPDefaultsAndOutputControls(t *testing.T) {
	cfg, err := parseArgs([]string{"main.go:10"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Direction != DirectionBoth || cfg.Format != FormatCompact || cfg.Verbosity != VerbosityNormal {
		t.Fatalf("unexpected defaults: %#v", cfg)
	}
	if cfg.MaxNodes != 100 || cfg.MaxEdges != 200 || cfg.MaxBytes != 16000 || cfg.MaxSourceLines != 60 {
		t.Fatalf("unexpected limits: %#v", cfg)
	}

	cfg, err = parseArgs([]string{"main.go:10", "--direction", "none", "--verbosity", "full", "--source", "neighbors", "--max-edges", "7", "--max-bytes", "900", "--max-source-lines", "12", "--root", "/tmp/project"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Direction != DirectionNone || cfg.Verbosity != VerbosityFull || cfg.Source != SourceNeighbors || cfg.MaxEdges != 7 || cfg.MaxBytes != 900 || cfg.MaxSourceLines != 12 || cfg.Root != "/tmp/project" {
		t.Fatalf("options not applied: %#v", cfg)
	}
}

func TestBackendArguments(t *testing.T) {
	for _, backend := range []string{"typescript-language-server", "pyright-langserver"} {
		args, lock, err := backendArgs(backend, "/tmp/project", Config{})
		if err != nil || lock != nil || len(args) != 1 || args[0] != "--stdio" {
			t.Fatalf("%s: args=%v lock=%v err=%v", backend, args, lock, err)
		}
	}
	for _, backend := range []string{"gopls", "csharp-ls"} {
		args, lock, err := backendArgs(backend, "/tmp/project", Config{})
		if err != nil || lock != nil || len(args) != 0 {
			t.Fatalf("%s: args=%v lock=%v err=%v", backend, args, lock, err)
		}
	}
}

func TestNormalizedJSONUsesUniqueSymbolsAndDistinctPaths(t *testing.T) {
	r := baseMVPReport()
	a := Symbol{Name: "Run", File: "service/a/worker.go", StartLine: 10}
	b := Symbol{Name: "Run", File: "service/b/worker.go", StartLine: 10}
	r.Downstream = []Edge{
		{From: r.Target, To: a, CallSites: []CallSite{{File: r.Target.File, StartLine: 5}}, Confidence: "lsp"},
		{From: r.Target, To: b, CallSites: []CallSite{{File: r.Target.File, StartLine: 6}}, Confidence: "lsp"},
	}
	out, err := RenderWithConfig(r, Config{Format: FormatJSON, Verbosity: VerbosityNormal, Source: SourceNone, MaxBytes: 10000})
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Symbols    []outputSymbol `json:"symbols"`
		Downstream []outputEdge   `json:"downstream"`
	}
	if err := json.Unmarshal([]byte(out), &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Symbols) != 3 || len(decoded.Downstream) != 2 {
		t.Fatalf("unexpected normalized report: %s", out)
	}
	if !strings.Contains(out, "service/a/worker.go") || !strings.Contains(out, "service/b/worker.go") {
		t.Fatalf("ambiguous paths lost: %s", out)
	}
}

func TestRenderBudgetKeepsValidJSON(t *testing.T) {
	r := baseMVPReport()
	for i := 0; i < 20; i++ {
		to := Symbol{Name: fmt.Sprintf("FunctionWithLongName%d", i), File: fmt.Sprintf("internal/pkg%d/file.go", i), StartLine: i + 1}
		r.Downstream = append(r.Downstream, Edge{From: r.Target, To: to, CallSites: []CallSite{{File: r.Target.File, StartLine: i + 2}}, Confidence: "lsp"})
	}
	// Leave room for the contract and omission metadata, but not the graph.
	cfg := Config{Format: FormatJSON, Verbosity: VerbosityBrief, Source: SourceNone, MaxBytes: 1800}
	out, err := RenderWithConfig(r, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len([]byte(out)) > cfg.MaxBytes {
		t.Fatalf("output size=%d, limit=%d", len(out), cfg.MaxBytes)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(out), &decoded); err != nil {
		t.Fatalf("invalid budgeted JSON: %v\n%s", err, out)
	}
	output := decoded["output"].(map[string]any)
	if output["truncated"] != true {
		t.Fatalf("expected truncation metadata: %s", out)
	}
}

func TestSourceExcerptHonorsLineLimit(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "main.go")
	if err := os.WriteFile(path, []byte("package p\n\nfunc target() {\n\tprintln(1)\n\tprintln(2)\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := baseMVPReport()
	r.Target = Symbol{Name: "target", File: "main.go", StartLine: 3, EndLine: 6}
	addSourceExcerpts(&r, Config{Verbosity: VerbosityNormal, Source: SourceTarget, MaxSourceLines: 2}, root)
	if len(r.Excerpts) != 1 || len(r.Excerpts[0].Lines) != 2 || r.Excerpts[0].StartLine != 3 {
		t.Fatalf("unexpected excerpts: %#v", r.Excerpts)
	}
}

func TestSourceExcerptKeepsDeclarationAndQueriedLine(t *testing.T) {
	root := t.TempDir()
	lines := make([]string, 100)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d", i+1)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	r := baseMVPReport()
	r.Input.Line = 90
	r.Target = Symbol{Name: "target", File: "main.go", StartLine: 1, EndLine: 100}
	addSourceExcerpts(&r, Config{Verbosity: VerbosityBrief, Source: SourceTarget, MaxSourceLines: 60}, root)
	if len(r.Excerpts) != 2 || r.Excerpts[0].StartLine != 1 || r.Excerpts[1].StartLine > 90 || r.Excerpts[1].EndLine < 90 {
		t.Fatalf("declaration/query not retained: %#v", r.Excerpts)
	}
	if got := len(r.Excerpts[0].Lines) + len(r.Excerpts[1].Lines); got != 60 {
		t.Fatalf("excerpt lines=%d, want 60", got)
	}
}

func TestFullTextFormatsRenderEveryCallsiteAndEvidence(t *testing.T) {
	r := baseMVPReport()
	r.Sections.Reads = SectionStatus{State: SectionOK, Evidence: "lexical_heuristic"}
	r.Downstream = []Edge{{From: r.Target, To: Symbol{Name: "leaf", File: "leaf.go", StartLine: 1}, CallSites: []CallSite{{File: "main.go", StartLine: 4}, {File: "main.go", StartLine: 7}}, Confidence: "lsp"}}
	for _, format := range []Format{FormatCompact, FormatMarkdown} {
		out, err := RenderWithConfig(r, Config{Format: format, Verbosity: VerbosityFull, Source: SourceNone, MaxBytes: 10000})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "main.go:4") || !strings.Contains(out, "main.go:7") || !strings.Contains(out, "lexical_heuristic") {
			t.Fatalf("format %s omitted evidence:\n%s", format, out)
		}
	}
}

func TestRepeatedOutputLinesCarryCountsWithoutChangingEdges(t *testing.T) {
	r := baseMVPReport()
	callee := Symbol{Name: "bindSingleton", File: "ServiceRegistry.java", StartLine: 16, EndLine: 30}
	for _, group := range []struct{ line, count int }{{262, 4}, {300, 6}} {
		edge := Edge{From: r.Target, To: callee, CallSites: []CallSite{{File: r.Target.File, StartLine: group.line}}, Confidence: "lsp"}
		for i := 0; i < group.count; i++ {
			r.Downstream = append(r.Downstream, edge)
		}
	}
	for _, format := range []Format{FormatMarkdown, FormatCompact, FormatJSON} {
		out, err := RenderWithConfig(r, Config{Format: format, Verbosity: VerbosityFull, Source: SourceNone, MaxBytes: 20000})
		if err != nil {
			t.Fatal(err)
		}
		if format == FormatJSON {
			var decoded struct {
				Downstream []json.RawMessage `json:"downstream"`
			}
			if err := json.Unmarshal([]byte(out), &decoded); err != nil {
				t.Fatal(err)
			}
			if len(decoded.Downstream) != 10 {
				t.Fatalf("JSON graph changed: got %d edges, want 10", len(decoded.Downstream))
			}
			continue
		}
		if format == FormatMarkdown && (strings.Count(out, "-> s1") != 2 || !strings.Contains(out, "- 4x `s0 -> s1` at `internal/main.go:262`") || !strings.Contains(out, "- 6x `s0 -> s1` at `internal/main.go:300`")) {
			t.Fatalf("Markdown counts wrong:\n%s", out)
		}
		if format == FormatCompact && (strings.Count(out, "DOWN s0 -> s1") != 2 || !strings.Contains(out, "4x DOWN s0 -> s1 @ internal/main.go:262") || !strings.Contains(out, "6x DOWN s0 -> s1 @ internal/main.go:300")) {
			t.Fatalf("compact counts wrong:\n%s", out)
		}
	}
	if len(r.Downstream) != 10 {
		t.Fatal("render mutated the graph")
	}
}

func TestCountedLinesOnlyMergeConsecutiveRuns(t *testing.T) {
	var out strings.Builder
	writeCountedLines(&out, []string{"- A", "- A", "- B", "- A", "- A", "DOWN C", "DOWN C"})
	want := "- 2x A\n- B\n- 2x A\n2x DOWN C\n"
	if out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
}

func TestBriefHonorsExplicitSource(t *testing.T) {
	r := baseMVPReport()
	r.Output.Source = SourceTarget
	r.Excerpts = []SourceExcerpt{{File: "main.go", StartLine: 3, EndLine: 3, Lines: []string{"func main()"}}}
	out, err := RenderWithConfig(r, Config{Format: FormatJSON, Verbosity: VerbosityBrief, Source: SourceTarget, MaxBytes: 10000})
	if err != nil || !strings.Contains(out, "func main()") {
		t.Fatalf("explicit source lost: err=%v out=%s", err, out)
	}
}

func TestByteBudgetTrimsVariableRecords(t *testing.T) {
	r := baseMVPReport()
	for i := 0; i < 100; i++ {
		r.Reads = append(r.Reads, VariableAccess{Name: fmt.Sprintf("long_variable_name_%d", i), File: "main.go", Line: i + 1, Kind: "read"})
	}
	out, err := RenderWithConfig(r, Config{Format: FormatJSON, Verbosity: VerbosityBrief, Source: SourceNone, MaxBytes: 1400})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > 1400 || !strings.Contains(out, "reads_omitted") {
		t.Fatalf("optional reads not budgeted (%d bytes): %s", len(out), out)
	}
}

func TestFileURIPathRoundTripWithSpaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "my project", "main.go")
	uri := pathToURI(path)
	if !strings.Contains(uri, "my%20project") || uriToPath(uri) != path {
		t.Fatalf("round trip failed: %q -> %q", uri, uriToPath(uri))
	}
}

func TestTraversalBudgetIsSharedAndAdmitsBeforeEmission(t *testing.T) {
	start := lspCallHierarchyItem{Name: "target", URI: "file:///repo/main.go"}
	b := newTraversalBudget(start, 2, 1)
	if ok, fresh, _ := b.admit("downstream"); !ok || !fresh {
		t.Fatal("first direction should consume the shared capacity")
	}
	if ok, _, _ := b.admit("upstream"); ok {
		t.Fatal("second direction exceeded the shared capacity")
	}
}

func TestTraversalBudgetReportsExhaustedLimit(t *testing.T) {
	start := lspCallHierarchyItem{Name: "target", URI: "file:///repo/main.go"}
	byEdges := newTraversalBudget(start, 10, 1)
	_, _, _ = byEdges.admit("first")
	if ok, _, limit := byEdges.admit("second"); ok || limit != limitEdges {
		t.Fatalf("got ok=%v limit=%q, want edge rejection", ok, limit)
	}
	byNodes := newTraversalBudget(start, 1, 10)
	if ok, _, limit := byNodes.admit("other"); ok || limit != limitNodes {
		t.Fatalf("got ok=%v limit=%q, want node rejection", ok, limit)
	}
}

func TestValidCallSitesRejectsOutOfFileRanges(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	valid := lspRange{Start: lspPosition{Line: 1}, End: lspPosition{Line: 1, Character: 2}}
	invalid := lspRange{Start: lspPosition{Line: 269}, End: lspPosition{Line: 269, Character: 2}}
	sites, evidence := validCallSites(root, "main.go", []lspRange{valid, invalid})
	if len(sites) != 1 || evidence.Rejected != 1 || sites[0].StartLine != 2 {
		t.Fatalf("got sites=%+v evidence=%+v", sites, evidence)
	}
}

func TestJDTLSArgsPreserveUserHome(t *testing.T) {
	args, lock, err := backendArgs("jdtls", t.TempDir(), Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unlockWorkspace(lock) })
	for _, arg := range args {
		if strings.Contains(arg, "-Duser.home=") {
			t.Fatalf("jdtls must inherit the user's dependency caches: %q", arg)
		}
	}
}

func TestUTF16ColumnConvertsToUnicodeScalarColumn(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "main.go")
	if err := os.WriteFile(path, []byte("😀call()\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := scalarColumn(root, "main.go", 0, 2); got != 2 {
		t.Fatalf("column=%d, want 2", got)
	}
}

func TestVersionFloor(t *testing.T) {
	if !versionAtLeast("0.27.0", 0, 27, 0) || !versionAtLeast("v0.28.1", 0, 27, 0) || versionAtLeast("0.26.9", 0, 27, 0) || versionAtLeast("unknown", 0, 27, 0) {
		t.Fatal("version comparison failed")
	}
}

func baseMVPReport() Report {
	var r Report
	r.SchemaVersion = 1
	r.Tool, r.Version = "code-laser", version
	r.Input.File, r.Input.Line = "internal/main.go", 4
	r.Project = ProjectInfo{Root: "/repo", Language: "go", Backend: "gopls"}
	r.Scope = ScopeInfo{Direction: DirectionBoth, Depth: 2, MaxNodes: 100, MaxEdges: 200}
	r.Sections.Upstream = SectionStatus{State: SectionOK, Evidence: "lsp"}
	r.Sections.Downstream = SectionStatus{State: SectionOK, Evidence: "lsp"}
	r.Sections.Reads = SectionStatus{State: SectionNotRequested}
	r.Sections.Writes = SectionStatus{State: SectionNotRequested}
	r.Target = Symbol{Name: "main", File: "internal/main.go", StartLine: 3, EndLine: 8}
	return r
}
