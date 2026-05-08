package laser

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
)

func Execute(cfg Config) (Report, error) {
	var report Report
	report.Tool = "code-laser"
	report.Version = version
	report.GeneratedAt = time.Now().UTC()
	if !cfg.NoLimitations {
		report.Limitations = []string{
			"dynamic calls may be incomplete",
			"interface dispatch may be incomplete",
			"reflection is not analyzed",
			"runtime config is not evaluated",
		}
	}

	loc, err := ParseInput(cfg.Input)
	if err != nil {
		return report, err
	}
	root, err := DetectProjectRoot(loc.AbsFile)
	if err != nil {
		return report, err
	}
	lang, backend, err := DetectLanguage(loc.AbsFile)
	if err != nil {
		return report, err
	}

	rel, _ := filepath.Rel(root, loc.AbsFile)
	loc.RelFile = filepath.ToSlash(rel)

	if cfg.ShowAbsPath {
		report.Input.File = loc.AbsFile
	} else {
		report.Input.File = loc.RelFile
	}
	report.Input.Line = loc.Line1
	report.Project = ProjectInfo{Root: root, Language: lang, Backend: backend}
	if cfg.IncludeProjectName {
		report.Project.Name = filepath.Base(root)
	}
	report.Status = ReportStatus{
		Mode:       "pending",
		Backend:    backend,
		Confidence: "unknown",
		Complete:   false,
	}
	report.Stats.Depth = cfg.Depth
	report.Stats.MaxNodes = cfg.MaxNodes
	sweepJDTLSWorkspaces(cfg)

	attempts := 1
	if backend == "jdtls" {
		attempts = 3
	}
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		attemptStart := time.Now()
		if attempt > 1 {
			report.Warnings = append(report.Warnings, fmt.Sprintf("Retrying %s after language server exit (attempt %d/%d)", backend, attempt, attempts))
			time.Sleep(time.Duration(attempt) * time.Second)
		}
		if err := executeWithLSP(cfg, &report, loc, root, lang, backend); err != nil {
			lastErr = err
			debugPrint(cfg, "attempt=%d backend=%s status=error duration_ms=%d err=%v", attempt, backend, time.Since(attemptStart).Milliseconds(), err)
			if backend == "jdtls" && isTransientLSPExit(err) {
				if attempt == attempts {
					break
				}
				continue
			}
			return report, err
		}
		debugPrint(cfg, "attempt=%d backend=%s status=ok duration_ms=%d", attempt, backend, time.Since(attemptStart).Milliseconds())
		return report, nil
	}
	if cfg.NoFallback {
		return report, lastErr
	}
	if backend == "jdtls" && lastErr != nil {
		if err := executeWithSourceFallback(cfg, &report, loc, root, lang, lastErr); err == nil {
			return report, nil
		}
	}
	return report, lastErr
}

func executeWithSourceFallback(cfg Config, report *Report, loc SourceLocation, root, lang string, cause error) error {
	target, err := FindEnclosingSourceSymbol(root, loc, lang)
	if err != nil {
		return err
	}
	report.Target = target
	report.Status = ReportStatus{
		Mode:       "source_fallback",
		Backend:    report.Project.Backend,
		Confidence: "low",
		Complete:   false,
		Reason:     compactError(cause),
	}
	if cfg.ShowAbsPath && !filepath.IsAbs(report.Target.File) {
		report.Target.File = filepath.ToSlash(filepath.Join(root, filepath.FromSlash(report.Target.File)))
	}
	report.Warnings = append(report.Warnings, fmt.Sprintf("LSP call hierarchy unavailable: %s", compactError(cause)))
	report.Warnings = append(report.Warnings, "Showing source-only target and variable analysis.")
	if !cfg.NoLimitations && strings.Contains(strings.ToLower(report.Project.Backend), "jdtls") {
		report.Limitations = append(report.Limitations, "jdtls call hierarchy unavailable in this run; using source fallback")
		if tail := stderrTailFromError(cause, 20); tail != "" {
			report.Limitations = append(report.Limitations, fmt.Sprintf("jdtls stderr (last 20 lines): %s", strings.ReplaceAll(tail, "\n", " | ")))
		}
	}
	if cfg.IncludeReads || cfg.IncludeWrites {
		reads, writes, err := AnalyzeVariables(root, target, lang, cfg.IncludeReads, cfg.IncludeWrites)
		if err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("Variable analysis unavailable: %v", err))
		} else {
			report.Reads = reads
			report.Writes = writes
		}
	}
	return nil
}

func executeWithLSP(cfg Config, report *Report, loc SourceLocation, root, lang, backend string) error {
	initCtx, initCancel := context.WithTimeout(context.Background(), cfg.InitTimeout)
	defer initCancel()

	spawnStart := time.Now()
	lsp, err := newLSPClient(initCtx, backend, root, cfg)
	if err != nil {
		return err
	}
	defer lsp.close()
	if lsp.debug != nil {
		lsp.debug.logf("phase=spawn_and_initialize duration_ms=%d", time.Since(spawnStart).Milliseconds())
	}

	uri := pathToURI(loc.AbsFile)
	didOpenStart := time.Now()
	if err := lsp.didOpen(uri, lspLanguageID(lang), loc.AbsFile); err != nil {
		report.Warnings = append(report.Warnings, fmt.Sprintf("Failed to open document in language server: %v", err))
	}
	if lsp.debug != nil {
		lsp.debug.logf("phase=didOpen duration_ms=%d", time.Since(didOpenStart).Milliseconds())
	}
	indexCtx, indexCancel := context.WithTimeout(context.Background(), cfg.IndexTimeout)
	defer indexCancel()
	indexStart := time.Now()
	if err := lsp.waitReady(indexCtx, backend); err != nil {
		if errors.Is(err, errIndexTimeout) {
			return errIndexTimeout
		}
		return err
	}
	if lsp.debug != nil {
		lsp.debug.logf("phase=index_wait duration_ms=%d", time.Since(indexStart).Milliseconds())
	}

	traversalCtx, traversalCancel := context.WithTimeout(context.Background(), cfg.TraversalTimeout)
	defer traversalCancel()

	prepareStart := time.Now()
	items, err := prepareCallHierarchyWithFallback(traversalCtx, lsp, uri, loc.AbsFile, loc.Line1, root, !cfg.IncludeExternal, cfg.RequestTimeout)
	if err != nil {
		return err
	}
	if lsp.debug != nil {
		lsp.debug.logf("phase=prepareCallHierarchy duration_ms=%d", time.Since(prepareStart).Milliseconds())
	}
	if len(items) == 0 {
		return fmt.Errorf("No call hierarchy available at %s:%d.\n\nPossible reasons:\n  - line is not inside a function/method\n  - language server does not support call hierarchy\n  - project failed to load\n  - file has syntax errors", loc.RelFile, loc.Line1)
	}

	targetItem := pickBestItem(items, loc.Line1-1)
	if !cfg.IncludeExternal && !isInternalURI(targetItem.URI, root) {
		if local, ok := pickLocalItem(items, loc.Line1-1, root); ok {
			targetItem = local
		} else {
			if localFromIncoming, ok := resolveLocalIncomingAnchor(lsp, targetItem, root); ok {
				targetItem = localFromIncoming
			} else if localFromEnclosing, ok := resolveLocalEnclosingItem(traversalCtx, lsp, uri, loc.Line1-1, root, cfg.RequestTimeout); ok {
				targetItem = localFromEnclosing
			}
		}
	}
	target := toSymbol(targetItem, root, cfg.ShowAbsPath)
	report.Target = target
	report.Status = ReportStatus{
		Mode:       "lsp",
		Backend:    backend,
		Confidence: "high",
		Complete:   true,
	}
	if cfg.IncludeReads || cfg.IncludeWrites {
		reads, writes, err := AnalyzeVariables(root, target, lang, cfg.IncludeReads, cfg.IncludeWrites)
		if err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("Variable analysis unavailable: %v", err))
		} else {
			report.Reads = reads
			report.Writes = writes
		}
	}

	visitedCount := map[string]struct{}{}

	if cfg.Direction == DirectionBoth || cfg.Direction == DirectionDownstream {
		dfsStart := time.Now()
		down, hitMax, err := walkDownstream(traversalCtx, lsp, root, targetItem, cfg.Depth, cfg.MaxNodes, visitedCount, cfg.IncludeExternal, cfg.RequestTimeout, cfg.ShowAbsPath)
		if err != nil {
			return fmt.Errorf("Error: failed to resolve downstream calls: %v", err)
		}
		if lsp.debug != nil {
			lsp.debug.logf("phase=dfs_downstream duration_ms=%d edges=%d", time.Since(dfsStart).Milliseconds(), len(down))
		}
		report.Downstream = down
		if hitMax {
			report.Warnings = append(report.Warnings, fmt.Sprintf("Output truncated. max nodes reached: %d", cfg.MaxNodes))
			report.Status.Complete = false
			report.Status.Reason = fmt.Sprintf("max nodes reached: %d", cfg.MaxNodes)
		}
	}

	if cfg.Direction == DirectionBoth || cfg.Direction == DirectionUpstream {
		dfsStart := time.Now()
		up, hitMax, err := walkUpstream(traversalCtx, lsp, root, targetItem, cfg.Depth, cfg.MaxNodes, visitedCount, cfg.IncludeExternal, cfg.RequestTimeout, cfg.ShowAbsPath)
		if err != nil {
			return fmt.Errorf("Error: failed to resolve upstream callers: %v", err)
		}
		if lsp.debug != nil {
			lsp.debug.logf("phase=dfs_upstream duration_ms=%d edges=%d", time.Since(dfsStart).Milliseconds(), len(up))
		}
		report.Upstream = up
		if hitMax {
			report.Warnings = append(report.Warnings, fmt.Sprintf("Output truncated. max nodes reached: %d", cfg.MaxNodes))
			report.Status.Complete = false
			report.Status.Reason = fmt.Sprintf("max nodes reached: %d", cfg.MaxNodes)
		}
	}

	report.Stats.NodesVisited = len(visitedCount)
	return nil
}

func isTransientLSPExit(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	if errors.Is(err, errInitTimeout) || errors.Is(err, errIndexTimeout) {
		return true
	}
	return strings.Contains(msg, "broken pipe") || strings.Contains(msg, "EOF")
}

func compactError(err error) string {
	if err == nil {
		return "unknown error"
	}
	msg := err.Error()
	if idx := strings.Index(msg, "\n"); idx >= 0 {
		msg = msg[:idx]
	}
	return msg
}

func lspLanguageID(language string) string {
	switch language {
	case "go":
		return "go"
	case "java":
		return "java"
	case "typescript":
		return "typescript"
	case "javascript":
		return "javascript"
	case "rust":
		return "rust"
	default:
		return language
	}
}

func prepareCallHierarchyWithFallback(ctx context.Context, c *lspClient, uri, absFile string, line1 int, root string, preferInternal bool, reqTimeout time.Duration) ([]lspCallHierarchyItem, error) {
	line0 := line1 - 1
	candidates := candidateCharacters(absFile, line1)
	if len(candidates) == 0 {
		candidates = []int{0}
	}

	var lastErr error
	var externalFallback []lspCallHierarchyItem
	for _, char0 := range candidates {
		reqCtx, cancel := context.WithTimeout(ctx, reqTimeout)
		items, err := c.prepareCallHierarchy(reqCtx, uri, line0, char0)
		cancel()
		if err == nil && len(items) > 0 {
			if !preferInternal {
				return items, nil
			}
			if _, ok := pickLocalItem(items, line0, root); ok {
				return items, nil
			}
			if len(externalFallback) == 0 {
				externalFallback = items
			}
		}
		if err != nil {
			lastErr = err
		}
	}

	// Fallback: locate enclosing function-like symbol and query at its selection point.
	reqCtx, cancel := context.WithTimeout(ctx, reqTimeout)
	dsyms, err := c.documentSymbols(reqCtx, uri)
	cancel()
	if err == nil && len(dsyms) > 0 {
		if sym, ok := findEnclosingDocumentSymbol(dsyms, line0); ok {
			reqCtx, cancel := context.WithTimeout(ctx, reqTimeout)
			items, pErr := c.prepareCallHierarchy(reqCtx, uri, sym.SelectionRange.Start.Line, sym.SelectionRange.Start.Character)
			cancel()
			if pErr == nil && len(items) > 0 {
				if !preferInternal {
					return items, nil
				}
				if _, ok := pickLocalItem(items, line0, root); ok {
					return items, nil
				}
				if len(externalFallback) == 0 {
					externalFallback = items
				}
			}
			if pErr != nil {
				lastErr = pErr
			}
		}
	} else if err != nil {
		lastErr = err
	}

	if len(externalFallback) > 0 {
		return externalFallback, nil
	}

	if lastErr != nil {
		return nil, fmt.Errorf("Error: call hierarchy query failed: %v", lastErr)
	}
	return nil, nil
}

func candidateCharacters(path string, line1 int) []int {
	f, err := os.Open(path)
	if err != nil {
		return []int{0}
	}
	defer f.Close()

	s := bufio.NewScanner(f)
	cur := 0
	text := ""
	for s.Scan() {
		cur++
		if cur == line1 {
			text = s.Text()
			break
		}
	}
	if text == "" {
		return []int{0}
	}

	seen := map[int]struct{}{}
	add := func(v int, out *[]int) {
		if _, ok := seen[v]; ok {
			return
		}
		seen[v] = struct{}{}
		*out = append(*out, v)
	}

	out := make([]int, 0, 8)
	add(0, &out)

	for i, r := range text {
		if !unicode.IsSpace(r) {
			add(i, &out)
			break
		}
	}
	for i, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			add(i, &out)
		}
	}
	return out
}

func findEnclosingDocumentSymbol(syms []lspDocumentSymbol, line0 int) (lspDocumentSymbol, bool) {
	var best lspDocumentSymbol
	found := false
	bestSpan := int(^uint(0) >> 1)

	var walk func(items []lspDocumentSymbol)
	walk = func(items []lspDocumentSymbol) {
		for _, s := range items {
			if s.Range.Start.Line <= line0 && s.Range.End.Line >= line0 {
				span := s.Range.End.Line - s.Range.Start.Line
				if span < bestSpan {
					best = s
					bestSpan = span
					found = true
				}
				if len(s.Children) > 0 {
					walk(s.Children)
				}
			}
		}
	}
	walk(syms)
	return best, found
}

func pickBestItem(items []lspCallHierarchyItem, targetLine0 int) lspCallHierarchyItem {
	for _, it := range items {
		if it.Range.Start.Line <= targetLine0 && it.Range.End.Line >= targetLine0 {
			return it
		}
	}
	return items[0]
}

func walkDownstream(ctx context.Context, c *lspClient, root string, start lspCallHierarchyItem, depth, maxNodes int, globalVisited map[string]struct{}, includeExternal bool, reqTimeout time.Duration, showAbsPath bool) ([]Edge, bool, error) {
	var out []Edge
	hitMax := false

	var dfs func(item lspCallHierarchyItem, d int, path map[string]struct{}) error
	dfs = func(item lspCallHierarchyItem, d int, path map[string]struct{}) error {
		if d >= depth || len(globalVisited) >= maxNodes {
			if len(globalVisited) >= maxNodes {
				hitMax = true
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		reqCtx, cancel := context.WithTimeout(ctx, reqTimeout)
		calls, err := c.outgoing(reqCtx, item)
		cancel()
		if err != nil {
			return err
		}
		sort.Slice(calls, func(i, j int) bool { return edgeSortKeyOut(calls[i]) < edgeSortKeyOut(calls[j]) })

		for _, call := range calls {
			if !includeExternal && !isInternalURI(call.To.URI, root) {
				continue
			}
			toKey := symbolKey(call.To)
			from := toSymbol(item, root, showAbsPath)
			to := toSymbol(call.To, root, showAbsPath)
			edge := Edge{From: from, To: to, Confidence: "high"}
			if len(call.FromRanges) > 0 {
				edge.CallSiteFile = from.File
				edge.CallSiteLine = call.FromRanges[0].Start.Line + 1
			}
			if _, ok := path[toKey]; ok {
				edge.Cycle = true
				out = append(out, edge)
				continue
			}
			out = append(out, edge)

			if len(globalVisited) >= maxNodes {
				hitMax = true
				continue
			}
			globalVisited[toKey] = struct{}{}
			nextPath := cloneSet(path)
			nextPath[toKey] = struct{}{}
			if err := dfs(call.To, d+1, nextPath); err != nil {
				return err
			}
		}
		return nil
	}
	startKey := symbolKey(start)
	globalVisited[startKey] = struct{}{}
	err := dfs(start, 0, map[string]struct{}{startKey: {}})
	return out, hitMax, err
}

func walkUpstream(ctx context.Context, c *lspClient, root string, start lspCallHierarchyItem, depth, maxNodes int, globalVisited map[string]struct{}, includeExternal bool, reqTimeout time.Duration, showAbsPath bool) ([]Edge, bool, error) {
	var out []Edge
	hitMax := false

	var dfs func(item lspCallHierarchyItem, d int, path map[string]struct{}) error
	dfs = func(item lspCallHierarchyItem, d int, path map[string]struct{}) error {
		if d >= depth || len(globalVisited) >= maxNodes {
			if len(globalVisited) >= maxNodes {
				hitMax = true
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		reqCtx, cancel := context.WithTimeout(ctx, reqTimeout)
		calls, err := c.incoming(reqCtx, item)
		cancel()
		if err != nil {
			return err
		}
		sort.Slice(calls, func(i, j int) bool { return edgeSortKeyIn(calls[i]) < edgeSortKeyIn(calls[j]) })

		for _, call := range calls {
			if !includeExternal && !isInternalURI(call.From.URI, root) {
				continue
			}
			fromKey := symbolKey(call.From)
			from := toSymbol(call.From, root, showAbsPath)
			to := toSymbol(item, root, showAbsPath)
			edge := Edge{From: from, To: to, Confidence: "high"}
			if len(call.FromRanges) > 0 {
				edge.CallSiteFile = from.File
				edge.CallSiteLine = call.FromRanges[0].Start.Line + 1
			}
			if _, ok := path[fromKey]; ok {
				edge.Cycle = true
				out = append(out, edge)
				continue
			}
			out = append(out, edge)

			if len(globalVisited) >= maxNodes {
				hitMax = true
				continue
			}
			globalVisited[fromKey] = struct{}{}
			nextPath := cloneSet(path)
			nextPath[fromKey] = struct{}{}
			if err := dfs(call.From, d+1, nextPath); err != nil {
				return err
			}
		}
		return nil
	}

	startKey := symbolKey(start)
	globalVisited[startKey] = struct{}{}
	err := dfs(start, 0, map[string]struct{}{startKey: {}})
	return out, hitMax, err
}

func toSymbol(item lspCallHierarchyItem, root string, showAbsPath bool) Symbol {
	p := uriToPath(item.URI)
	file := p
	if !showAbsPath {
		rel, err := filepath.Rel(root, p)
		if err == nil && !strings.HasPrefix(rel, "..") {
			file = rel
		}
	}
	file = filepath.ToSlash(file)
	return Symbol{
		Name:      item.Name,
		Detail:    strings.TrimSpace(item.Detail),
		File:      file,
		StartLine: item.Range.Start.Line + 1,
		EndLine:   item.Range.End.Line + 1,
	}
}

func symbolKey(item lspCallHierarchyItem) string {
	return fmt.Sprintf("%s|%s|%d:%d-%d:%d", item.Name, item.URI, item.SelectionRange.Start.Line, item.SelectionRange.Start.Character, item.SelectionRange.End.Line, item.SelectionRange.End.Character)
}

func cloneSet(in map[string]struct{}) map[string]struct{} {
	out := make(map[string]struct{}, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func edgeSortKeyOut(c lspOutgoingCall) string {
	line := 999999
	if len(c.FromRanges) > 0 {
		line = c.FromRanges[0].Start.Line
	}
	return fmt.Sprintf("%06d|%s|%s", line, c.To.URI, c.To.Name)
}

func edgeSortKeyIn(c lspIncomingCall) string {
	line := 999999
	if len(c.FromRanges) > 0 {
		line = c.FromRanges[0].Start.Line
	}
	return fmt.Sprintf("%06d|%s|%s", line, c.From.URI, c.From.Name)
}

func pickLocalItem(items []lspCallHierarchyItem, targetLine0 int, root string) (lspCallHierarchyItem, bool) {
	for _, it := range items {
		if !isInternalURI(it.URI, root) {
			continue
		}
		if it.Range.Start.Line <= targetLine0 && it.Range.End.Line >= targetLine0 {
			return it, true
		}
	}
	for _, it := range items {
		if isInternalURI(it.URI, root) {
			return it, true
		}
	}
	return lspCallHierarchyItem{}, false
}

func resolveLocalEnclosingItem(ctx context.Context, c *lspClient, uri string, line0 int, root string, reqTimeout time.Duration) (lspCallHierarchyItem, bool) {
	reqCtx, cancel := context.WithTimeout(ctx, reqTimeout)
	dsyms, err := c.documentSymbols(reqCtx, uri)
	cancel()
	if err != nil || len(dsyms) == 0 {
		return lspCallHierarchyItem{}, false
	}
	sym, ok := findEnclosingDocumentSymbol(dsyms, line0)
	if !ok {
		return lspCallHierarchyItem{}, false
	}
	reqCtx, cancel = context.WithTimeout(ctx, reqTimeout)
	items, err := c.prepareCallHierarchy(reqCtx, uri, sym.SelectionRange.Start.Line, sym.SelectionRange.Start.Character)
	cancel()
	if err != nil || len(items) == 0 {
		return lspCallHierarchyItem{}, false
	}
	return pickLocalItem(items, line0, root)
}

func resolveLocalIncomingAnchor(c *lspClient, item lspCallHierarchyItem, root string) (lspCallHierarchyItem, bool) {
	reqCtx, cancel := context.WithTimeout(context.Background(), c.cfg.RequestTimeout)
	calls, err := c.incoming(reqCtx, item)
	cancel()
	if err != nil || len(calls) == 0 {
		return lspCallHierarchyItem{}, false
	}
	sort.Slice(calls, func(i, j int) bool { return edgeSortKeyIn(calls[i]) < edgeSortKeyIn(calls[j]) })
	for _, call := range calls {
		if isInternalURI(call.From.URI, root) {
			return call.From, true
		}
	}
	return lspCallHierarchyItem{}, false
}

func isInternalURI(uri, root string) bool {
	p := uriToPath(uri)
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	return rel != "." && !strings.HasPrefix(rel, "../") && rel != ".."
}
