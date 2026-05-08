package laser

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

func Render(r Report, format Format) (string, error) {
	switch format {
	case FormatJSON:
		b, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			return "", err
		}
		return string(b), nil
	case FormatMarkdown:
		return renderMarkdown(r), nil
	case FormatCompact:
		return renderCompact(r), nil
	default:
		return "", fmt.Errorf("unsupported output format: %s", format)
	}
}

func renderMarkdown(r Report) string {
	var b strings.Builder
	showAbsPath := filepath.IsAbs(r.Input.File)
	b.WriteString("# Code Laser Report\n\n")
	b.WriteString("## Input\n\n")
	b.WriteString(fmt.Sprintf("- File: `%s`\n", pathForDisplay(r.Input.File, showAbsPath)))
	b.WriteString(fmt.Sprintf("- Line: `%d`\n\n", r.Input.Line))

	b.WriteString("## Project\n\n")
	if r.Project.Name != "" {
		b.WriteString(fmt.Sprintf("- Name: `%s`\n", r.Project.Name))
	}
	b.WriteString(fmt.Sprintf("- Root: `%s`\n", pathForDisplay(r.Project.Root, showAbsPath)))
	b.WriteString(fmt.Sprintf("- Language: `%s`\n", r.Project.Language))
	b.WriteString(fmt.Sprintf("- Backend: `%s`\n\n", r.Project.Backend))

	b.WriteString("## Status\n\n")
	b.WriteString(fmt.Sprintf("- Mode: `%s`\n", r.Status.Mode))
	b.WriteString(fmt.Sprintf("- Confidence: `%s`\n", r.Status.Confidence))
	b.WriteString(fmt.Sprintf("- Complete: `%t`\n", r.Status.Complete))
	if r.Status.Reason != "" {
		b.WriteString(fmt.Sprintf("- Reason: `%s`\n", r.Status.Reason))
	}
	b.WriteString("\n")

	b.WriteString("## Target\n\n")
	b.WriteString(fmt.Sprintf("- Symbol: `%s`\n", withDetail(r.Target)))
	b.WriteString(fmt.Sprintf("- Location: `%s`\n\n", shortLocation(r.Target, true, showAbsPath)))

	if len(r.Upstream) > 0 {
		b.WriteString("## Upstream Callers\n\n")
		renderEdgeTree(&b, r.Target, r.Upstream, true, showAbsPath)
		b.WriteString("\n")
	}

	if len(r.Downstream) > 0 {
		b.WriteString("## Downstream Calls\n\n")
		renderEdgeTree(&b, r.Target, r.Downstream, false, showAbsPath)
		b.WriteString("\n")
	}

	if len(r.Reads) > 0 {
		b.WriteString("## Reads\n\n")
		renderVariableAccesses(&b, r.Reads, showAbsPath)
		b.WriteString("\n")
	}

	if len(r.Writes) > 0 {
		b.WriteString("## Writes\n\n")
		renderVariableAccesses(&b, r.Writes, showAbsPath)
		b.WriteString("\n")
	}

	if len(r.Warnings) > 0 {
		b.WriteString("## Warnings\n\n")
		for _, w := range r.Warnings {
			b.WriteString(fmt.Sprintf("- %s\n", w))
		}
		b.WriteString("\n")
	}

	if len(r.Limitations) > 0 {
		b.WriteString("## Limitations\n\n")
		for _, l := range r.Limitations {
			b.WriteString(fmt.Sprintf("- %s\n", l))
		}
	}

	return b.String()
}

func renderCompact(r Report) string {
	var b strings.Builder
	showAbsPath := filepath.IsAbs(r.Input.File)
	b.WriteString(fmt.Sprintf("TARGET %s %s\n", withDetail(r.Target), shortLocation(r.Target, false, showAbsPath)))
	if r.Project.Name != "" {
		b.WriteString(fmt.Sprintf("PROJECT %s ", r.Project.Name))
	} else {
		b.WriteString("PROJECT ")
	}
	b.WriteString(fmt.Sprintf("root=%s lang=%s backend=%s\n", pathForDisplay(r.Project.Root, showAbsPath), r.Project.Language, r.Project.Backend))
	b.WriteString(fmt.Sprintf("STATUS mode=%s confidence=%s complete=%t", r.Status.Mode, r.Status.Confidence, r.Status.Complete))
	if r.Status.Reason != "" {
		b.WriteString(fmt.Sprintf(" reason=%q", r.Status.Reason))
	}
	b.WriteString("\n")
	if len(r.Upstream) > 0 {
		b.WriteString("UP ")
		b.WriteString(compactEdges(r.Upstream, true, showAbsPath))
		b.WriteString("\n")
	}
	if len(r.Downstream) > 0 {
		b.WriteString("DOWN ")
		b.WriteString(compactEdges(r.Downstream, false, showAbsPath))
		b.WriteString("\n")
	}
	if len(r.Reads) > 0 {
		b.WriteString("READS ")
		b.WriteString(compactAccesses(r.Reads, showAbsPath))
		b.WriteString("\n")
	}
	if len(r.Writes) > 0 {
		b.WriteString("WRITES ")
		b.WriteString(compactAccesses(r.Writes, showAbsPath))
		b.WriteString("\n")
	}
	if len(r.Warnings) > 0 {
		b.WriteString("WARN ")
		b.WriteString(strings.Join(r.Warnings, "; "))
		b.WriteString("\n")
	}
	if len(r.Limitations) > 0 {
		b.WriteString("LIMIT ")
		b.WriteString(strings.Join(r.Limitations, "; "))
		b.WriteString("\n")
	}
	return b.String()
}

func withDetail(s Symbol) string {
	if s.Detail == "" {
		return s.Name
	}
	return s.Name + " " + s.Detail
}

func renderEdgeTree(b *strings.Builder, root Symbol, edges []Edge, upstream bool, showAbsPath bool) {
	adj := buildAdjacency(edges, upstream)
	seen := map[string]struct{}{}
	renderTreeNode(b, root, adj, 0, nil, seen, showAbsPath)
}

func renderTreeNode(b *strings.Builder, sym Symbol, adj map[string][]treeEdge, depth int, incoming *Edge, seen map[string]struct{}, showAbsPath bool) {
	indent := strings.Repeat("  ", depth)
	prefix := "-"
	if depth > 0 {
		prefix = "-"
	}

	b.WriteString(indent)
	b.WriteString(prefix)
	b.WriteString(" `")
	b.WriteString(shortSymbol(sym, showAbsPath))
	b.WriteString("`")
	if incoming != nil && incoming.CallSiteFile != "" && incoming.CallSiteLine > 0 {
		b.WriteString(fmt.Sprintf(" (call site: `%s:%d`)", pathForDisplay(incoming.CallSiteFile, showAbsPath), incoming.CallSiteLine))
	}
	if incoming != nil && incoming.Cycle {
		b.WriteString(" [cycle detected]")
	}
	b.WriteString("\n")

	if incoming != nil && incoming.Cycle {
		return
	}

	key := symbolRenderKey(sym)
	if _, ok := seen[key]; ok {
		if depth > 0 {
			return
		}
	}
	nextSeen := cloneStringSet(seen)
	nextSeen[key] = struct{}{}

	for _, child := range adj[key] {
		if _, ok := nextSeen[symbolRenderKey(child.Symbol)]; ok {
			cycleEdge := child.Edge
			cycleEdge.Cycle = true
			renderTreeNode(b, child.Symbol, adj, depth+1, &cycleEdge, nextSeen, showAbsPath)
			continue
		}
		edge := child.Edge
		renderTreeNode(b, child.Symbol, adj, depth+1, &edge, nextSeen, showAbsPath)
	}
}

type treeEdge struct {
	Symbol Symbol
	Edge   Edge
}

func buildAdjacency(edges []Edge, upstream bool) map[string][]treeEdge {
	adj := map[string][]treeEdge{}
	seen := map[string]struct{}{}
	for _, e := range edges {
		parent := e.From
		child := e.To
		if upstream {
			parent = e.To
			child = e.From
		}
		key := edgeRenderKey(parent, child, e)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		parentKey := symbolRenderKey(parent)
		adj[parentKey] = append(adj[parentKey], treeEdge{Symbol: child, Edge: e})
	}
	for k := range adj {
		sort.SliceStable(adj[k], func(i, j int) bool {
			a := adj[k][i].Edge
			b := adj[k][j].Edge
			if a.CallSiteLine != b.CallSiteLine {
				return a.CallSiteLine < b.CallSiteLine
			}
			ai := shortSymbol(adj[k][i].Symbol, false)
			aj := shortSymbol(adj[k][j].Symbol, false)
			return ai < aj
		})
	}
	return adj
}

func shortSymbol(s Symbol, showAbsPath bool) string {
	return strings.TrimSpace(fmt.Sprintf("%s %s", s.Name, shortLocation(s, false, showAbsPath)))
}

func shortLocation(s Symbol, includeEnd bool, showAbsPath bool) string {
	if includeEnd && s.EndLine > 0 && s.EndLine != s.StartLine {
		return fmt.Sprintf("%s:%d-%d", pathForDisplay(s.File, showAbsPath), s.StartLine, s.EndLine)
	}
	return fmt.Sprintf("%s:%d", pathForDisplay(s.File, showAbsPath), s.StartLine)
}

func shortPath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	base := filepath.Base(p)
	if base == "." || base == "/" {
		return p
	}
	return base
}

func pathForDisplay(p string, showAbsPath bool) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if showAbsPath {
		return p
	}
	if filepath.IsAbs(p) {
		return compactPath(p)
	}
	return shortPath(p)
}

func symbolRenderKey(s Symbol) string {
	return fmt.Sprintf("%s|%s|%d", s.Name, s.File, s.StartLine)
}

func edgeRenderKey(from, to Symbol, e Edge) string {
	return fmt.Sprintf("%s->%s|%s:%d", symbolRenderKey(from), symbolRenderKey(to), e.CallSiteFile, e.CallSiteLine)
}

func cloneStringSet(in map[string]struct{}) map[string]struct{} {
	out := make(map[string]struct{}, len(in))
	for k := range in {
		out[k] = struct{}{}
	}
	return out
}

func renderVariableAccesses(b *strings.Builder, accesses []VariableAccess, showAbsPath bool) {
	grouped := map[string][]VariableAccess{}
	var functions []string
	seenFunctions := map[string]struct{}{}
	for _, access := range accesses {
		fn := access.Function
		if fn == "" {
			fn = "unknown"
		}
		if _, ok := seenFunctions[fn]; !ok {
			seenFunctions[fn] = struct{}{}
			functions = append(functions, fn)
		}
		grouped[fn] = append(grouped[fn], access)
	}
	sort.Strings(functions)
	for _, fn := range functions {
		b.WriteString(fmt.Sprintf("- `%s`\n", fn))
		sort.SliceStable(grouped[fn], func(i, j int) bool {
			if grouped[fn][i].Line != grouped[fn][j].Line {
				return grouped[fn][i].Line < grouped[fn][j].Line
			}
			return grouped[fn][i].Name < grouped[fn][j].Name
		})
		for _, access := range grouped[fn] {
			b.WriteString(fmt.Sprintf("  - `%s` `%s:%d`", access.Name, pathForDisplay(access.File, showAbsPath), access.Line))
			if access.Kind != "" {
				b.WriteString(fmt.Sprintf(" [%s]", access.Kind))
			}
			b.WriteString("\n")
		}
	}
}

func compactEdges(edges []Edge, upstream bool, showAbsPath bool) string {
	seen := map[string]struct{}{}
	parts := make([]string, 0, len(edges))
	for _, e := range edges {
		from := e.From
		to := e.To
		if upstream {
			from = e.From
			to = e.To
		}
		item := fmt.Sprintf("%s -> %s", compactSymbol(from, showAbsPath), compactSymbol(to, showAbsPath))
		if e.CallSiteFile != "" && e.CallSiteLine > 0 {
			item += fmt.Sprintf(" @ %s:%d", pathForDisplay(e.CallSiteFile, showAbsPath), e.CallSiteLine)
		}
		if e.Cycle {
			item += " [cycle]"
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		parts = append(parts, item)
	}
	return strings.Join(parts, "; ")
}

func compactSymbol(s Symbol, showAbsPath bool) string {
	return fmt.Sprintf("%s %s", s.Name, shortLocation(s, false, showAbsPath))
}

func compactAccesses(accesses []VariableAccess, showAbsPath bool) string {
	parts := make([]string, 0, len(accesses))
	seen := map[string]struct{}{}
	for _, access := range accesses {
		item := fmt.Sprintf("%s %s:%d", access.Name, pathForDisplay(access.File, showAbsPath), access.Line)
		if access.Kind != "" {
			item += fmt.Sprintf(" [%s]", access.Kind)
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		parts = append(parts, item)
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

func compactPath(p string) string {
	const max = 56
	p = strings.ReplaceAll(p, "\\", "/")
	parts := strings.Split(strings.Trim(p, "/"), "/")
	if strings.HasPrefix(p, "/") {
		if len(parts) >= 4 {
			return ".../" + strings.Join(parts[len(parts)-4:], "/")
		}
		if len(parts) >= 2 {
			return ".../" + strings.Join(parts[len(parts)-2:], "/")
		}
	}
	if len(p) <= max {
		return p
	}
	if len(parts) >= 4 {
		return ".../" + strings.Join(parts[len(parts)-4:], "/")
	}
	if len(parts) >= 2 {
		return ".../" + strings.Join(parts[len(parts)-2:], "/")
	}
	return "..." + p[len(p)-max+3:]
}
