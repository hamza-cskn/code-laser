package laser

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func ParseInput(input string) (SourceLocation, error) {
	var loc SourceLocation
	idx := strings.LastIndex(input, ":")
	if idx <= 0 || idx == len(input)-1 {
		return loc, fmt.Errorf("%s", usageError())
	}

	filePart := input[:idx]
	linePart := input[idx+1:]

	line, err := strconv.Atoi(linePart)
	if err != nil || line < 1 {
		return loc, fmt.Errorf("Error: line must be a positive integer, got %q", linePart)
	}

	abs, err := filepath.Abs(filePart)
	if err != nil {
		return loc, fmt.Errorf("Error: failed to resolve absolute path: %v", err)
	}

	st, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return loc, fmt.Errorf("Error: file not found: %s", filePart)
		}
		return loc, fmt.Errorf("Error: failed to stat file %s: %v", filePart, err)
	}
	if st.IsDir() {
		return loc, fmt.Errorf("Error: path is a directory, expected file: %s", filePart)
	}

	total, err := countLines(abs)
	if err != nil {
		return loc, fmt.Errorf("Error: failed reading %s: %v", filePart, err)
	}
	if line > total {
		return loc, fmt.Errorf("Error: line %d is outside file range.\nFile %s has %d lines.", line, filepath.Base(filePart), total)
	}

	loc.AbsFile = abs
	loc.Line1 = line
	loc.Col1 = 1
	return loc, nil
}

func countLines(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	s := bufio.NewScanner(f)
	count := 0
	for s.Scan() {
		count++
	}
	if err := s.Err(); err != nil {
		return 0, err
	}
	if count == 0 {
		count = 1
	}
	return count, nil
}

func DetectLanguage(file string) (string, string, error) {
	ext := strings.ToLower(filepath.Ext(file))
	switch ext {
	case ".go":
		return "go", "gopls", nil
	case ".rs":
		return "rust", "rust-analyzer", nil
	case ".ts", ".tsx":
		return "typescript", "typescript-language-server", nil
	case ".js":
		return "javascript", "typescript-language-server", nil
	case ".java":
		return "java", "jdtls", nil
	default:
		return "", "", fmt.Errorf("Error: unsupported language for file extension %q\n\nSupported languages in this build:\n  go, rust, typescript, javascript, java", ext)
	}
}

func DetectProjectRoot(fromFile string) (string, error) {
	markers := []string{
		"go.mod", "Cargo.toml", "package.json", "tsconfig.json", "pom.xml", "build.gradle", "pyproject.toml", "setup.py", ".git",
	}

	dir := filepath.Dir(fromFile)
	for {
		for _, m := range markers {
			if _, err := os.Stat(filepath.Join(dir, m)); err == nil {
				return dir, nil
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return filepath.Dir(fromFile), nil
		}
		dir = parent
	}
}
