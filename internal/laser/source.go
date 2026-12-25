package laser

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func addSourceExcerpts(report *Report, cfg Config, root string) {
	mode := effectiveSourceMode(cfg)
	if mode == SourceNone {
		return
	}
	reason := "max_source_lines"
	defer func() {
		updateTargetSourceCoverage(report, reason)
		if report.Output.TargetSource.LinesOmitted > 0 && reason == "max_source_lines" {
			report.Output.Truncated = true
			report.Output.TruncationReason = appendReason(report.Output.TruncationReason, fmt.Sprintf("max source lines reached: %d", cfg.MaxSourceLines))
		}
	}()
	if cfg.MaxSourceLines == 0 {
		return
	}
	remaining := cfg.MaxSourceLines
	appendRange := func(file string, start, end int, symbolID string) {
		if remaining <= 0 || file == "" {
			return
		}
		path := file
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, filepath.FromSlash(file))
		}
		before, err := os.Stat(path)
		if err != nil || before.IsDir() {
			if symbolID == "s0" {
				reason = "source_unreadable"
			}
			return
		}
		data, err := os.ReadFile(path)
		if err != nil {
			if symbolID == "s0" {
				reason = "source_unreadable"
			}
			return
		}
		after, err := os.Stat(path)
		if err != nil || before.ModTime() != after.ModTime() || before.Size() != after.Size() {
			if symbolID == "s0" {
				reason = "source_changed"
			}
			report.Warnings = append(report.Warnings, "Source changed during analysis; excerpts may be stale. Rerun the command.")
			return
		}
		lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
		if start < 1 {
			start = 1
		}
		if end < start {
			end = start
		}
		if end > len(lines) {
			if symbolID == "s0" {
				reason = "range_out_of_bounds"
			}
			end = len(lines)
		}
		if end-start+1 > remaining {
			end = start + remaining - 1
			if end > len(lines) {
				end = len(lines)
			}
		}
		if start > len(lines) || end < start {
			return
		}
		report.Excerpts = append(report.Excerpts, SourceExcerpt{SymbolID: symbolID, File: file, StartLine: start, EndLine: end, Lines: append([]string(nil), lines[start-1:end]...)})
		remaining -= end - start + 1
	}
	targetStart := report.Target.StartLine
	targetEnd := lastDeclarationLine(targetStart, report.Target.EndLine, report.Target.EndCol)
	queryLine := report.Input.Line
	if queryLine > targetStart+remaining-1 && queryLine <= targetEnd && targetEnd-targetStart+1 > remaining {
		// Preserve the declaration, then spend the remaining budget around the query.
		appendRange(report.Target.File, targetStart, targetStart, "s0")
		if remaining > 0 && queryLine != targetStart {
			start := queryLine - remaining/2
			if start <= targetStart {
				start = targetStart + 1
			}
			end := start + remaining - 1
			if end > targetEnd {
				end = targetEnd
				start = end - remaining + 1
				if start <= targetStart {
					start = targetStart + 1
				}
			}
			appendRange(report.Target.File, start, end, "s0")
		}
	} else {
		appendRange(report.Target.File, targetStart, targetEnd, "s0")
	}
	if mode != SourceNeighbors || remaining <= 0 {
		return
	}
	seen := map[string]struct{}{report.Target.File + ":" + sourceLineText(report.Target.StartLine): {}}
	for _, edges := range [][]Edge{report.Upstream, report.Downstream} {
		for _, edge := range edges {
			sites := edge.CallSites
			if len(sites) == 0 && edge.CallSiteFile != "" {
				sites = []CallSite{{File: edge.CallSiteFile, StartLine: edge.CallSiteLine}}
			}
			for _, site := range sites {
				key := site.File + ":" + sourceLineText(site.StartLine)
				if _, ok := seen[key]; ok {
					continue
				}
				seen[key] = struct{}{}
				appendRange(site.File, site.StartLine-1, site.StartLine+1, "")
				if remaining <= 0 {
					return
				}
			}
		}
	}
}

func updateTargetSourceCoverage(report *Report, reason string) {
	coverage := &SourceCoverage{ShownRanges: []LineRange{}}
	start := report.Target.StartLine
	end := lastDeclarationLine(start, report.Target.EndLine, report.Target.EndCol)
	for _, ex := range report.Excerpts {
		if ex.SymbolID != "s0" || ex.File != report.Target.File {
			continue
		}
		first, last := max(start, ex.StartLine), min(end, ex.EndLine)
		if first <= last {
			coverage.ShownRanges = append(coverage.ShownRanges, LineRange{StartLine: first, EndLine: last})
		}
	}
	sort.Slice(coverage.ShownRanges, func(i, j int) bool { return coverage.ShownRanges[i].StartLine < coverage.ShownRanges[j].StartLine })
	lastCounted := start - 1
	for _, span := range coverage.ShownRanges {
		first := max(span.StartLine, lastCounted+1)
		if first <= span.EndLine {
			coverage.LinesShown += span.EndLine - first + 1
			lastCounted = span.EndLine
		}
	}
	if start > 0 && end >= start {
		coverage.LinesOmitted = end - start + 1 - coverage.LinesShown
	}
	if coverage.LinesOmitted > 0 {
		coverage.Reason = reason
	}
	report.Output.TargetSource = coverage
}

func lastDeclarationLine(startLine, endLine, endCol int) int {
	if endCol == 1 && endLine > startLine {
		return endLine - 1
	}
	return endLine
}

func sourceLineText(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
