package laser

import (
	"fmt"
	"strings"
)

func renderNormalizedStacktrace(r outputReport) string {
	var b strings.Builder
	b.WriteString("STATIC CALL TRACE (not a runtime stack trace)\n")
	fmt.Fprintf(&b, "ROOT %q\nINPUT %s:%d\n", r.Project.Root, r.Input.File, r.Input.Line)
	writeReportContract(&b, "NOTE ")
	b.WriteString("NOTE Indentation follows caller relationships; via identifies the parent. A symbol's children expand once.\n")
	fmt.Fprintf(&b, "SCOPE direction=%s depth=%d external=%t max_nodes=%d max_edges=%d\n", r.Scope.Direction, r.Scope.Depth, r.Scope.IncludeExternal, r.Scope.MaxNodes, r.Scope.MaxEdges)
	fmt.Fprintf(&b, "BACKEND %s", r.Project.Backend)
	if r.Project.BackendVersion != "" {
		fmt.Fprintf(&b, "@%s", r.Project.BackendVersion)
	}
	b.WriteByte('\n')
	fmt.Fprintf(&b, "STATE upstream=%s downstream=%s reads=%s writes=%s\n", statusText(r.Sections.Upstream), statusText(r.Sections.Downstream), statusText(r.Sections.Reads), statusText(r.Sections.Writes))

	symbols := make(map[string]outputSymbol, len(r.Symbols))
	for _, symbol := range r.Symbols {
		symbols[symbol.ID] = symbol
	}
	root := symbols[r.Target]
	fmt.Fprintf(&b, "at %s (%s) [symbol=%s target]\n", stackName(root), stackSymbolLocation(root), r.Target)
	writeStackSection(&b, "UPSTREAM (callers)", r.Target, symbols, r.Upstream, true)
	writeStackSection(&b, "DOWNSTREAM (callees)", r.Target, symbols, r.Downstream, false)

	if r.Output.TargetSource != nil {
		fmt.Fprintf(&b, "SOURCE_COVERAGE %s\n", targetSourceText(r))
	}
	for _, ex := range r.Excerpts {
		fmt.Fprintf(&b, "SOURCE %s:%d-%d\n", ex.File, ex.StartLine, ex.EndLine)
		for i, line := range ex.Lines {
			fmt.Fprintf(&b, "%d|%s\n", ex.StartLine+i, line)
		}
	}
	for _, access := range r.Reads {
		fmt.Fprintf(&b, "READ %s @ %s:%d (%s)\n", access.Name, access.File, access.Line, access.Kind)
	}
	for _, access := range r.Writes {
		fmt.Fprintf(&b, "WRITE %s @ %s:%d (%s)\n", access.Name, access.File, access.Line, access.Kind)
	}
	for _, warning := range r.Warnings {
		fmt.Fprintf(&b, "WARN %s\n", warning)
	}
	for _, limitation := range r.Limitations {
		fmt.Fprintf(&b, "LIMIT %s\n", limitation)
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

func writeStackSection(b *strings.Builder, title, target string, symbols map[string]outputSymbol, edges []outputEdge, upstream bool) {
	fmt.Fprintf(b, "  %s\n", title)
	adjacent := make(map[string][]int)
	for i, edge := range edges {
		parent := edge.From
		if upstream {
			parent = edge.To
		}
		adjacent[parent] = append(adjacent[parent], i)
	}
	emitted := make([]bool, len(edges))
	expanded := make(map[string]bool)
	var walk func(string, int)
	walk = func(parent string, depth int) {
		if expanded[parent] {
			return
		}
		expanded[parent] = true
		indices := adjacent[parent]
		for j := 0; j < len(indices); {
			i := indices[j]
			if emitted[i] {
				j++
				continue
			}
			child := edges[i].To
			if upstream {
				child = edges[i].From
			}
			line := stackEdgeLine(edges[i], symbols[child], parent, depth+1, upstream)
			run := []string{line}
			emitted[i] = true
			j++
			for j < len(indices) && !emitted[indices[j]] {
				next := edges[indices[j]]
				nextChild := next.To
				if upstream {
					nextChild = next.From
				}
				if stackEdgeLine(next, symbols[nextChild], parent, depth+1, upstream) != line {
					break
				}
				emitted[indices[j]] = true
				run = append(run, line)
				j++
			}
			writeCountedLines(b, run)
			walk(child, depth+1)
		}
	}
	walk(target, 1)
	var unlinked []string
	for i, edge := range edges {
		if emitted[i] {
			continue
		}
		parent, child := edge.From, edge.To
		if upstream {
			parent, child = edge.To, edge.From
		}
		unlinked = append(unlinked, stackEdgeLine(edge, symbols[child], parent, 3, upstream))
	}
	if len(unlinked) > 0 {
		b.WriteString("    UNLINKED (parent absent from returned paths)\n")
		writeCountedLines(b, unlinked)
	}
}

func stackEdgeLine(edge outputEdge, symbol outputSymbol, parent string, depth int, upstream bool) string {
	location := stackSymbolLocation(symbol)
	locationKind := "declaration"
	if upstream && len(edge.CallSites) > 0 {
		site := edge.CallSites[0]
		location = fmt.Sprintf("%s:%s", site.File, sourceRangeText(site.StartLine, site.StartCol, site.EndLine, site.EndCol))
		locationKind = "callsite"
	}
	var line strings.Builder
	fmt.Fprintf(&line, "%sat %s (%s) [symbol=%s via=%s edge=%s->%s location=%s %s", strings.Repeat("  ", depth), stackName(symbol), location, symbol.ID, parent, edge.From, edge.To, locationKind, edgeEvidenceText(edge))
	if upstream {
		fmt.Fprintf(&line, " declaration=%s", stackSymbolLocation(symbol))
	}
	for _, site := range edge.CallSites {
		fmt.Fprintf(&line, " callsite=%s:%s", site.File, sourceRangeText(site.StartLine, site.StartCol, site.EndLine, site.EndCol))
	}
	if edge.Cycle {
		line.WriteString(" cycle=true")
	}
	line.WriteByte(']')
	return line.String()
}

func stackName(symbol outputSymbol) string {
	name := strings.TrimSpace(symbol.Name + " " + symbol.Detail)
	if name == "" {
		return "<unresolved>"
	}
	return name
}

func stackSymbolLocation(symbol outputSymbol) string {
	if symbol.File == "" {
		return "unknown"
	}
	line, column := symbol.StartLine, symbol.StartCol
	if symbol.Selection != nil {
		line, column = symbol.Selection.StartLine, symbol.Selection.StartCol
	}
	return fmt.Sprintf("%s:%s", symbol.File, sourceRangeText(line, column, 0, 0))
}
