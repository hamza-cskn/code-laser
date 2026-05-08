package laser

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

var (
	incDecRE     = regexp.MustCompile(`(?:^|[^\w.])([A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)*)\s*(?:\+\+|--)|(?:\+\+|--)\s*([A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)*)`)
	selectorRE   = regexp.MustCompile(`\b[A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)+\b`)
	identifierRE = regexp.MustCompile(`\b[A-Za-z_$][\w$]*\b`)
)

var languageKeywords = map[string]struct{}{
	"abstract": {}, "as": {}, "assert": {}, "boolean": {}, "break": {}, "byte": {}, "case": {}, "catch": {},
	"chan": {}, "char": {}, "class": {}, "const": {}, "continue": {}, "default": {}, "defer": {}, "do": {},
	"double": {}, "else": {}, "enum": {}, "extends": {}, "fallthrough": {}, "false": {}, "final": {}, "finally": {},
	"float": {}, "for": {}, "func": {}, "go": {}, "goto": {}, "if": {}, "implements": {}, "import": {}, "interface": {},
	"int": {}, "long": {}, "map": {}, "native": {}, "new": {}, "nil": {}, "null": {}, "package": {}, "private": {},
	"protected": {}, "public": {}, "range": {}, "return": {}, "select": {}, "short": {}, "static": {}, "strictfp": {},
	"struct": {}, "super": {}, "switch": {}, "synchronized": {}, "this": {}, "throw": {}, "throws": {}, "transient": {},
	"true": {}, "type": {}, "var": {}, "void": {}, "volatile": {}, "while": {},
}

func AnalyzeVariables(root string, target Symbol, language string, includeReads, includeWrites bool) ([]VariableAccess, []VariableAccess, error) {
	if !includeReads && !includeWrites {
		return nil, nil, nil
	}
	path := target.File
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, filepath.FromSlash(path))
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	lines := strings.Split(string(data), "\n")
	start := clampLine(target.StartLine, len(lines))
	end := clampLine(target.EndLine, len(lines))
	if end < start {
		end = start
	}

	var reads []VariableAccess
	var writes []VariableAccess
	for lineNo := start; lineNo <= end; lineNo++ {
		clean := stripCodeNoise(lines[lineNo-1])
		if lineNo == target.StartLine {
			clean = trimFunctionSignature(clean)
		}
		if strings.TrimSpace(clean) == "" {
			continue
		}
		lineWrites := detectWrites(clean)
		writeSet := map[string]struct{}{}
		for _, name := range lineWrites {
			writeSet[name] = struct{}{}
			if includeWrites {
				writes = append(writes, VariableAccess{
					Function: target.Name,
					Name:     name,
					File:     target.File,
					Line:     lineNo,
					Kind:     variableKind(name),
				})
			}
		}
		if includeReads {
			for _, name := range detectReads(clean, writeSet) {
				reads = append(reads, VariableAccess{
					Function: target.Name,
					Name:     name,
					File:     target.File,
					Line:     lineNo,
					Kind:     variableKind(name),
				})
			}
		}
	}

	return dedupeAccesses(reads), dedupeAccesses(writes), nil
}

func clampLine(line, max int) int {
	if line < 1 {
		return 1
	}
	if line > max {
		return max
	}
	return line
}

func stripCodeNoise(line string) string {
	line = stripLineComment(line)
	var b strings.Builder
	inString := false
	var quote rune
	escaped := false
	for _, r := range line {
		if inString {
			if escaped {
				escaped = false
				b.WriteRune(' ')
				continue
			}
			if r == '\\' {
				escaped = true
				b.WriteRune(' ')
				continue
			}
			if r == quote {
				inString = false
			}
			b.WriteRune(' ')
			continue
		}
		if r == '"' || r == '\'' || r == '`' {
			inString = true
			quote = r
			b.WriteRune(' ')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func stripLineComment(line string) string {
	inString := false
	var quote rune
	escaped := false
	for i, r := range line {
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if r == '\\' {
				escaped = true
				continue
			}
			if r == quote {
				inString = false
			}
			continue
		}
		if r == '"' || r == '\'' || r == '`' {
			inString = true
			quote = r
			continue
		}
		if r == '/' && i+1 < len(line) && line[i+1] == '/' {
			return line[:i]
		}
	}
	return line
}

func detectWrites(line string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, match := range incDecRE.FindAllStringSubmatch(line, -1) {
		name := match[1]
		if name == "" {
			name = match[2]
		}
		addAccessName(&out, seen, normalizeWriteName(name))
	}
	if lhs, ok := assignmentLHS(line); ok {
		for _, part := range strings.Split(lhs, ",") {
			addAccessName(&out, seen, normalizeWriteName(part))
		}
	}
	return out
}

func detectReads(line string, writeSet map[string]struct{}) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, name := range selectorRE.FindAllString(line, -1) {
		if _, ok := writeSet[name]; ok {
			continue
		}
		if isCallName(line, name) {
			if receiver := selectorReceiver(name); receiver != "" {
				addAccessName(&out, seen, receiver)
			}
			continue
		}
		addAccessName(&out, seen, name)
	}
	for _, name := range identifierRE.FindAllString(line, -1) {
		if _, ok := languageKeywords[name]; ok {
			continue
		}
		if _, ok := writeSet[name]; ok {
			continue
		}
		if isTypeLike(name) || isPartOfSelector(line, name) || isCallName(line, name) {
			continue
		}
		addAccessName(&out, seen, name)
	}
	return out
}

func trimFunctionSignature(line string) string {
	idx := strings.Index(line, "{")
	if idx < 0 || idx == len(line)-1 {
		return ""
	}
	return line[idx+1:]
}

func selectorReceiver(name string) string {
	idx := strings.LastIndex(name, ".")
	if idx <= 0 {
		return ""
	}
	return name[:idx]
}

func normalizeWriteName(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.Trim(raw, "(){}[]")
	if idx := strings.LastIndex(raw, ":="); idx >= 0 {
		raw = raw[idx+2:]
	}
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	candidate := fields[len(fields)-1]
	candidate = strings.Trim(candidate, "*&")
	candidate = strings.Trim(candidate, "(){}[];")
	return candidate
}

func addAccessName(out *[]string, seen map[string]struct{}, name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	if _, ok := languageKeywords[name]; ok {
		return
	}
	if _, ok := seen[name]; ok {
		return
	}
	seen[name] = struct{}{}
	*out = append(*out, name)
}

func assignmentLHS(line string) (string, bool) {
	for i := 0; i < len(line); i++ {
		if line[i] != '=' {
			continue
		}
		prev := byte(0)
		next := byte(0)
		if i > 0 {
			prev = line[i-1]
		}
		if i+1 < len(line) {
			next = line[i+1]
		}
		if next == '=' || prev == '=' || prev == '!' || prev == '<' || prev == '>' {
			continue
		}
		return strings.TrimSpace(line[:i]), true
	}
	return "", false
}

func isCallName(line, name string) bool {
	idx := strings.Index(line, name)
	for idx >= 0 {
		end := idx + len(name)
		for end < len(line) && unicode.IsSpace(rune(line[end])) {
			end++
		}
		if end < len(line) && line[end] == '(' {
			return true
		}
		next := strings.Index(line[idx+1:], name)
		if next < 0 {
			break
		}
		idx += next + 1
	}
	return false
}

func isPartOfSelector(line, name string) bool {
	for _, idx := range allIndexes(line, name) {
		before := idx > 0 && line[idx-1] == '.'
		after := idx+len(name) < len(line) && line[idx+len(name)] == '.'
		if before || after {
			return true
		}
	}
	return false
}

func allIndexes(s, sub string) []int {
	var out []int
	for start := 0; ; {
		idx := strings.Index(s[start:], sub)
		if idx < 0 {
			return out
		}
		out = append(out, start+idx)
		start += idx + len(sub)
	}
}

func isTypeLike(name string) bool {
	if name == "" {
		return false
	}
	r, _ := utf8FirstRune(name)
	return unicode.IsUpper(r)
}

func utf8FirstRune(s string) (rune, int) {
	for i, r := range s {
		return r, i
	}
	return 0, 0
}

func variableKind(name string) string {
	if strings.Contains(name, ".") {
		return "field"
	}
	return "local_or_parameter"
}

func dedupeAccesses(in []VariableAccess) []VariableAccess {
	seen := map[string]struct{}{}
	out := make([]VariableAccess, 0, len(in))
	for _, a := range in {
		key := a.Function + "|" + a.Name + "|" + a.File + "|" + itoa(a.Line) + "|" + a.Kind
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	n := v
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
