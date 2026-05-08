//go:build integration

package laser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJDTLSMiniProjectWarmCache(t *testing.T) {
	if os.Getenv("JDTLS") != "1" {
		t.Skip("set JDTLS=1 to run jdtls integration tests")
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("cwd: %v", err)
	}
	root := filepath.Join(wd, "testdata", "java-mini")
	input := filepath.Join(root, "src", "main", "java", "example", "App.java") + ":9"
	cfg := Config{
		Input:            input,
		Direction:        DirectionBoth,
		Depth:            2,
		MaxNodes:         100,
		Format:           FormatMarkdown,
		InitTimeout:      20 * time.Second,
		IndexTimeout:     120 * time.Second,
		RequestTimeout:   30 * time.Second,
		TraversalTimeout: 60 * time.Second,
		LockWait:         30 * time.Second,
	}
	startCold := time.Now()
	r1, err := Execute(cfg)
	if err != nil {
		if strings.Contains(err.Error(), "No call hierarchy available") {
			t.Skipf("environment jdtls returned no hierarchy for fixture: %v", err)
		}
		t.Fatalf("cold run failed: %v", err)
	}
	cold := time.Since(startCold)
	if len(r1.Downstream) == 0 && len(r1.Upstream) == 0 {
		t.Fatalf("expected call hierarchy edges in cold run")
	}

	startWarm := time.Now()
	r2, err := Execute(cfg)
	if err != nil {
		t.Fatalf("warm run failed: %v", err)
	}
	warm := time.Since(startWarm)
	if len(r2.Downstream) == 0 && len(r2.Upstream) == 0 {
		t.Fatalf("expected call hierarchy edges in warm run")
	}
	if warm > cold {
		t.Logf("warm run was not faster (cold=%s warm=%s)", cold, warm)
	}
}
