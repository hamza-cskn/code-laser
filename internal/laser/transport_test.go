package laser

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRequestDemuxNotificationAndResponse(t *testing.T) {
	c, inR, outW := newPipeLSPClient()
	defer c.closeTest()

	go func() {
		br := bufio.NewReader(inR)
		msg, err := readFrame(br)
		if err != nil {
			return
		}
		var req map[string]json.RawMessage
		_ = json.Unmarshal(msg, &req)
		var id int64
		_ = json.Unmarshal(req["id"], &id)

		_ = writeFrame(outW, map[string]any{
			"jsonrpc": "2.0",
			"method":  "language/status",
			"params":  map[string]any{"type": "Started"},
		})
		time.Sleep(10 * time.Millisecond)
		_ = writeFrame(outW, map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"result":  map[string]any{"ok": true},
		})
	}()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	res, err := c.request(ctx, "test/method", map[string]any{"x": 1})
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if string(res) == "" {
		t.Fatalf("expected non-empty result")
	}

	select {
	case raw := <-c.notifications:
		if !strings.Contains(string(raw), "language/status") {
			t.Fatalf("unexpected notification: %s", string(raw))
		}
	case <-time.After(time.Second):
		t.Fatalf("expected notification")
	}
}

func TestRequestFailsFastOnReadLoopExit(t *testing.T) {
	c, inR, outW := newPipeLSPClient()
	defer c.closeTest()

	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, err := c.request(ctx, "test/method", map[string]any{"x": 1})
		done <- err
	}()

	_, _ = readFrame(bufio.NewReader(inR))
	// consume the outbound request before forcing EOF on server stdout
	_ = outW.Close()

	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("expected error")
		}
	case <-time.After(time.Second):
		t.Fatalf("request did not fail fast")
	}
}

func TestConcurrentRequestsNoMalformedFrames(t *testing.T) {
	c, inR, outW := newPipeLSPClient()
	defer c.closeTest()

	serverErr := make(chan error, 1)
	go func() {
		br := bufio.NewReader(inR)
		for i := 0; i < 100; i++ {
			msg, err := readFrame(br)
			if err != nil {
				serverErr <- err
				return
			}
			var req map[string]json.RawMessage
			if err := json.Unmarshal(msg, &req); err != nil {
				serverErr <- err
				return
			}
			var id int64
			if err := json.Unmarshal(req["id"], &id); err != nil {
				serverErr <- err
				return
			}
			if err := writeFrame(outW, map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"ok": id}}); err != nil {
				serverErr <- err
				return
			}
		}
		serverErr <- nil
	}()

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if _, err := c.request(ctx, "test/method", map[string]any{"n": 1}); err != nil {
				t.Errorf("request error: %v", err)
			}
		}()
	}
	wg.Wait()
	if err := <-serverErr; err != nil {
		t.Fatalf("server parse error: %v", err)
	}
}

func TestServerRequestReceivesResponse(t *testing.T) {
	c, inR, outW := newPipeLSPClient()
	defer c.closeTest()
	c.root = "/repo"
	if err := writeFrame(outW, map[string]any{"jsonrpc": "2.0", "id": 77, "method": "workspace/configuration", "params": map[string]any{"items": []any{map[string]any{"section": "python"}}}}); err != nil {
		t.Fatal(err)
	}
	msg, err := readFrame(bufio.NewReader(inR))
	if err != nil {
		t.Fatal(err)
	}
	var response map[string]json.RawMessage
	if err := json.Unmarshal(msg, &response); err != nil {
		t.Fatal(err)
	}
	if string(response["id"]) != "77" || string(response["result"]) != "[null]" {
		t.Fatalf("unexpected response: %s", msg)
	}
}

func TestBackendArgsUsesAltWorkspaceWhenPrimaryLocked(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	root := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	primary := filepath.Join(tmp, "code-laser-jdtls", invocationKey(root))
	if err := os.MkdirAll(primary, 0o755); err != nil {
		t.Fatalf("mkdir primary: %v", err)
	}
	hold, ok, err := lockWorkspace(primary, 0)
	if err != nil || !ok {
		t.Fatalf("failed to hold primary lock: %v", err)
	}
	defer unlockWorkspace(hold)

	args, lock, err := backendArgs("jdtls", root, Config{LockWait: 50 * time.Millisecond})
	if err != nil {
		t.Fatalf("backendArgs failed: %v", err)
	}
	defer unlockWorkspace(lock)

	dataPath := ""
	for i := 0; i < len(args)-1; i++ {
		if args[i] == "-data" {
			dataPath = args[i+1]
			break
		}
	}
	if dataPath == "" {
		t.Fatalf("missing -data arg")
	}
	if !strings.Contains(filepath.Base(dataPath), "_alt") {
		t.Fatalf("expected alt workspace, got %s", dataPath)
	}
}

func newPipeLSPClient() (*lspClient, *io.PipeReader, *io.PipeWriter) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &lspClient{
		stdin:         inW,
		stdout:        bufio.NewReader(outR),
		pending:       map[int64]chan responseEnvelope{},
		notifications: make(chan json.RawMessage, 32),
		done:          make(chan struct{}),
		stderr:        &safeBuffer{},
	}
	go c.readLoop()
	return c, inR, outW
}

func (c *lspClient) closeTest() {
	_ = c.stdin.Close()
}

func readFrame(br *bufio.Reader) ([]byte, error) {
	contentLength := 0
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if strings.HasPrefix(strings.ToLower(line), "content-length:") {
			_, err := fmt.Sscanf(strings.ToLower(line), "content-length: %d", &contentLength)
			if err != nil {
				return nil, err
			}
		}
	}
	if contentLength <= 0 {
		return nil, fmt.Errorf("invalid content length")
	}
	buf := make([]byte, contentLength)
	_, err := io.ReadFull(br, buf)
	return buf, err
}

func writeFrame(w *io.PipeWriter, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(fmt.Sprintf("Content-Length: %d\r\n\r\n", len(b)))); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}
