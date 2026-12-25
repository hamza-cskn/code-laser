//go:build integration

package laser

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// This is a release gate, not a developer smoke test. With the integration tag,
// every certified backend must be installed and every fixture must return both
// directions. Missing servers and empty hierarchies are failures.
func TestCertifiedBackendMatrix(t *testing.T) {
	tests := []struct {
		name, file, target, callee, calleeFile     string
		line, downstreamCallsite, upstreamCallsite int
		versionNeedle                              string
	}{
		{"go", "go-mini/main.go", "target", "leaf", "leaf.go", 4, 4, 7, "v0.21.0"},
		{"java", "java-mini/src/main/java/example/App.java", "run", "ping", "Util.java", 5, 5, 9, "1.61.0"},
		{"csharp", "csharp-mini/Program.cs", "Target", "Leaf", "Helpers.cs", 5, 5, 8, "0.27.0"},
		{"javascript", "javascript-mini/app.js", "target", "leaf", "leaf.js", 4, 4, 6, "6.0.0"},
		{"typescript", "typescript-mini/app.ts", "target", "leaf", "leaf.ts", 4, 4, 6, "6.0.0"},
		{"python", "python-mini/app.py", "target", "leaf", "leaf.py", 4, 4, 6, "1.1.411"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := filepath.Join("testdata", tc.file) + ":" + sourceLineText(tc.line)
			report, err := Execute(Config{
				Input: input, Direction: DirectionBoth, Depth: 1, MaxNodes: 20, MaxEdges: 40,
				MaxBytes: 16000, MaxSourceLines: 20, Format: FormatJSON, Verbosity: VerbosityNormal,
				Source: SourceTarget, NoFallback: true, Timeout: 60 * time.Second,
				InitTimeout: 20 * time.Second, IndexTimeout: 45 * time.Second, RequestTimeout: 40 * time.Second,
				TraversalTimeout: 45 * time.Second, LockWait: 10 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			if report.Sections.Upstream.State != SectionOK || report.Sections.Downstream.State != SectionOK {
				t.Fatalf("section states: %#v", report.Sections)
			}
			assertPinnedBackendVersion(t, tc.name, tc.versionNeedle, report.Project.BackendVersion)
			if len(report.Upstream) == 0 || len(report.Downstream) == 0 {
				t.Fatalf("expected callers and callees, got up=%d down=%d", len(report.Upstream), len(report.Downstream))
			}
			if callableBaseName(report.Target.Name) != tc.target || filepath.Base(report.Target.File) != filepath.Base(tc.file) {
				t.Fatalf("wrong target: got %#v, want %s in %s", report.Target, tc.target, tc.file)
			}
			if !hasExactEdge(report.Downstream, tc.target, tc.callee, tc.calleeFile, filepath.Base(tc.file), tc.downstreamCallsite) {
				t.Fatalf("missing exact cross-file downstream edge: %#v", report.Downstream)
			}
			if !hasCallsiteTo(report.Upstream, tc.target, filepath.Base(tc.file), tc.upstreamCallsite) {
				t.Fatalf("missing exact upstream callsite: %#v", report.Upstream)
			}
		})
	}
}

func assertPinnedBackendVersion(t *testing.T, language, want, reported string) {
	t.Helper()
	if reported != "" && strings.Contains(reported, want) {
		return
	}
	command := ""
	args := []string{"--version"}
	switch language {
	case "javascript", "typescript":
		command = "typescript-language-server"
	case "python":
		serverPath, err := exec.LookPath("pyright-langserver")
		if err != nil {
			t.Fatal(err)
		}
		command = filepath.Join(filepath.Dir(serverPath), "pyright")
	default:
		t.Fatalf("backend version %q does not match pinned %q", reported, want)
	}
	out, err := exec.Command(command, args...).CombinedOutput()
	if err != nil || !strings.Contains(string(out), want) {
		t.Fatalf("backend version mismatch: command=%s output=%q err=%v want=%s", command, out, err, want)
	}
}

func hasExactEdge(edges []Edge, from, to, toFile, siteFile string, siteLine int) bool {
	for _, edge := range edges {
		if callableBaseName(edge.From.Name) == from && callableBaseName(edge.To.Name) == to && filepath.Base(edge.To.File) == toFile && hasCallsite(edge, siteFile, siteLine) {
			return true
		}
	}
	return false
}

func hasCallsiteTo(edges []Edge, to, siteFile string, siteLine int) bool {
	for _, edge := range edges {
		if callableBaseName(edge.To.Name) == to && hasCallsite(edge, siteFile, siteLine) {
			return true
		}
	}
	return false
}

func hasCallsite(edge Edge, file string, line int) bool {
	for _, site := range edge.CallSites {
		if filepath.Base(site.File) == file && site.StartLine == line {
			return true
		}
	}
	return edge.CallSiteLine == line && filepath.Base(edge.CallSiteFile) == file
}
