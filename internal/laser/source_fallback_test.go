package laser

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFindEnclosingJavaMethod(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Finalizers.java")
	source := `final class Finalizers {
  private boolean finalized;

  void defer(Runnable runnable) {
    if (this.finalized) {
      runnable.run();
      return;
    }
    this.finalizers.add(runnable);
  }
}
`
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}

	sym, err := FindEnclosingSourceSymbol(root, SourceLocation{AbsFile: path, RelFile: "Finalizers.java", Line1: 5}, "java")
	if err != nil {
		t.Fatal(err)
	}
	if sym.Name != "defer(Runnable) : void" {
		t.Fatalf("name = %q", sym.Name)
	}
	if sym.StartLine != 4 || sym.EndLine != 10 {
		t.Fatalf("range = %d-%d", sym.StartLine, sym.EndLine)
	}
}

func TestTransientLSPExitDetection(t *testing.T) {
	if !isTransientLSPExit(errors.New("Error: call hierarchy query failed: write |1: broken pipe")) {
		t.Fatal("expected broken pipe to be transient")
	}
	if !isTransientLSPExit(errors.New("failed to initialize language server: EOF")) {
		t.Fatal("expected EOF to be transient")
	}
}
