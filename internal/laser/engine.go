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
	"unicode/utf16"
)

func Execute(cfg Config) (Report, error) {
	cfg = normalizeConfig(cfg)
	startedAt := time.Now()
	operationCtx, operationCancel := context.WithDeadline(context.Background(), startedAt.Add(cfg.Timeout))
	defer operationCancel()
	var report Report
	report.SchemaVersion = 1
	report.Tool = "code-laser"
	report.Version = version
	report.GeneratedAt = time.Now().UTC()
	if cfg.NoLimitations {
		report.Limitations = []string{"static analysis may omit dynamic dispatch, reflection, and runtime-configured calls"}
	} else {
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
	root := cfg.Root
	if root == "" {
		root, err = DetectProjectRoot(loc.AbsFile)
		if err != nil {
			return report, err
		}
	} else {
		root, err = filepath.Abs(root)
		if err != nil {
			return report, fmt.Errorf("Error: failed to resolve --root: %v", err)
		}
		if rel, relErr := filepath.Rel(root, loc.AbsFile); relErr != nil || strings.HasPrefix(rel, "..") {
			return report, fmt.Errorf("Error: input file is outside --root %s", root)
		}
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
	report.Scope = ScopeInfo{Direction: cfg.Direction, Depth: cfg.Depth, IncludeExternal: cfg.IncludeExternal, MaxNodes: cfg.MaxNodes, MaxEdges: cfg.MaxEdges}
	report.Output = OutputInfo{Verbosity: cfg.Verbosity, Source: effectiveSourceMode(cfg), MaxBytes: cfg.MaxBytes}
	report.Sections.Upstream = SectionStatus{State: SectionNotRequested}
	report.Sections.Downstream = SectionStatus{State: SectionNotRequested}
	report.Sections.Reads = SectionStatus{State: SectionNotRequested}
	report.Sections.Writes = SectionStatus{State: SectionNotRequested}
	if cfg.Direction == DirectionBoth || cfg.Direction == DirectionUpstream {
		report.Sections.Upstream = SectionStatus{State: SectionFailed, Evidence: "lsp", Reason: "not completed"}
	}
	if cfg.Direction == DirectionBoth || cfg.Direction == DirectionDownstream {
		report.Sections.Downstream = SectionStatus{State: SectionFailed, Evidence: "lsp", Reason: "not completed"}
	}
	if cfg.IncludeReads {
		report.Sections.Reads = SectionStatus{State: SectionFailed, Evidence: "lexical_heuristic", Reason: "not completed"}
	}
	if cfg.IncludeWrites {
		report.Sections.Writes = SectionStatus{State: SectionFailed, Evidence: "lexical_heuristic", Reason: "not completed"}
	}
	report.Stats.Depth = cfg.Depth
	report.Stats.MaxNodes = cfg.MaxNodes
	report.Stats.MaxEdges = cfg.MaxEdges
	if cfg.Timeout > 0 {
		cfg.InitTimeout = minDuration(cfg.InitTimeout, cfg.Timeout)
		cfg.IndexTimeout = minDuration(cfg.IndexTimeout, cfg.Timeout)
		cfg.TraversalTimeout = minDuration(cfg.TraversalTimeout, cfg.Timeout)
	}
	sweepJDTLSWorkspaces(cfg)

	attempts := 1
	if backend == "jdtls" {
		attempts = 3
	}
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if cfg.Timeout > 0 {
			remaining := cfg.Timeout - time.Since(startedAt)
			if remaining <= 0 {
				return report, fmt.Errorf("Error: analysis timeout after %s", cfg.Timeout)
			}
			cfg.InitTimeout = minDuration(cfg.InitTimeout, remaining)
			cfg.IndexTimeout = minDuration(cfg.IndexTimeout, remaining)
			cfg.TraversalTimeout = minDuration(cfg.TraversalTimeout, remaining)
			cfg.RequestTimeout = minDuration(cfg.RequestTimeout, remaining)
		}
		attemptStart := time.Now()
		if attempt > 1 {
			report.Warnings = append(report.Warnings, fmt.Sprintf("Retrying %s after language server exit (attempt %d/%d)", backend, attempt, attempts))
			select {
			case <-time.After(time.Duration(attempt) * time.Second):
			case <-operationCtx.Done():
				return report, fmt.Errorf("Error: analysis timeout after %s", cfg.Timeout)
			}
		}
		if err := executeWithLSP(operationCtx, cfg, &report, loc, root, lang, backend); err != nil {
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

func normalizeConfig(cfg Config) Config {
	if cfg.Direction == "" {
		cfg.Direction = DirectionBoth
	}
	if cfg.Depth == 0 {
		cfg.Depth = 2
	}
	if cfg.MaxNodes == 0 {
		cfg.MaxNodes = 100
	}
	if cfg.MaxEdges == 0 {
		cfg.MaxEdges = 200
	}
	if cfg.MaxBytes == 0 {
		cfg.MaxBytes = 16000
	}
	if cfg.MaxSourceLines == 0 {
		cfg.MaxSourceLines = 60
	}
	if cfg.Format == "" {
		cfg.Format = FormatCompact
	}
	if cfg.Verbosity == "" {
		cfg.Verbosity = VerbosityNormal
	}
	if cfg.Source == "" {
		cfg.Source = SourceAuto
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 60 * time.Second
	}
	if cfg.InitTimeout == 0 {
		cfg.InitTimeout = 15 * time.Second
	}
	if cfg.IndexTimeout == 0 {
		cfg.IndexTimeout = 120 * time.Second
	}
	if cfg.RequestTimeout == 0 {
		cfg.RequestTimeout = 30 * time.Second
	}
	if cfg.TraversalTimeout == 0 {
		cfg.TraversalTimeout = 60 * time.Second
	}
	if cfg.LockWait == 0 {
		cfg.LockWait = 30 * time.Second
	}
	return cfg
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
	report.Sections.Upstream = fallbackSection(cfg.Direction == DirectionBoth || cfg.Direction == DirectionUpstream, cause)
	report.Sections.Downstream = fallbackSection(cfg.Direction == DirectionBoth || cfg.Direction == DirectionDownstream, cause)
	if cfg.ShowAbsPath && !filepath.IsAbs(report.Target.File) {
		report.Target.File = filepath.ToSlash(filepath.Join(root, filepath.FromSlash(report.Target.File)))
	}
	report.Warnings = append(report.Warnings, fmt.Sprintf("LSP call hierarchy unavailable: %s", compactError(cause)))
	report.Warnings = append(report.Warnings, "Showing source-only target and variable analysis.")
	if strings.Contains(strings.ToLower(report.Project.Backend), "jdtls") {
		report.Limitations = append(report.Limitations, "jdtls call hierarchy unavailable in this run; using source fallback")
		if tail := stderrTailFromError(cause, 20); tail != "" {
			report.Limitations = append(report.Limitations, fmt.Sprintf("jdtls stderr (last 20 lines): %s", strings.ReplaceAll(tail, "\n", " | ")))
		}
	}
	if (cfg.IncludeReads || cfg.IncludeWrites) && supportsVariableAnalysis(lang) {
		reads, writes, err := AnalyzeVariables(root, target, lang, cfg.IncludeReads, cfg.IncludeWrites)
		if err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("Variable analysis unavailable: %v", err))
			if cfg.IncludeReads {
				report.Sections.Reads = SectionStatus{State: SectionFailed, Evidence: "lexical_heuristic", Reason: compactError(err)}
			}
			if cfg.IncludeWrites {
				report.Sections.Writes = SectionStatus{State: SectionFailed, Evidence: "lexical_heuristic", Reason: compactError(err)}
			}
		} else {
			report.Reads = reads
			report.Writes = writes
			if cfg.IncludeReads {
				report.Sections.Reads = SectionStatus{State: SectionOK, Evidence: "lexical_heuristic"}
			}
			if cfg.IncludeWrites {
				report.Sections.Writes = SectionStatus{State: SectionOK, Evidence: "lexical_heuristic"}
			}
		}
	} else if cfg.IncludeReads || cfg.IncludeWrites {
		if cfg.IncludeReads {
			report.Sections.Reads = SectionStatus{State: SectionUnsupported, Reason: "variable analysis is not implemented for " + lang}
		}
		if cfg.IncludeWrites {
			report.Sections.Writes = SectionStatus{State: SectionUnsupported, Reason: "variable analysis is not implemented for " + lang}
		}
	}
	addSourceExcerpts(report, cfg, root)
	return nil
}

func executeWithLSP(operationCtx context.Context, cfg Config, report *Report, loc SourceLocation, root, lang, backend string) error {
	initCtx, initCancel := context.WithTimeout(operationCtx, cfg.InitTimeout)
	defer initCancel()

	spawnStart := time.Now()
	lsp, err := newLSPClient(operationCtx, initCtx, backend, root, cfg)
	if err != nil {
		return err
	}
	defer lsp.close()
	if lsp.debug != nil {
		lsp.debug.logf("phase=spawn_and_initialize duration_ms=%d", time.Since(spawnStart).Milliseconds())
	}

	uri := pathToURI(loc.AbsFile)
	indexCtx, indexCancel := context.WithTimeout(operationCtx, cfg.IndexTimeout)
	defer indexCancel()
	indexStart := time.Now()
	if backend == "jdtls" {
		if err := lsp.waitReady(indexCtx, backend); err != nil {
			if errors.Is(err, errIndexTimeout) {
				return errIndexTimeout
			}
			return err
		}
	}
	didOpenStart := time.Now()
	if err := lsp.didOpen(uri, lspLanguageID(lang, loc.AbsFile), loc.AbsFile); err != nil {
		report.Warnings = append(report.Warnings, fmt.Sprintf("Failed to open document in language server: %v", err))
	}
	if backend == "jdtls" {
		if err := lsp.waitDocumentReady(indexCtx); err != nil {
			return err
		}
	}
	if lsp.debug != nil {
		lsp.debug.logf("phase=didOpen duration_ms=%d", time.Since(didOpenStart).Milliseconds())
	}
	if backend != "jdtls" {
		if err := lsp.waitReady(indexCtx, backend); err != nil {
			if errors.Is(err, errIndexTimeout) {
				return errIndexTimeout
			}
			return err
		}
	}
	if lsp.debug != nil {
		lsp.debug.logf("phase=index_wait duration_ms=%d", time.Since(indexStart).Milliseconds())
	}

	traversalCtx, traversalCancel := context.WithTimeout(operationCtx, cfg.TraversalTimeout)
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
	report.Project.BackendVersion = lsp.serverVersion
	if (cfg.IncludeReads || cfg.IncludeWrites) && supportsVariableAnalysis(lang) {
		reads, writes, err := AnalyzeVariables(root, target, lang, cfg.IncludeReads, cfg.IncludeWrites)
		if err != nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf("Variable analysis unavailable: %v", err))
			if cfg.IncludeReads {
				report.Sections.Reads = SectionStatus{State: SectionFailed, Evidence: "lexical_heuristic", Reason: compactError(err)}
			}
			if cfg.IncludeWrites {
				report.Sections.Writes = SectionStatus{State: SectionFailed, Evidence: "lexical_heuristic", Reason: compactError(err)}
			}
		} else {
			report.Reads = reads
			report.Writes = writes
			if cfg.IncludeReads {
				report.Sections.Reads = SectionStatus{State: SectionOK, Evidence: "lexical_heuristic"}
			}
			if cfg.IncludeWrites {
				report.Sections.Writes = SectionStatus{State: SectionOK, Evidence: "lexical_heuristic"}
			}
		}
	} else if cfg.IncludeReads || cfg.IncludeWrites {
		if cfg.IncludeReads {
			report.Sections.Reads = SectionStatus{State: SectionUnsupported, Reason: "variable analysis is not implemented for " + lang}
		}
		if cfg.IncludeWrites {
			report.Sections.Writes = SectionStatus{State: SectionUnsupported, Reason: "variable analysis is not implemented for " + lang}
		}
	}

	budget := newTraversalBudget(targetItem, cfg.MaxNodes, cfg.MaxEdges)

	if cfg.Direction == DirectionBoth || cfg.Direction == DirectionDownstream {
		dfsStart := time.Now()
		down, hitLimit, invalidSites, err := walkDownstream(traversalCtx, lsp, root, targetItem, cfg.Depth, budget, cfg.IncludeExternal, cfg.RequestTimeout, cfg.ShowAbsPath)
		if err != nil {
			report.Downstream = down
			report.Status.Complete = false
			report.Status.Reason = compactError(err)
			report.Sections.Downstream = SectionStatus{State: SectionPartial, Evidence: "lsp", Reason: compactError(err)}
			report.Warnings = append(report.Warnings, fmt.Sprintf("Downstream traversal stopped: %v", err))
		} else {
			report.Sections.Downstream = SectionStatus{State: SectionOK, Evidence: "lsp"}
			if len(down) > 0 {
				report.Sections.Downstream.Reason = fmt.Sprintf("bounded at depth %d", cfg.Depth)
			}
		}
		if lsp.debug != nil {
			lsp.debug.logf("phase=dfs_downstream duration_ms=%d edges=%d", time.Since(dfsStart).Milliseconds(), len(down))
		}
		report.Downstream = down
		if hitLimit != limitNone {
			reason := traversalLimitReason(hitLimit, cfg)
			report.Warnings = appendUnique(report.Warnings, "Output truncated. "+reason)
			report.Status.Complete = false
			report.Status.Reason = reason
			markSectionPartial(&report.Sections.Downstream, reason)
		}
		if invalidSites > 0 {
			reason := fmt.Sprintf("omitted %d callsite ranges (invalid or unreadable source)", invalidSites)
			report.Warnings = append(report.Warnings, "Downstream evidence partial: "+reason)
			report.Status.Complete = false
			markSectionPartial(&report.Sections.Downstream, reason)
		}
	}

	if cfg.Direction == DirectionBoth || cfg.Direction == DirectionUpstream {
		dfsStart := time.Now()
		up, hitLimit, invalidSites, err := walkUpstream(traversalCtx, lsp, root, targetItem, cfg.Depth, budget, cfg.IncludeExternal, cfg.RequestTimeout, cfg.ShowAbsPath)
		if err != nil {
			report.Upstream = up
			report.Status.Complete = false
			report.Status.Reason = compactError(err)
			report.Sections.Upstream = SectionStatus{State: SectionPartial, Evidence: "lsp", Reason: compactError(err)}
			report.Warnings = append(report.Warnings, fmt.Sprintf("Upstream traversal stopped: %v", err))
		} else {
			report.Sections.Upstream = SectionStatus{State: SectionOK, Evidence: "lsp"}
			if len(up) > 0 {
				report.Sections.Upstream.Reason = fmt.Sprintf("bounded at depth %d", cfg.Depth)
			}
		}
		if lsp.debug != nil {
			lsp.debug.logf("phase=dfs_upstream duration_ms=%d edges=%d", time.Since(dfsStart).Milliseconds(), len(up))
		}
		report.Upstream = up
		if hitLimit != limitNone {
			reason := traversalLimitReason(hitLimit, cfg)
			report.Warnings = appendUnique(report.Warnings, "Output truncated. "+reason)
			report.Status.Complete = false
			report.Status.Reason = reason
			markSectionPartial(&report.Sections.Upstream, reason)
		}
		if invalidSites > 0 {
			reason := fmt.Sprintf("omitted %d callsite ranges (invalid or unreadable source)", invalidSites)
			report.Warnings = append(report.Warnings, "Upstream evidence partial: "+reason)
			report.Status.Complete = false
			markSectionPartial(&report.Sections.Upstream, reason)
		}
	}

	report.Stats.NodesVisited = len(budget.nodes)
	report.Stats.EdgesEmitted = len(report.Upstream) + len(report.Downstream)
	addSourceExcerpts(report, cfg, root)
	return nil
}

func markSectionPartial(s *SectionStatus, reason string) {
	s.State = SectionPartial
	s.Reason = appendReason(s.Reason, reason)
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}
func supportsVariableAnalysis(lang string) bool { return lang == "go" || lang == "java" }
func fallbackSection(requested bool, cause error) SectionStatus {
	if !requested {
		return SectionStatus{State: SectionNotRequested}
	}
	return SectionStatus{State: SectionFailed, Evidence: "source_fallback", Reason: compactError(cause)}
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

func lspLanguageID(language, file string) string {
	ext := strings.ToLower(filepath.Ext(file))
	switch language {
	case "go":
		return "go"
	case "java":
		return "java"
	case "typescript":
		if ext == ".tsx" {
			return "typescriptreact"
		}
		return "typescript"
	case "javascript":
		if ext == ".jsx" {
			return "javascriptreact"
		}
		return "javascript"
	case "csharp":
		return "csharp"
	case "python":
		return "python"
	case "rust":
		return "rust"
	default:
		return language
	}
}

func prepareCallHierarchyWithFallback(ctx context.Context, c *lspClient, uri, absFile string, line1 int, root string, preferInternal bool, reqTimeout time.Duration) ([]lspCallHierarchyItem, error) {
	line0 := line1 - 1
	docCtx, docCancel := context.WithTimeout(ctx, reqTimeout)
	docSymbols, docErr := c.documentSymbols(docCtx, uri)
	docCancel()
	if docErr != nil {
		return nil, fmt.Errorf("unresolved target: enclosing declaration lookup failed: %v", docErr)
	}
	enclosing, ok := findEnclosingDocumentSymbol(docSymbols, line0)
	if !ok {
		lang, _, _ := DetectLanguage(absFile)
		if lang == "java" {
			sourceSymbol, sourceErr := FindEnclosingSourceSymbol(root, SourceLocation{AbsFile: absFile, Line1: line1}, lang)
			if sourceErr == nil {
				name := sourceSymbol.Name
				if open := strings.IndexByte(name, '('); open >= 0 {
					name = name[:open]
				}
				for _, char0 := range candidateCharacters(absFile, sourceSymbol.StartLine) {
					prepareCtx, prepareCancel := context.WithTimeout(ctx, reqTimeout)
					items, err := c.prepareCallHierarchy(prepareCtx, uri, sourceSymbol.StartLine-1, char0)
					prepareCancel()
					if err != nil {
						continue
					}
					for _, item := range items {
						if uriToPath(item.URI) == uriToPath(uri) && item.Name == name && item.SelectionRange.Start.Line == sourceSymbol.StartLine-1 {
							return []lspCallHierarchyItem{item}, nil
						}
					}
				}
			}
		}
		return nil, fmt.Errorf("unresolved target: no callable declaration encloses %s:%d", absFile, line1)
	}
	prepareCtx, prepareCancel := context.WithTimeout(ctx, reqTimeout)
	items, err := c.prepareCallHierarchy(prepareCtx, uri, enclosing.SelectionRange.Start.Line, enclosing.SelectionRange.Start.Character)
	prepareCancel()
	if err != nil {
		return nil, fmt.Errorf("unresolved target: call hierarchy preparation failed: %v", err)
	}
	for _, item := range items {
		if uriToPath(item.URI) != uriToPath(uri) {
			continue
		}
		if item.SelectionRange.Start == enclosing.SelectionRange.Start && callableBaseName(item.Name) == callableBaseName(enclosing.Name) {
			return []lspCallHierarchyItem{item}, nil
		}
	}
	return nil, fmt.Errorf("unresolved target: language server did not return the verified enclosing declaration %q", enclosing.Name)
}

func callableBaseName(name string) string {
	if open := strings.IndexByte(name, '('); open >= 0 {
		return strings.TrimSpace(name[:open])
	}
	return strings.TrimSpace(name)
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

	utf16Col := 0
	for _, r := range text {
		if !unicode.IsSpace(r) {
			add(utf16Col, &out)
			break
		}
		utf16Col += utf16.RuneLen(r)
	}
	utf16Col = 0
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			add(utf16Col, &out)
		}
		utf16Col += utf16.RuneLen(r)
	}
	return out
}

func documentSymbolsWhenReady(ctx context.Context, c *lspClient, uri string) ([]lspDocumentSymbol, error) {
	for {
		items, err := c.documentSymbols(ctx, uri)
		if err != nil || len(items) > 0 {
			return items, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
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
				if isCallableSymbolKind(s.Kind) && span < bestSpan {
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

func isCallableSymbolKind(kind int) bool {
	return kind == 6 || kind == 9 || kind == 12
}

func pickBestItem(items []lspCallHierarchyItem, targetLine0 int) lspCallHierarchyItem {
	for _, it := range items {
		if it.Range.Start.Line <= targetLine0 && it.Range.End.Line >= targetLine0 {
			return it
		}
	}
	return items[0]
}

type traversalBudget struct {
	nodes    map[string]struct{}
	maxNodes int
	edges    int
	maxEdges int
}

type traversalLimit string

const (
	limitNone  traversalLimit = ""
	limitNodes traversalLimit = "nodes"
	limitEdges traversalLimit = "edges"
)

func traversalLimitReason(limit traversalLimit, cfg Config) string {
	if limit == limitEdges {
		return fmt.Sprintf("max edges reached: %d", cfg.MaxEdges)
	}
	return fmt.Sprintf("max nodes reached: %d", cfg.MaxNodes)
}

func appendUnique(items []string, item string) []string {
	for _, existing := range items {
		if existing == item {
			return items
		}
	}
	return append(items, item)
}

func newTraversalBudget(start lspCallHierarchyItem, maxNodes, maxEdges int) *traversalBudget {
	return &traversalBudget{nodes: map[string]struct{}{symbolKey(start): {}}, maxNodes: maxNodes, maxEdges: maxEdges}
}

func (b *traversalBudget) admit(key string) (bool, bool, traversalLimit) {
	if b.edges >= b.maxEdges {
		return false, false, limitEdges
	}
	_, exists := b.nodes[key]
	if !exists && len(b.nodes) >= b.maxNodes {
		return false, false, limitNodes
	}
	if !exists {
		b.nodes[key] = struct{}{}
	}
	b.edges++
	return true, !exists, limitNone
}

func walkDownstream(ctx context.Context, c *lspClient, root string, start lspCallHierarchyItem, depth int, budget *traversalBudget, includeExternal bool, reqTimeout time.Duration, showAbsPath bool) ([]Edge, traversalLimit, int, error) {
	var out []Edge
	hitLimit := limitNone
	invalidSites := 0
	type queued struct {
		item  lspCallHierarchyItem
		depth int
		path  map[string]struct{}
	}
	startKey := symbolKey(start)
	queue := []queued{{item: start, path: map[string]struct{}{startKey: {}}}}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current.depth >= depth {
			continue
		}
		select {
		case <-ctx.Done():
			return out, hitLimit, invalidSites, ctx.Err()
		default:
		}

		reqCtx, cancel := context.WithTimeout(ctx, reqTimeout)
		calls, err := c.outgoing(reqCtx, current.item)
		cancel()
		if err != nil {
			return out, hitLimit, invalidSites, err
		}
		sort.Slice(calls, func(i, j int) bool {
			iInternal, jInternal := isInternalURI(calls[i].To.URI, root), isInternalURI(calls[j].To.URI, root)
			if iInternal != jInternal {
				return iInternal
			}
			return edgeSortKeyOut(calls[i]) < edgeSortKeyOut(calls[j])
		})

		for _, call := range calls {
			internal := isInternalURI(call.To.URI, root)
			if !internal && !includeExternal {
				continue
			}
			toKey := symbolKey(call.To)
			admitted, isNew, rejectedBy := budget.admit(toKey)
			if !admitted {
				if hitLimit == limitNone || rejectedBy == limitEdges {
					hitLimit = rejectedBy
				}
				continue
			}
			from := toSymbol(current.item, root, showAbsPath)
			to := toSymbol(call.To, root, showAbsPath)
			edge := Edge{From: from, To: to, Confidence: "lsp"}
			edge.CallSites, edge.CallSiteEvidence = validCallSites(root, from.File, call.FromRanges)
			invalidSites += edge.CallSiteEvidence.Rejected + edge.CallSiteEvidence.Unreadable
			if len(edge.CallSites) > 0 {
				edge.CallSiteFile = from.File
				edge.CallSiteLine = edge.CallSites[0].StartLine
			}
			if _, ok := current.path[toKey]; ok {
				edge.Cycle = true
				out = append(out, edge)
				continue
			}
			out = append(out, edge)
			if _, seen := current.path[toKey]; seen {
				continue
			}
			if !isNew {
				continue
			}
			nextPath := cloneSet(current.path)
			nextPath[toKey] = struct{}{}
			queue = append(queue, queued{item: call.To, depth: current.depth + 1, path: nextPath})
		}
	}
	return out, hitLimit, invalidSites, nil
}

func walkUpstream(ctx context.Context, c *lspClient, root string, start lspCallHierarchyItem, depth int, budget *traversalBudget, includeExternal bool, reqTimeout time.Duration, showAbsPath bool) ([]Edge, traversalLimit, int, error) {
	var out []Edge
	hitLimit := limitNone
	invalidSites := 0
	type queued struct {
		item  lspCallHierarchyItem
		depth int
		path  map[string]struct{}
	}
	startKey := symbolKey(start)
	queue := []queued{{item: start, path: map[string]struct{}{startKey: {}}}}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current.depth >= depth {
			continue
		}
		select {
		case <-ctx.Done():
			return out, hitLimit, invalidSites, ctx.Err()
		default:
		}

		reqCtx, cancel := context.WithTimeout(ctx, reqTimeout)
		calls, err := c.incoming(reqCtx, current.item)
		cancel()
		if err != nil {
			return out, hitLimit, invalidSites, err
		}
		sort.Slice(calls, func(i, j int) bool {
			iInternal, jInternal := isInternalURI(calls[i].From.URI, root), isInternalURI(calls[j].From.URI, root)
			if iInternal != jInternal {
				return iInternal
			}
			return edgeSortKeyIn(calls[i]) < edgeSortKeyIn(calls[j])
		})

		for _, call := range calls {
			internal := isInternalURI(call.From.URI, root)
			if !internal && !includeExternal {
				continue
			}
			fromKey := symbolKey(call.From)
			admitted, isNew, rejectedBy := budget.admit(fromKey)
			if !admitted {
				if hitLimit == limitNone || rejectedBy == limitEdges {
					hitLimit = rejectedBy
				}
				continue
			}
			from := toSymbol(call.From, root, showAbsPath)
			to := toSymbol(current.item, root, showAbsPath)
			edge := Edge{From: from, To: to, Confidence: "lsp"}
			edge.CallSites, edge.CallSiteEvidence = validCallSites(root, from.File, call.FromRanges)
			invalidSites += edge.CallSiteEvidence.Rejected + edge.CallSiteEvidence.Unreadable
			if len(edge.CallSites) > 0 {
				edge.CallSiteFile = from.File
				edge.CallSiteLine = edge.CallSites[0].StartLine
			}
			if _, ok := current.path[fromKey]; ok {
				edge.Cycle = true
				out = append(out, edge)
				continue
			}
			out = append(out, edge)
			if _, seen := current.path[fromKey]; seen {
				continue
			}
			if !isNew {
				continue
			}
			nextPath := cloneSet(current.path)
			nextPath[fromKey] = struct{}{}
			queue = append(queue, queued{item: call.From, depth: current.depth + 1, path: nextPath})
		}
	}
	return out, hitLimit, invalidSites, nil
}

func validCallSites(root, file string, ranges []lspRange) ([]CallSite, CallSiteEvidence) {
	evidence := CallSiteEvidence{State: "unavailable", Validation: "not_checked"}
	if len(ranges) == 0 {
		evidence.Reason = "backend_empty"
		return nil, evidence
	}
	path := file
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, filepath.FromSlash(file))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		evidence.Reason = "source_unreadable"
		evidence.Unreadable = len(ranges)
		return nil, evidence
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	out := make([]CallSite, 0, len(ranges))
	evidence.Validation = "range_bounds_checked"
	for _, r := range ranges {
		startCol, startOK := checkedScalarColumn(lines, r.Start)
		endCol, endOK := checkedScalarColumn(lines, r.End)
		if !startOK || !endOK || r.End.Line < r.Start.Line || (r.Start.Line == r.End.Line && r.End.Character < r.Start.Character) {
			evidence.Rejected++
			continue
		}
		out = append(out, CallSite{
			File:      file,
			StartLine: r.Start.Line + 1,
			StartCol:  startCol,
			EndLine:   r.End.Line + 1,
			EndCol:    endCol,
		})
	}
	if len(out) > 0 {
		evidence.State = "available"
	}
	if evidence.Rejected > 0 {
		evidence.Reason = "invalid_ranges"
		if len(out) > 0 {
			evidence.State = "partial"
		}
	}
	return out, evidence
}

func checkedScalarColumn(lines []string, pos lspPosition) (int, bool) {
	if pos.Line < 0 || pos.Line >= len(lines) || pos.Character < 0 {
		return 0, false
	}
	units, column := 0, 1
	for _, r := range lines[pos.Line] {
		if units == pos.Character {
			return column, true
		}
		units += utf16.RuneLen(r)
		column++
	}
	if units == pos.Character {
		return column, true
	}
	return 0, false
}

func scalarColumn(root, file string, line0, utf16Col int) int {
	path := file
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, filepath.FromSlash(file))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return utf16Col + 1
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if line0 < 0 || line0 >= len(lines) {
		return utf16Col + 1
	}
	return scalarColumnInLine(lines[line0], utf16Col)
}

func scalarColumnInLine(line string, utf16Col int) int {
	units, scalars := 0, 0
	for _, r := range line {
		if units >= utf16Col {
			break
		}
		units += utf16.RuneLen(r)
		scalars++
	}
	return scalars + 1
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
	var lines []string
	if data, err := os.ReadFile(p); err == nil {
		lines = strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	}
	startCol, _ := checkedScalarColumn(lines, item.Range.Start)
	endCol, _ := checkedScalarColumn(lines, item.Range.End)
	selectionStartCol, _ := checkedScalarColumn(lines, item.SelectionRange.Start)
	selectionEndCol, _ := checkedScalarColumn(lines, item.SelectionRange.End)
	return Symbol{
		Name:      item.Name,
		Detail:    strings.TrimSpace(item.Detail),
		File:      file,
		StartLine: item.Range.Start.Line + 1,
		StartCol:  startCol,
		EndLine:   item.Range.End.Line + 1,
		EndCol:    endCol,
		Selection: &SourceRange{StartLine: item.SelectionRange.Start.Line + 1, StartCol: selectionStartCol, EndLine: item.SelectionRange.End.Line + 1, EndCol: selectionEndCol},
		identity:  symbolKey(item),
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
	dsyms, err := documentSymbolsWhenReady(reqCtx, c, uri)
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
