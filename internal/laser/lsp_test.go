package laser

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestInvocationKeyStableByRoot(t *testing.T) {
	root := "/tmp/example/project"
	a := invocationKey(root)
	b := invocationKey(root)
	if a != b {
		t.Fatalf("expected stable invocation key, got %q vs %q", a, b)
	}
}

func TestReadyFromNotificationLanguageStatus(t *testing.T) {
	msg := map[string]any{
		"jsonrpc": "2.0",
		"method":  "language/status",
		"params": map[string]any{
			"type": "ServiceReady",
		},
	}
	b, _ := json.Marshal(msg)
	if !readyFromNotification(b) {
		t.Fatalf("expected language/status ServiceReady to mark ready")
	}
}

func TestReadyFromNotificationProgressEnd(t *testing.T) {
	msg := map[string]any{
		"jsonrpc": "2.0",
		"method":  "$/progress",
		"params": map[string]any{
			"value": map[string]any{
				"kind":  "end",
				"title": "Importing Maven project",
			},
		},
	}
	b, _ := json.Marshal(msg)
	if readyFromNotification(b) {
		t.Fatalf("progress end can precede JDT service readiness")
	}
}

func TestIsTransientLSPExitSentinels(t *testing.T) {
	if !isTransientLSPExit(errInitTimeout) {
		t.Fatalf("expected init timeout to be transient")
	}
	if !isTransientLSPExit(errIndexTimeout) {
		t.Fatalf("expected index timeout to be transient")
	}
	if isTransientLSPExit(context.DeadlineExceeded) {
		t.Fatalf("plain deadline exceeded should not be considered transient")
	}
	if !isTransientLSPExit(errors.New("write |1: broken pipe")) {
		t.Fatalf("broken pipe should be transient")
	}
}

func TestStderrTailFromError(t *testing.T) {
	err := &lspExecError{
		baseErr: errors.New("boom"),
		stderr:  "l1\nl2\nl3\nl4",
	}
	tail := stderrTailFromError(err, 2)
	if tail != "l3\nl4" {
		t.Fatalf("unexpected tail: %q", tail)
	}
}
