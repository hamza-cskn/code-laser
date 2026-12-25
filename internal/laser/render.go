package laser

import (
	"fmt"
	"sort"
	"strings"
)

func Render(r Report, format Format) (string, error) {
	return renderConfigured(r, format, VerbosityNormal)
}

func symbolRenderKey(s Symbol) string {
	if s.identity != "" {
		return s.identity
	}
	r := SourceRange{StartLine: s.StartLine, StartCol: s.StartCol, EndLine: s.EndLine, EndCol: s.EndCol}
	if s.Selection != nil {
		r = *s.Selection
	}
	return fmt.Sprintf("%q|%q|%d:%d-%d:%d|%q", s.Name, s.File, r.StartLine, r.StartCol, r.EndLine, r.EndCol, s.Detail)
}

func compactAccesses(accesses []VariableAccess, _ bool) string {
	parts := make([]string, 0, len(accesses))
	seen := map[string]struct{}{}
	for _, access := range accesses {
		item := fmt.Sprintf("%s %s:%d", access.Name, access.File, access.Line)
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
