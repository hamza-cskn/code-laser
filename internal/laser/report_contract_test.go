package laser

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReportDeclaresNavigationContract(t *testing.T) {
	r := baseMVPReport()
	r.Project.Root = "/repo/my project"
	r.Sections.Downstream = SectionStatus{State: SectionPartial, Evidence: "lsp", Reason: "indexing incomplete"}
	for _, format := range []Format{FormatCompact, FormatMarkdown, FormatJSON} {
		t.Run(string(format), func(t *testing.T) {
			out, err := Render(r, format)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"/repo/my project", "indexing incomplete", "no relationships returned within scope"} {
				if !strings.Contains(out, want) {
					t.Errorf("missing %q:\n%s", want, out)
				}
			}
			if format == FormatJSON {
				var decoded map[string]any
				if err := json.Unmarshal([]byte(out), &decoded); err != nil {
					t.Fatal(err)
				}
				if decoded["symbol_id_scope"] != "report" || decoded["relationship_semantics"] != "static_calls_not_runtime_execution" || decoded["relationship_validation"] != "not_performed" {
					t.Fatalf("missing navigation contract: %s", out)
				}
			} else {
				for _, want := range []string{"report-local", "not execution order", "not independently verified", "Nx", "consecutive identical rendered lines", "not proof of no runtime calls"} {
					if !strings.Contains(out, want) {
						t.Errorf("missing %q:\n%s", want, out)
					}
				}
			}
		})
	}
}

func TestNormalFormatsDistinguishShownAndCollectedSites(t *testing.T) {
	r := baseMVPReport()
	r.Downstream = []Edge{{From: r.Target, To: Symbol{Name: "leaf", File: "leaf.go", StartLine: 1}, CallSites: []CallSite{{File: "main.go", StartLine: 4}, {File: "main.go", StartLine: 7}}}}
	for _, format := range []Format{FormatCompact, FormatMarkdown, FormatJSON} {
		out, err := Render(r, format)
		if err != nil {
			t.Fatal(err)
		}
		if format == FormatJSON {
			var decoded struct {
				Downstream []struct {
					Shown     int    `json:"call_sites_shown"`
					Collected int    `json:"call_sites_collected"`
					Evidence  string `json:"evidence"`
				} `json:"downstream"`
			}
			if err := json.Unmarshal([]byte(out), &decoded); err != nil {
				t.Fatal(err)
			}
			if len(decoded.Downstream) != 1 || decoded.Downstream[0].Shown != 1 || decoded.Downstream[0].Collected != 2 || decoded.Downstream[0].Evidence != "unknown" {
				t.Fatalf("misleading site evidence: %s", out)
			}
		} else if !strings.Contains(out, "sites_shown=1 sites_collected=2") || !strings.Contains(out, "evidence=unknown") {
			t.Fatalf("%s: misleading site evidence:\n%s", format, out)
		}
	}
}

func TestSameLineDeclarationsHaveDistinctReportIdentities(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "app.js")
	if err := os.WriteFile(path, []byte("const a = () => 1; const b = () => 2;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	item := lspCallHierarchyItem{Name: "anonymous", URI: pathToURI(path), Range: lspRange{Start: lspPosition{}, End: lspPosition{Character: 35}}, SelectionRange: lspRange{Start: lspPosition{Character: 6}, End: lspPosition{Character: 7}}}
	a := toSymbol(item, root, false)
	item.SelectionRange = lspRange{Start: lspPosition{Character: 24}, End: lspPosition{Character: 25}}
	b := toSymbol(item, root, false)
	r := baseMVPReport()
	r.Downstream = []Edge{{From: r.Target, To: a}, {From: r.Target, To: b}, {From: r.Target, To: a}}
	out := normalizeOutput(r, VerbosityBrief)
	if len(out.Symbols) != 3 || out.Downstream[0].To == out.Downstream[1].To || out.Downstream[0].To != out.Downstream[2].To || len(out.Downstream) != 3 {
		t.Fatalf("declaration identity lost: %+v", out)
	}
}

func TestSourceLineCapIsAnExplicitOmission(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(strings.Repeat("line\n", 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	r := baseMVPReport()
	r.Target = Symbol{Name: "target", File: "main.go", StartLine: 1, EndLine: 100}
	r.Input.Line = 90
	addSourceExcerpts(&r, Config{Source: SourceTarget, MaxSourceLines: 60}, root)
	for _, format := range []Format{FormatCompact, FormatMarkdown, FormatJSON} {
		out, err := Render(r, format)
		if err != nil {
			t.Fatal(err)
		}
		if format == FormatJSON {
			var decoded struct {
				Output struct {
					Truncated    bool `json:"truncated"`
					TargetSource struct {
						Shown   int    `json:"lines_shown"`
						Omitted int    `json:"lines_omitted"`
						Reason  string `json:"reason"`
					} `json:"target_source"`
				} `json:"output"`
			}
			if err := json.Unmarshal([]byte(out), &decoded); err != nil {
				t.Fatal(err)
			}
			if !decoded.Output.Truncated || decoded.Output.TargetSource.Shown != 60 || decoded.Output.TargetSource.Omitted != 40 || decoded.Output.TargetSource.Reason != "max_source_lines" {
				t.Fatalf("source omission hidden: %s", out)
			}
		} else {
			for _, want := range []string{"declaration=1-100", "lines_shown=60", "lines_omitted=40", "max_source_lines"} {
				if !strings.Contains(out, want) {
					t.Errorf("%s: missing %q:\n%s", format, want, out)
				}
			}
		}
	}
}

func TestCallSiteEvidenceDistinguishesMissingAndInvalidRanges(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("😀call()\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	valid := lspRange{Start: lspPosition{Character: 2}, End: lspPosition{Character: 6}}
	for _, tc := range []struct {
		name, file string
		ranges     []lspRange
		count      int
		want       CallSiteEvidence
	}{
		{"backend empty", "missing.go", nil, 0, CallSiteEvidence{State: "unavailable", Validation: "not_checked", Reason: "backend_empty"}},
		{"unreadable", "missing.go", []lspRange{valid}, 0, CallSiteEvidence{State: "unavailable", Validation: "not_checked", Reason: "source_unreadable", Unreadable: 1}},
		{"duplicate sites retained", "main.go", []lspRange{valid, valid}, 2, CallSiteEvidence{State: "available", Validation: "range_bounds_checked"}},
		{"outside file", "main.go", []lspRange{{Start: lspPosition{Line: 10}, End: lspPosition{Line: 10}}}, 0, CallSiteEvidence{State: "unavailable", Validation: "range_bounds_checked", Reason: "invalid_ranges", Rejected: 1}},
		{"outside line", "main.go", []lspRange{{Start: lspPosition{Character: 2}, End: lspPosition{Character: 100}}}, 0, CallSiteEvidence{State: "unavailable", Validation: "range_bounds_checked", Reason: "invalid_ranges", Rejected: 1}},
		{"reversed columns", "main.go", []lspRange{{Start: lspPosition{Character: 6}, End: lspPosition{Character: 2}}}, 0, CallSiteEvidence{State: "unavailable", Validation: "range_bounds_checked", Reason: "invalid_ranges", Rejected: 1}},
		{"split surrogate pair", "main.go", []lspRange{{Start: lspPosition{Character: 1}, End: lspPosition{Character: 6}}}, 0, CallSiteEvidence{State: "unavailable", Validation: "range_bounds_checked", Reason: "invalid_ranges", Rejected: 1}},
		{"partial", "main.go", []lspRange{valid, {Start: lspPosition{Line: -1}}}, 1, CallSiteEvidence{State: "partial", Validation: "range_bounds_checked", Reason: "invalid_ranges", Rejected: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sites, evidence := validCallSites(root, tc.file, tc.ranges)
			if len(sites) != tc.count || evidence != tc.want {
				t.Fatalf("sites=%+v evidence=%+v; want count=%d evidence=%+v", sites, evidence, tc.count, tc.want)
			}
			if len(sites) > 0 && (sites[0].StartCol != 2 || sites[0].EndCol != 6) {
				t.Fatalf("UTF-16 positions were not converted to scalar columns: %+v", sites[0])
			}
		})
	}
}

func TestTraversalCarriesSiteEvidenceWithoutMergingEdges(t *testing.T) {
	for _, direction := range []Direction{DirectionUpstream, DirectionDownstream} {
		for _, reason := range []string{"backend_empty", "source_unreadable", "invalid_ranges"} {
			t.Run(string(direction)+"/"+reason, func(t *testing.T) {
				root := t.TempDir()
				caller := lspCallHierarchyItem{Name: "caller", URI: pathToURI(filepath.Join(root, "caller.go"))}
				callee := lspCallHierarchyItem{Name: "callee", URI: pathToURI(filepath.Join(root, "callee.go"))}
				if reason != "source_unreadable" {
					if err := os.WriteFile(filepath.Join(root, "caller.go"), []byte("callee()\n"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				ranges := []lspRange{{Start: lspPosition{Line: 100}, End: lspPosition{Line: 100}}}
				if reason == "backend_empty" {
					ranges = nil
				}
				client, requests, responses := newPipeLSPClient()
				t.Cleanup(func() {
					client.closeTest()
					_ = requests.Close()
					_ = responses.Close()
				})
				serverErr := make(chan error, 1)
				go func() {
					frame, err := readFrame(bufio.NewReader(requests))
					if err != nil {
						serverErr <- err
						return
					}
					var request struct {
						ID int64 `json:"id"`
					}
					if err := json.Unmarshal(frame, &request); err != nil {
						serverErr <- err
						return
					}
					var result any
					if direction == DirectionDownstream {
						call := lspOutgoingCall{To: callee, FromRanges: ranges}
						result = []lspOutgoingCall{call, call}
					} else {
						call := lspIncomingCall{From: caller, FromRanges: ranges}
						result = []lspIncomingCall{call, call}
					}
					serverErr <- writeFrame(responses, map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
				}()
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				start := caller
				walk := walkDownstream
				if direction == DirectionUpstream {
					start, walk = callee, walkUpstream
				}
				edges, _, omitted, err := walk(ctx, client, root, start, 1, newTraversalBudget(start, 10, 10), false, time.Second, false)
				if err != nil {
					t.Fatal(err)
				}
				if err := <-serverErr; err != nil {
					t.Fatal(err)
				}
				if len(edges) != 2 || (reason != "backend_empty" && omitted != 2) {
					t.Fatalf("edges=%+v omitted=%d", edges, omitted)
				}
				r := baseMVPReport()
				r.Downstream = edges
				for _, format := range []Format{FormatCompact, FormatMarkdown, FormatJSON} {
					out, err := Render(r, format)
					if err != nil || !strings.Contains(out, reason) || !strings.Contains(out, "unavailable") {
						t.Fatalf("%s lost evidence: err=%v out=%s", format, err, out)
					}
				}
				for _, edge := range edges {
					if edge.From.Name != "caller" || edge.To.Name != "callee" || edge.CallSiteEvidence.State != "unavailable" || edge.CallSiteEvidence.Reason != reason || edge.Confidence != "lsp" {
						t.Fatalf("wrong edge evidence: %+v", edge)
					}
				}
			})
		}
	}
}

func TestByteTrimmingUpdatesCoverageWithoutClaimingNoRelationships(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(strings.Repeat(strings.Repeat("x", 80)+"\n", 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	r := baseMVPReport()
	r.Target = Symbol{Name: "target", File: "main.go", StartLine: 1, EndLine: 100}
	addSourceExcerpts(&r, Config{Source: SourceTarget, MaxSourceLines: 60}, root)
	r.Downstream = []Edge{{From: r.Target, To: Symbol{Name: "leaf", Detail: strings.Repeat("long signature ", 1000), File: "leaf.go", StartLine: 1}}}
	for _, format := range []Format{FormatCompact, FormatMarkdown, FormatJSON} {
		out, err := RenderWithConfig(r, Config{Format: format, Verbosity: VerbosityNormal, Source: SourceTarget, MaxBytes: 3000})
		if err != nil {
			t.Fatal(err)
		}
		if len(out) > 3000 || !strings.Contains(out, "1 returned relationships omitted from output") || !strings.Contains(out, "max_bytes") {
			t.Fatalf("%s: missing omission accounting: %s", format, out)
		}
		if format == FormatJSON {
			var decoded outputReport
			if err := json.Unmarshal([]byte(out), &decoded); err != nil {
				t.Fatal(err)
			}
			if len(decoded.Downstream) != 0 || strings.Contains(decoded.Sections.Downstream.Reason, "no relationships returned") || decoded.Output.DownstreamEdgesOmitted != 1 || decoded.Output.TargetSource.LinesShown != 0 || decoded.Output.TargetSource.LinesOmitted != 100 {
				t.Fatalf("misleading omission metadata: %+v", decoded)
			}
		}
	}
	if r.Output.TargetSource.LinesShown != 60 || r.Output.TargetSource.Reason != "max_source_lines" || len(r.Excerpts) != 1 || len(r.Downstream) != 1 {
		t.Fatal("render mutated the input report")
	}
}

func TestByteTrimmingPreservesUnavailableSourceReason(t *testing.T) {
	r := baseMVPReport()
	addSourceExcerpts(&r, Config{Source: SourceTarget, MaxSourceLines: 60}, t.TempDir())
	r.Downstream = []Edge{{From: r.Target, To: Symbol{Name: strings.Repeat("long_name", 1000), File: "leaf.go", StartLine: 1}}}
	out, err := RenderWithConfig(r, Config{Format: FormatJSON, Verbosity: VerbosityNormal, Source: SourceTarget, MaxBytes: 3000})
	if err != nil {
		t.Fatal(err)
	}
	var decoded outputReport
	if err := json.Unmarshal([]byte(out), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Output.TargetSource == nil || decoded.Output.TargetSource.Reason != "source_unreadable" || decoded.Output.TargetSource.LinesShown != 0 {
		t.Fatalf("byte trimming hid the source failure: %s", out)
	}
}

func TestEmptyGraphResultsPreserveSectionStates(t *testing.T) {
	for _, state := range []SectionState{SectionOK, SectionPartial, SectionFailed, SectionUnsupported, SectionNotRequested} {
		r := baseMVPReport()
		r.Sections.Upstream = SectionStatus{State: state}
		out := normalizeOutput(r, VerbosityNormal)
		if out.Sections.Upstream.State != state || strings.Contains(out.Sections.Upstream.Reason, "no relationships returned") != (state == SectionOK) {
			t.Fatalf("state %s became %+v", state, out.Sections.Upstream)
		}
	}
	r := baseMVPReport()
	r.Sections.Downstream = SectionStatus{State: SectionPartial, Evidence: "lsp", Reason: "request timeout"}
	markSectionPartial(&r.Sections.Downstream, "max nodes reached")
	markSectionPartial(&r.Sections.Downstream, "invalid ranges omitted")
	out := normalizeOutput(r, VerbosityNormal)
	for _, reason := range []string{"request timeout", "max nodes reached", "invalid ranges omitted"} {
		if !strings.Contains(out.Sections.Downstream.Reason, reason) {
			t.Fatalf("lost failure reason: %+v", out.Sections.Downstream)
		}
	}
}

func TestSourceCoverageHandlesCompleteUnavailableAndExclusiveEnd(t *testing.T) {
	for _, tc := range []struct {
		name                                   string
		endLine, endCol, limit, shown, omitted int
		missing, truncated                     bool
		reason                                 string
	}{
		{"complete", 2, 0, 2, 2, 0, false, false, ""},
		{"exclusive end at next line", 3, 1, 2, 2, 0, false, false, ""},
		{"unreadable", 2, 0, 2, 0, 2, true, false, "source_unreadable"},
		{"line cap", 3, 0, 2, 2, 1, false, true, "max_source_lines"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if !tc.missing {
				if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("first\nsecond\nthird\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			r := baseMVPReport()
			r.Input.Line = 1
			r.Target = Symbol{Name: "target", File: "main.go", StartLine: 1, EndLine: tc.endLine, EndCol: tc.endCol}
			addSourceExcerpts(&r, Config{Source: SourceTarget, MaxSourceLines: tc.limit}, root)
			c := r.Output.TargetSource
			if c == nil || c.LinesShown != tc.shown || c.LinesOmitted != tc.omitted || c.Reason != tc.reason || r.Output.Truncated != tc.truncated {
				t.Fatalf("coverage=%+v truncated=%t", c, r.Output.Truncated)
			}
		})
	}
}

func TestSymbolsPreserveModulePathsAndUnicodeSelection(t *testing.T) {
	root := t.TempDir()
	r := baseMVPReport()
	r.Project.Root = root
	paths := []string{"bukkit/src/main/my project/App.java", "bukkit/src/test/my project/App.java", "testkit/src/main/my project/App.java"}
	for _, path := range paths {
		abs := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte("😀run()"), 0o644); err != nil {
			t.Fatal(err)
		}
		item := lspCallHierarchyItem{Name: "run", URI: pathToURI(abs), Range: lspRange{End: lspPosition{Character: 7}}, SelectionRange: lspRange{Start: lspPosition{Character: 2}, End: lspPosition{Character: 5}}}
		symbol := toSymbol(item, root, false)
		if symbol.File != path || symbol.Selection.StartCol != 2 || symbol.Selection.EndCol != 5 {
			t.Fatalf("wrong source identity: %+v", symbol)
		}
		r.Downstream = append(r.Downstream, Edge{From: r.Target, To: symbol})
	}
	for _, format := range []Format{FormatCompact, FormatMarkdown, FormatJSON} {
		out, err := Render(r, format)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			if !strings.Contains(out, path) {
				t.Fatalf("%s lost navigable path %q", format, path)
			}
		}
	}
}
