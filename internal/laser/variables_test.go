package laser

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAnalyzeVariablesJavaStyleReadsAndWrites(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Example.java")
	source := `class Example {
  boolean addAsParticipant(UUID id) {
    Check.notNull(id, "id");
    int count = roster.size();
    this.started = true;
    boolean same = game.Started == other.Started;
    roster.players++;
    return game.Started && count > 0;
  }
}
`
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}

	target := Symbol{
		Name:      "addAsParticipant(UUID) : boolean",
		File:      "Example.java",
		StartLine: 2,
		EndLine:   8,
	}
	reads, writes, err := AnalyzeVariables(root, target, "java", true, true)
	if err != nil {
		t.Fatal(err)
	}

	assertAccess(t, reads, "id", 3)
	assertAccess(t, reads, "roster", 4)
	assertAccess(t, reads, "game.Started", 8)
	assertAccess(t, writes, "count", 4)
	assertAccess(t, writes, "this.started", 5)
	assertAccess(t, writes, "same", 6)
	assertAccess(t, writes, "roster.players", 7)
}

func assertAccess(t *testing.T, accesses []VariableAccess, name string, line int) {
	t.Helper()
	for _, access := range accesses {
		if access.Name == name && access.Line == line {
			return
		}
	}
	t.Fatalf("missing access %s:%d in %#v", name, line, accesses)
}
