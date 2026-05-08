package laser

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var javaMethodRE = regexp.MustCompile(`^\s*(?:(?:public|protected|private|static|final|abstract|synchronized|native|strictfp)\s+)*(?:<[^>]+>\s+)?([A-Za-z_$][\w$]*(?:<[^>]+>)?(?:\[\])?)\s+([A-Za-z_$][\w$]*)\s*\(([^)]*)\)\s*(?:throws\s+[^{]+)?\{?`)

func FindEnclosingSourceSymbol(root string, loc SourceLocation, language string) (Symbol, error) {
	switch language {
	case "java":
		return findEnclosingJavaMethod(root, loc)
	default:
		return Symbol{}, fmt.Errorf("source fallback unsupported for language %q", language)
	}
}

func findEnclosingJavaMethod(root string, loc SourceLocation) (Symbol, error) {
	data, err := os.ReadFile(loc.AbsFile)
	if err != nil {
		return Symbol{}, err
	}
	lines := strings.Split(string(data), "\n")
	targetLine := loc.Line1
	if targetLine < 1 || targetLine > len(lines) {
		return Symbol{}, fmt.Errorf("line %d outside file range", targetLine)
	}

	for start := targetLine; start >= 1; start-- {
		line := strings.TrimSpace(lines[start-1])
		if !looksLikeJavaMethod(line) {
			continue
		}
		match := javaMethodRE.FindStringSubmatch(line)
		if len(match) != 4 {
			continue
		}
		end := javaBlockEnd(lines, start)
		if end < targetLine {
			continue
		}
		rel, err := filepath.Rel(root, loc.AbsFile)
		if err != nil {
			rel = loc.AbsFile
		}
		return Symbol{
			Name:      fmt.Sprintf("%s(%s) : %s", match[2], compactJavaParams(match[3]), match[1]),
			File:      filepath.ToSlash(rel),
			StartLine: start,
			EndLine:   end,
		}, nil
	}
	return Symbol{}, fmt.Errorf("no enclosing Java method found at %s:%d", loc.RelFile, targetLine)
}

func looksLikeJavaMethod(line string) bool {
	if !strings.Contains(line, "(") || !strings.Contains(line, ")") {
		return false
	}
	if strings.HasPrefix(line, "if ") || strings.HasPrefix(line, "for ") || strings.HasPrefix(line, "while ") ||
		strings.HasPrefix(line, "switch ") || strings.HasPrefix(line, "catch ") || strings.HasPrefix(line, "return ") ||
		strings.Contains(line, " -> ") || strings.HasPrefix(line, "new ") {
		return false
	}
	return javaMethodRE.MatchString(line)
}

func javaBlockEnd(lines []string, startLine int) int {
	depth := 0
	seenOpen := false
	for i := startLine; i <= len(lines); i++ {
		clean := stripCodeNoise(lines[i-1])
		for _, r := range clean {
			switch r {
			case '{':
				depth++
				seenOpen = true
			case '}':
				depth--
				if seenOpen && depth <= 0 {
					return i
				}
			}
		}
	}
	return startLine
}

func compactJavaParams(params string) string {
	params = strings.TrimSpace(params)
	if params == "" {
		return ""
	}
	parts := strings.Split(params, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		fields := strings.Fields(strings.TrimSpace(part))
		if len(fields) == 0 {
			continue
		}
		if len(fields) > 1 {
			out = append(out, fields[len(fields)-2])
			continue
		}
		out = append(out, fields[0])
	}
	return strings.Join(out, ", ")
}
