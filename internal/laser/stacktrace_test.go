package laser

import (
	"strings"
	"testing"
)

func TestStacktraceRendersBranchingCallsWithoutMergingRecords(t *testing.T) {
	r := baseMVPReport()
	caller := Symbol{Name: "caller()", File: "src/test/Caller.java", StartLine: 10}
	entry := Symbol{Name: "entry()", File: "src/test/Entry.java", StartLine: 2}
	bind := Symbol{Name: "bindSingleton()", File: "src/main/Registry.java", StartLine: 20}
	other := Symbol{Name: "other()", File: "src/main/Other.java", StartLine: 30}
	helper := Symbol{Name: "helper()", File: "src/main/Helper.java", StartLine: 7}
	r.Upstream = []Edge{
		{From: caller, To: r.Target, CallSites: []CallSite{{File: caller.File, StartLine: 12}}, Confidence: "lsp"},
		{From: entry, To: caller, CallSites: []CallSite{{File: entry.File, StartLine: 3}}, Confidence: "lsp"},
	}
	bindEdge := Edge{From: r.Target, To: bind, CallSites: []CallSite{{File: r.Target.File, StartLine: 4}, {File: r.Target.File, StartLine: 5}}, Confidence: "lsp"}
	r.Downstream = []Edge{
		bindEdge, bindEdge,
		{From: r.Target, To: other, CallSites: []CallSite{{File: r.Target.File, StartLine: 6}}, Confidence: "lsp"},
		bindEdge,
		{From: bind, To: helper, CallSites: []CallSite{{File: bind.File, StartLine: 24}}, Confidence: "lsp"},
		{From: helper, To: r.Target, Cycle: true, Confidence: "lsp"},
	}
	out, err := RenderWithConfig(r, Config{Format: FormatStacktrace, Verbosity: VerbosityFull, Source: SourceNone, MaxBytes: 20000})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"STATIC CALL TRACE", "not a runtime stack trace", "UPSTREAM", "DOWNSTREAM",
		"at caller() (src/test/Caller.java:12)", "at entry() (src/test/Entry.java:3)",
		"2x at bindSingleton() (src/main/Registry.java:20)", "at helper() (src/main/Helper.java:7)",
		"via=s0", "src/main/Registry.java:24", "internal/main.go:5", "sites_shown=2 sites_collected=2",
		"cycle=true", "Root", "not independently verified",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "at bindSingleton()") != 2 {
		t.Fatalf("nonconsecutive record was merged or duplicate run was not counted:\n%s", out)
	}
	if strings.Count(out, "[symbol=s0 target]") != 1 || !strings.Contains(out, "  UPSTREAM (callers)\n    at caller()") || !strings.Contains(out, "  DOWNSTREAM (callees)\n    2x at bindSingleton()") {
		t.Fatalf("expected one root with indented directional branches:\n%s", out)
	}
	if len(r.Downstream) != 6 || len(r.Upstream) != 2 {
		t.Fatal("render mutated graph records")
	}
}

func TestStacktraceKeepsUnavailableEdgesAndOptionalSections(t *testing.T) {
	r := baseMVPReport()
	missing := Symbol{Name: "missing()", File: "src/main/Missing.java", StartLine: 20}
	r.Downstream = []Edge{{From: r.Target, To: missing, Confidence: "lsp", CallSiteEvidence: CallSiteEvidence{State: "unavailable", Validation: "not_checked", Reason: "backend_empty"}}}
	r.Reads = []VariableAccess{{Name: "value", File: r.Target.File, Line: 4, Kind: "field"}}
	r.Writes = []VariableAccess{{Name: "result", File: r.Target.File, Line: 5, Kind: "field"}}
	r.Excerpts = []SourceExcerpt{{SymbolID: "s0", File: r.Target.File, StartLine: 3, EndLine: 3, Lines: []string{"func main() {"}}}
	r.Warnings = []string{"index incomplete"}
	r.Limitations = []string{"dynamic calls may be incomplete"}
	out, err := RenderWithConfig(r, Config{Format: FormatStacktrace, Verbosity: VerbosityNormal, Source: SourceTarget, MaxBytes: 20000})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"at missing()", "sites=unavailable", "reason=backend_empty", "READ", "value", "WRITE", "result", "func main() {", "index incomplete", "dynamic calls may be incomplete"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

func TestStacktraceHonorsByteBudget(t *testing.T) {
	r := baseMVPReport()
	for i := 0; i < 40; i++ {
		leaf := Symbol{Name: "leaf" + sourceLineText(i), File: "src/main/leaf.go", StartLine: i + 1}
		r.Downstream = append(r.Downstream, Edge{From: r.Target, To: leaf, CallSites: []CallSite{{File: r.Target.File, StartLine: i + 3}}, Confidence: "lsp"})
	}
	const maxBytes = 1800
	out, err := RenderWithConfig(r, Config{Format: FormatStacktrace, Verbosity: VerbosityBrief, Source: SourceNone, MaxBytes: maxBytes})
	if err != nil {
		t.Fatal(err)
	}
	if len([]byte(out)) > maxBytes || !strings.Contains(out, "truncated=true") || !strings.Contains(out, "omitted from output") {
		t.Fatalf("budget accounting failed (%d bytes):\n%s", len(out), out)
	}
}
