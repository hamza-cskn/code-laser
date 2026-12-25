package laser

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

type outputSymbol struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Detail    string       `json:"detail,omitempty"`
	File      string       `json:"file,omitempty"`
	StartLine int          `json:"start_line,omitempty"`
	StartCol  int          `json:"start_col,omitempty"`
	EndLine   int          `json:"end_line,omitempty"`
	EndCol    int          `json:"end_col,omitempty"`
	Selection *SourceRange `json:"selection,omitempty"`
}

type outputEdge struct {
	From               string           `json:"from"`
	To                 string           `json:"to"`
	CallSites          []CallSite       `json:"call_sites,omitempty"`
	CallSitesShown     int              `json:"call_sites_shown"`
	CallSitesCollected int              `json:"call_sites_collected"`
	CallSiteEvidence   CallSiteEvidence `json:"call_site_evidence"`
	Evidence           string           `json:"evidence"`
	Cycle              bool             `json:"cycle,omitempty"`
}

type outputReport struct {
	SchemaVersion          int    `json:"schema_version"`
	Tool                   string `json:"tool"`
	Version                string `json:"version"`
	SymbolIDScope          string `json:"symbol_id_scope"`
	RelationshipSemantics  string `json:"relationship_semantics"`
	RelationshipValidation string `json:"relationship_validation"`
	CallSiteCountSemantics string `json:"call_site_count_semantics"`
	Input                  struct {
		File string `json:"file"`
		Line int    `json:"line"`
	} `json:"input"`
	Project  ProjectInfo `json:"project"`
	Scope    ScopeInfo   `json:"scope"`
	Sections struct {
		Upstream   SectionStatus `json:"upstream"`
		Downstream SectionStatus `json:"downstream"`
		Reads      SectionStatus `json:"reads"`
		Writes     SectionStatus `json:"writes"`
	} `json:"sections"`
	Target      string           `json:"target"`
	Symbols     []outputSymbol   `json:"symbols"`
	Upstream    []outputEdge     `json:"upstream"`
	Downstream  []outputEdge     `json:"downstream"`
	Reads       []VariableAccess `json:"reads,omitempty"`
	Writes      []VariableAccess `json:"writes,omitempty"`
	Excerpts    []SourceExcerpt  `json:"excerpts,omitempty"`
	Warnings    []string         `json:"warnings,omitempty"`
	Limitations []string         `json:"limitations,omitempty"`
	Output      OutputInfo       `json:"output"`
}

func RenderWithConfig(report Report, cfg Config) (string, error) {
	report.Output.Verbosity = cfg.Verbosity
	report.Output.Source = effectiveSourceMode(cfg)
	report.Output.MaxBytes = cfg.MaxBytes
	if report.Output.Verbosity == "" {
		report.Output.Verbosity = VerbosityNormal
	}

	render := func(r Report) (string, error) { return renderConfigured(r, cfg.Format, cfg.Verbosity) }
	out, err := render(report)
	if err != nil || cfg.MaxBytes <= 0 || len([]byte(out)) <= cfg.MaxBytes {
		return out, err
	}
	report.Output.Truncated = true
	report.Output.TruncationReason = appendReason(report.Output.TruncationReason, fmt.Sprintf("max bytes reached: %d", cfg.MaxBytes))
	report.Output.ExcerptsOmitted += len(report.Excerpts)
	report.Excerpts = nil
	if report.Output.TargetSource != nil && report.Output.TargetSource.LinesShown > 0 {
		updateTargetSourceCoverage(&report, "max_bytes")
	}
	out, err = render(report)
	if err != nil {
		return "", err
	}
	for len([]byte(out)) > cfg.MaxBytes && (len(report.Upstream) > 0 || len(report.Downstream) > 0) {
		if len(report.Upstream) >= len(report.Downstream) && len(report.Upstream) > 0 {
			report.Upstream = report.Upstream[:len(report.Upstream)-1]
			report.Output.UpstreamEdgesOmitted++
		} else if len(report.Downstream) > 0 {
			report.Downstream = report.Downstream[:len(report.Downstream)-1]
			report.Output.DownstreamEdgesOmitted++
		}
		report.Output.EdgesOmitted++
		out, err = render(report)
		if err != nil {
			return "", err
		}
	}
	for len([]byte(out)) > cfg.MaxBytes && (len(report.Reads) > 0 || len(report.Writes) > 0) {
		if len(report.Reads) >= len(report.Writes) && len(report.Reads) > 0 {
			report.Reads = report.Reads[:len(report.Reads)-1]
			report.Output.ReadsOmitted++
		} else {
			report.Writes = report.Writes[:len(report.Writes)-1]
			report.Output.WritesOmitted++
		}
		out, err = render(report)
		if err != nil {
			return "", err
		}
	}
	if len([]byte(out)) > cfg.MaxBytes {
		return "", fmt.Errorf("Error: --max-bytes %d is too small for the mandatory report envelope", cfg.MaxBytes)
	}
	return out, nil
}

func renderConfigured(r Report, format Format, verbosity Verbosity) (string, error) {
	v := normalizeOutput(r, verbosity)
	switch format {
	case FormatJSON:
		b, err := json.MarshalIndent(v, "", "  ")
		return string(b), err
	case FormatCompact:
		return renderNormalizedCompact(v), nil
	case FormatMarkdown:
		return renderNormalizedMarkdown(v), nil
	case FormatStacktrace:
		return renderNormalizedStacktrace(v), nil
	default:
		return "", fmt.Errorf("unsupported output format: %s", format)
	}
}

func normalizeOutput(r Report, verbosity Verbosity) outputReport {
	var out outputReport
	out.SchemaVersion = r.SchemaVersion
	if out.SchemaVersion == 0 {
		out.SchemaVersion = 1
	}
	out.Tool, out.Version, out.Input = r.Tool, r.Version, r.Input
	out.SymbolIDScope = "report"
	out.RelationshipSemantics = "static_calls_not_runtime_execution"
	out.RelationshipValidation = "not_performed"
	out.CallSiteCountSemantics = "retained_entries_not_unique_or_runtime"
	out.Project, out.Scope, out.Sections = r.Project, r.Scope, r.Sections
	out.Sections.Upstream = graphSectionStatus(r.Sections.Upstream, len(r.Upstream), r.Output.UpstreamEdgesOmitted)
	out.Sections.Downstream = graphSectionStatus(r.Sections.Downstream, len(r.Downstream), r.Output.DownstreamEdgesOmitted)
	out.Reads, out.Writes, out.Excerpts = r.Reads, r.Writes, r.Excerpts
	out.Warnings, out.Limitations, out.Output = r.Warnings, r.Limitations, r.Output
	if out.Output.Verbosity == "" {
		out.Output.Verbosity = verbosity
	}

	ids := map[string]string{}
	add := func(s Symbol) string {
		key := symbolRenderKey(s)
		if id, ok := ids[key]; ok {
			return id
		}
		id := fmt.Sprintf("s%d", len(out.Symbols))
		ids[key] = id
		detail := s.Detail
		if verbosity == VerbosityBrief {
			detail = ""
		}
		out.Symbols = append(out.Symbols, outputSymbol{ID: id, Name: s.Name, Detail: detail, File: s.File, StartLine: s.StartLine, StartCol: s.StartCol, EndLine: s.EndLine, EndCol: s.EndCol, Selection: s.Selection})
		return id
	}
	out.Target = add(r.Target)
	convert := func(edges []Edge) []outputEdge {
		converted := make([]outputEdge, 0, len(edges))
		for _, e := range edges {
			sites := append([]CallSite(nil), e.CallSites...)
			if len(sites) == 0 && e.CallSiteFile != "" {
				sites = []CallSite{{File: e.CallSiteFile, StartLine: e.CallSiteLine}}
			}
			shown := sites
			if verbosity != VerbosityFull && len(shown) > 1 {
				shown = shown[:1]
			}
			evidence := e.Confidence
			if evidence == "" {
				evidence = "unknown"
			}
			siteEvidence := e.CallSiteEvidence
			if siteEvidence.State == "" {
				siteEvidence = CallSiteEvidence{State: "unavailable", Validation: "not_checked", Reason: "not_collected"}
				if len(sites) > 0 {
					siteEvidence.State, siteEvidence.Reason = "available", ""
				}
			}
			converted = append(converted, outputEdge{From: add(e.From), To: add(e.To), CallSites: shown, CallSitesShown: len(shown), CallSitesCollected: len(sites), CallSiteEvidence: siteEvidence, Evidence: evidence, Cycle: e.Cycle})
		}
		return converted
	}
	out.Upstream = convert(r.Upstream)
	out.Downstream = convert(r.Downstream)
	if verbosity == VerbosityBrief && out.Output.Source == SourceNone {
		out.Excerpts = nil
	}
	sort.SliceStable(out.Symbols, func(i, j int) bool { return numericID(out.Symbols[i].ID) < numericID(out.Symbols[j].ID) })
	return out
}

func numericID(id string) int {
	var n int
	_, _ = fmt.Sscanf(id, "s%d", &n)
	return n
}

func writeCountedLines(out *strings.Builder, lines []string) {
	for i := 0; i < len(lines); {
		line := lines[i]
		count := 1
		for i+count < len(lines) && lines[i+count] == line {
			count++
		}
		if count == 1 {
			fmt.Fprintln(out, line)
		} else if strings.HasPrefix(line, "- ") {
			fmt.Fprintf(out, "- %dx %s\n", count, line[2:])
		} else if indent := len(line) - len(strings.TrimLeft(line, " ")); indent > 0 {
			fmt.Fprintf(out, "%s%dx %s\n", line[:indent], count, line[indent:])
		} else {
			fmt.Fprintf(out, "%dx %s\n", count, line)
		}
		i += count
	}
}

func renderNormalizedCompact(r outputReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "REPORT schema=%d input=%s:%d\n", r.SchemaVersion, r.Input.File, r.Input.Line)
	fmt.Fprintf(&b, "ROOT %q\n", r.Project.Root)
	writeReportContract(&b, "NOTE ")
	for _, s := range r.Symbols {
		label := "SYMBOL"
		if s.ID == r.Target {
			label = "TARGET"
		}
		fmt.Fprintf(&b, "%s %s %s", label, s.ID, strings.TrimSpace(s.Name+" "+s.Detail))
		if s.File != "" {
			fmt.Fprintf(&b, " @ %s:%s", s.File, sourceRangeText(s.StartLine, s.StartCol, s.EndLine, s.EndCol))
		}
		if s.Selection != nil {
			fmt.Fprintf(&b, " selection=%s", sourceRangeText(s.Selection.StartLine, s.Selection.StartCol, s.Selection.EndLine, s.Selection.EndCol))
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "SCOPE direction=%s depth=%d external=%t max_nodes=%d max_edges=%d\n", r.Scope.Direction, r.Scope.Depth, r.Scope.IncludeExternal, r.Scope.MaxNodes, r.Scope.MaxEdges)
	fmt.Fprintf(&b, "EVIDENCE backend=%s", r.Project.Backend)
	if r.Project.BackendVersion != "" {
		fmt.Fprintf(&b, "@%s", r.Project.BackendVersion)
	}
	b.WriteByte('\n')
	fmt.Fprintf(&b, "STATE upstream=%s downstream=%s reads=%s writes=%s\n", statusText(r.Sections.Upstream), statusText(r.Sections.Downstream), statusText(r.Sections.Reads), statusText(r.Sections.Writes))
	renderEdges := func(label string, edges []outputEdge) {
		lines := make([]string, 0, len(edges))
		for _, e := range edges {
			var line strings.Builder
			fmt.Fprintf(&line, "%s %s -> %s", label, e.From, e.To)
			for _, site := range e.CallSites {
				fmt.Fprintf(&line, " @ %s:%s", site.File, sourceRangeText(site.StartLine, site.StartCol, site.EndLine, site.EndCol))
			}
			fmt.Fprintf(&line, " %s", edgeEvidenceText(e))
			if e.Cycle {
				line.WriteString(" cycle=true")
			}
			lines = append(lines, line.String())
		}
		writeCountedLines(&b, lines)
	}
	renderEdges("UP", r.Upstream)
	renderEdges("DOWN", r.Downstream)
	if r.Output.TargetSource != nil {
		fmt.Fprintf(&b, "SOURCE_COVERAGE %s\n", targetSourceText(r))
	}
	for _, ex := range r.Excerpts {
		fmt.Fprintf(&b, "SOURCE %s:%d-%d\n", ex.File, ex.StartLine, ex.EndLine)
		for i, line := range ex.Lines {
			fmt.Fprintf(&b, "%d|%s\n", ex.StartLine+i, line)
		}
	}
	if len(r.Reads) > 0 {
		b.WriteString("READS ")
		b.WriteString(compactAccesses(r.Reads, false))
		b.WriteByte('\n')
	}
	if len(r.Writes) > 0 {
		b.WriteString("WRITES ")
		b.WriteString(compactAccesses(r.Writes, false))
		b.WriteByte('\n')
	}
	for _, w := range r.Warnings {
		fmt.Fprintf(&b, "WARN %s\n", w)
	}
	for _, l := range r.Limitations {
		fmt.Fprintf(&b, "LIMIT %s\n", l)
	}
	fmt.Fprintf(&b, "OUTPUT verbosity=%s source=%s truncated=%t max_bytes=%d\n", r.Output.Verbosity, r.Output.Source, r.Output.Truncated, r.Output.MaxBytes)
	if r.Output.TruncationReason != "" {
		fmt.Fprintf(&b, "OMITTED %s\n", r.Output.TruncationReason)
	}
	if r.Output.ExcerptsOmitted+r.Output.EdgesOmitted+r.Output.ReadsOmitted+r.Output.WritesOmitted > 0 {
		fmt.Fprintf(&b, "OMISSION_COUNTS excerpts=%d edges=%d reads=%d writes=%d\n", r.Output.ExcerptsOmitted, r.Output.EdgesOmitted, r.Output.ReadsOmitted, r.Output.WritesOmitted)
	}
	return b.String()
}

func renderNormalizedMarkdown(r outputReport) string {
	var b strings.Builder
	b.WriteString("# Code Laser Report\n\n")
	fmt.Fprintf(&b, "- Schema: `%d`\n- Root: `%s`\n- Input: `%s:%d`\n- Target: `%s`\n\n", r.SchemaVersion, r.Project.Root, r.Input.File, r.Input.Line, r.Target)
	writeReportContract(&b, "- ")
	b.WriteByte('\n')
	b.WriteString("## Symbols\n\n")
	for _, s := range r.Symbols {
		fmt.Fprintf(&b, "- `%s` %s `%s:%s`", s.ID, strings.TrimSpace(s.Name+" "+s.Detail), s.File, sourceRangeText(s.StartLine, s.StartCol, s.EndLine, s.EndCol))
		if s.Selection != nil {
			fmt.Fprintf(&b, " selection=%s", sourceRangeText(s.Selection.StartLine, s.Selection.StartCol, s.Selection.EndLine, s.Selection.EndCol))
		}
		b.WriteByte('\n')
	}
	b.WriteString("\n## Analysis\n\n")
	fmt.Fprintf(&b, "- Scope: `%s`, depth `%d`, external `%t`, max_nodes `%d`, max_edges `%d`\n- Backend: `%s`\n- Upstream: `%s`\n- Downstream: `%s`\n- Reads: `%s`\n- Writes: `%s`\n", r.Scope.Direction, r.Scope.Depth, r.Scope.IncludeExternal, r.Scope.MaxNodes, r.Scope.MaxEdges, r.Project.Backend, statusText(r.Sections.Upstream), statusText(r.Sections.Downstream), statusText(r.Sections.Reads), statusText(r.Sections.Writes))
	render := func(title string, edges []outputEdge) {
		if len(edges) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n## %s\n\n", title)
		lines := make([]string, 0, len(edges))
		for _, e := range edges {
			var line strings.Builder
			fmt.Fprintf(&line, "- `%s -> %s`", e.From, e.To)
			for i, site := range e.CallSites {
				if i == 0 {
					line.WriteString(" at ")
				} else {
					line.WriteString(", ")
				}
				fmt.Fprintf(&line, "`%s:%s`", site.File, sourceRangeText(site.StartLine, site.StartCol, site.EndLine, site.EndCol))
			}
			fmt.Fprintf(&line, " (%s)", edgeEvidenceText(e))
			if e.Cycle {
				line.WriteString(" cycle=true")
			}
			lines = append(lines, line.String())
		}
		writeCountedLines(&b, lines)
	}
	render("Upstream", r.Upstream)
	render("Downstream", r.Downstream)
	if r.Output.TargetSource != nil {
		fmt.Fprintf(&b, "\nSource coverage: %s\n", targetSourceText(r))
	}
	if len(r.Reads) > 0 {
		b.WriteString("\n## Reads\n\n")
		for _, a := range r.Reads {
			fmt.Fprintf(&b, "- `%s` at `%s:%d` (%s)\n", a.Name, a.File, a.Line, a.Kind)
		}
	}
	if len(r.Writes) > 0 {
		b.WriteString("\n## Writes\n\n")
		for _, a := range r.Writes {
			fmt.Fprintf(&b, "- `%s` at `%s:%d` (%s)\n", a.Name, a.File, a.Line, a.Kind)
		}
	}
	for _, ex := range r.Excerpts {
		fmt.Fprintf(&b, "\n## Source `%s:%d-%d`\n\n```text\n", ex.File, ex.StartLine, ex.EndLine)
		for i, line := range ex.Lines {
			fmt.Fprintf(&b, "%d| %s\n", ex.StartLine+i, line)
		}
		b.WriteString("```\n")
	}
	if len(r.Limitations) > 0 {
		b.WriteString("\n## Limitations\n\n")
		for _, l := range r.Limitations {
			fmt.Fprintf(&b, "- %s\n", l)
		}
	}
	if len(r.Warnings) > 0 {
		b.WriteString("\n## Warnings\n\n")
		for _, w := range r.Warnings {
			fmt.Fprintf(&b, "- %s\n", w)
		}
	}
	if r.Output.Truncated {
		fmt.Fprintf(&b, "\nOutput truncated: %s\n", r.Output.TruncationReason)
	}
	if r.Output.ExcerptsOmitted+r.Output.EdgesOmitted+r.Output.ReadsOmitted+r.Output.WritesOmitted > 0 {
		fmt.Fprintf(&b, "\nOmitted: %d excerpt(s), %d edge(s), %d read(s), %d write(s).\n", r.Output.ExcerptsOmitted, r.Output.EdgesOmitted, r.Output.ReadsOmitted, r.Output.WritesOmitted)
	}
	return b.String()
}

func writeReportContract(b *strings.Builder, prefix string) {
	for _, line := range []string{
		"IDs are report-local; relative paths resolve from Root. Positions are 1-based Unicode scalars; position-range ends are exclusive; excerpt line ranges are inclusive.",
		"Arrows are static caller -> callee relationships, not execution order, frequency, or guaranteed execution. Evidence names provenance; relationships are not independently verified.",
		"Nx counts consecutive identical rendered lines only. sites_collected counts retained entries, not unique locations or runtime calls; sites_shown counts displayed entries.",
		"Empty ok means no relationships returned within scope, not proof of no runtime calls. Other states and output omissions do not establish absence.",
	} {
		fmt.Fprintln(b, prefix+line)
	}
}

func sourceRangeText(startLine, startCol, endLine, endCol int) string {
	start := fmt.Sprint(startLine)
	if startCol > 0 {
		start += fmt.Sprintf(":%d", startCol)
	}
	if endLine > startLine || (endLine == startLine && endCol > startCol) {
		start += fmt.Sprintf("-%d", endLine)
		if endCol > 0 {
			start += fmt.Sprintf(":%d", endCol)
		}
	}
	return start
}

func edgeEvidenceText(e outputEdge) string {
	s := e.CallSiteEvidence
	text := fmt.Sprintf("sites_shown=%d sites_collected=%d evidence=%s sites=%s validation=%s", e.CallSitesShown, e.CallSitesCollected, e.Evidence, s.State, s.Validation)
	if s.Reason != "" {
		text += " reason=" + s.Reason
	}
	if s.Rejected > 0 {
		text += fmt.Sprintf(" sites_rejected=%d", s.Rejected)
	}
	if s.Unreadable > 0 {
		text += fmt.Sprintf(" sites_unreadable=%d", s.Unreadable)
	}
	return text
}

func targetSourceText(r outputReport) string {
	c := r.Output.TargetSource
	target := r.Symbols[0]
	ranges := make([]string, 0, len(c.ShownRanges))
	for _, span := range c.ShownRanges {
		ranges = append(ranges, sourceRangeText(span.StartLine, 0, span.EndLine, 0))
	}
	shown := strings.Join(ranges, ",")
	if shown == "" {
		shown = "none"
	}
	endLine := lastDeclarationLine(target.StartLine, target.EndLine, target.EndCol)
	text := fmt.Sprintf("symbol=%s declaration=%d-%d shown=%s lines_shown=%d lines_omitted=%d", r.Target, target.StartLine, endLine, shown, c.LinesShown, c.LinesOmitted)
	if c.Reason != "" {
		text += " reason=" + c.Reason
	}
	return text
}

func graphSectionStatus(s SectionStatus, displayed, omitted int) SectionStatus {
	if omitted > 0 {
		s.Reason = appendReason(s.Reason, fmt.Sprintf("%d returned relationships omitted from output", omitted))
	} else if s.State == SectionOK && displayed == 0 {
		s.Reason = appendReason(s.Reason, "no relationships returned within scope")
	}
	return s
}

func appendReason(existing, reason string) string {
	if existing == "" {
		return reason
	}
	return existing + "; " + reason
}

func statusText(s SectionStatus) string {
	state := s.State
	if state == "" {
		state = SectionNotRequested
	}
	detail := s.Evidence
	if s.Reason != "" {
		if detail != "" {
			detail += ", "
		}
		detail += s.Reason
	}
	if detail != "" {
		return fmt.Sprintf("%s(%s)", state, detail)
	}
	return string(state)
}

func effectiveSourceMode(cfg Config) SourceMode {
	if cfg.Source != SourceAuto && cfg.Source != "" {
		return cfg.Source
	}
	switch cfg.Verbosity {
	case VerbosityBrief:
		return SourceNone
	case VerbosityFull:
		return SourceNeighbors
	default:
		return SourceTarget
	}
}

func reportHasRequestedFailure(r Report) bool {
	for _, s := range []SectionStatus{r.Sections.Upstream, r.Sections.Downstream, r.Sections.Reads, r.Sections.Writes} {
		if s.State == SectionFailed || s.State == SectionPartial || s.State == SectionUnsupported {
			return true
		}
	}
	return false
}
