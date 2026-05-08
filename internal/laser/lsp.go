package laser

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type lspClient struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	mu     sync.Mutex
	id     int64
}

type lspPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type lspRange struct {
	Start lspPosition `json:"start"`
	End   lspPosition `json:"end"`
}

type lspLocation struct {
	URI   string   `json:"uri"`
	Range lspRange `json:"range"`
}

type lspCallHierarchyItem struct {
	Name           string      `json:"name"`
	Kind           int         `json:"kind"`
	Detail         string      `json:"detail,omitempty"`
	URI            string      `json:"uri"`
	Range          lspRange    `json:"range"`
	SelectionRange lspRange    `json:"selectionRange"`
	Data           interface{} `json:"data,omitempty"`
}

type lspIncomingCall struct {
	From       lspCallHierarchyItem `json:"from"`
	FromRanges []lspRange           `json:"fromRanges"`
}

type lspOutgoingCall struct {
	To         lspCallHierarchyItem `json:"to"`
	FromRanges []lspRange           `json:"fromRanges"`
}

type lspDocumentSymbol struct {
	Name           string              `json:"name"`
	Kind           int                 `json:"kind"`
	Detail         string              `json:"detail,omitempty"`
	Range          lspRange            `json:"range"`
	SelectionRange lspRange            `json:"selectionRange"`
	Children       []lspDocumentSymbol `json:"children,omitempty"`
}

func newLSPClient(ctx context.Context, backend, root string) (*lspClient, error) {
	path, err := resolveBackendPath(backend)
	if err != nil {
		if backend == "gopls" {
			return nil, fmt.Errorf("Error: required language server not found: gopls\n\nInstall:\n  go install golang.org/x/tools/gopls@latest")
		}
		if backend == "jdtls" {
			return nil, fmt.Errorf("Error: required language server not found: jdtls\n\nInstall:\n  brew install jdtls\n\nor:\n  sdk install jdtls")
		}
		return nil, fmt.Errorf("Error: required language server not found: %s", backend)
	}

	cmd := exec.CommandContext(ctx, path)
	cmd.Dir = root

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("Error: failed to start %s.\n\nReason:\n  %v", backend, err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("Error: failed to start %s.\n\nReason:\n  %v", backend, err)
	}
	stderr, _ := cmd.StderrPipe()
	_ = stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("Error: failed to start %s.\n\nCommand:\n  %s\n\nReason:\n  %v", backend, backend, err)
	}

	c := &lspClient{cmd: cmd, stdin: stdin, stdout: bufio.NewReader(stdout)}
	if err := c.initialize(root); err != nil {
		_ = c.close()
		return nil, err
	}
	return c, nil
}

func resolveBackendPath(backend string) (string, error) {
	path, err := exec.LookPath(backend)
	if err == nil {
		return path, nil
	}

	// Fallback for common Go setup where GOPATH/bin is not exported in PATH.
	if backend == "gopls" {
		out, goErr := exec.Command("go", "env", "GOPATH").Output()
		if goErr == nil {
			gopath := strings.TrimSpace(string(out))
			if gopath != "" {
				candidate := filepath.Join(gopath, "bin", "gopls")
				if st, statErr := os.Stat(candidate); statErr == nil && !st.IsDir() {
					return candidate, nil
				}
			}
		}
		if home, homeErr := os.UserHomeDir(); homeErr == nil && home != "" {
			candidate := filepath.Join(home, "go", "bin", "gopls")
			if st, statErr := os.Stat(candidate); statErr == nil && !st.IsDir() {
				return candidate, nil
			}
		}
	}

	return "", err
}

func (c *lspClient) close() error {
	_ = c.notify("shutdown", map[string]interface{}{})
	_ = c.notify("exit", map[string]interface{}{})
	_ = c.stdin.Close()
	return c.cmd.Wait()
}

func (c *lspClient) initialize(root string) error {
	params := map[string]interface{}{
		"processId": nil,
		"rootUri":   pathToURI(root),
		"capabilities": map[string]interface{}{
			"textDocument": map[string]interface{}{
				"callHierarchy": map[string]interface{}{"dynamicRegistration": false},
			},
		},
		"clientInfo": map[string]interface{}{"name": "code-laser", "version": version},
	}
	_, err := c.request("initialize", params)
	if err != nil {
		return fmt.Errorf("Error: failed to initialize language server: %v", err)
	}
	return c.notify("initialized", map[string]interface{}{})
}

func (c *lspClient) prepareCallHierarchy(uri string, line0, char0 int) ([]lspCallHierarchyItem, error) {
	params := map[string]interface{}{
		"textDocument": map[string]interface{}{"uri": uri},
		"position":     map[string]int{"line": line0, "character": char0},
	}
	res, err := c.request("textDocument/prepareCallHierarchy", params)
	if err != nil {
		return nil, err
	}
	var items []lspCallHierarchyItem
	if err := json.Unmarshal(res, &items); err != nil {
		return nil, err
	}
	return items, nil
}

func (c *lspClient) incoming(item lspCallHierarchyItem) ([]lspIncomingCall, error) {
	res, err := c.request("callHierarchy/incomingCalls", map[string]interface{}{"item": item})
	if err != nil {
		return nil, err
	}
	var items []lspIncomingCall
	if len(res) == 0 || string(res) == "null" {
		return items, nil
	}
	if err := json.Unmarshal(res, &items); err != nil {
		return nil, err
	}
	return items, nil
}

func (c *lspClient) outgoing(item lspCallHierarchyItem) ([]lspOutgoingCall, error) {
	res, err := c.request("callHierarchy/outgoingCalls", map[string]interface{}{"item": item})
	if err != nil {
		return nil, err
	}
	var items []lspOutgoingCall
	if len(res) == 0 || string(res) == "null" {
		return items, nil
	}
	if err := json.Unmarshal(res, &items); err != nil {
		return nil, err
	}
	return items, nil
}

func (c *lspClient) documentSymbols(uri string) ([]lspDocumentSymbol, error) {
	params := map[string]interface{}{
		"textDocument": map[string]interface{}{"uri": uri},
	}
	res, err := c.request("textDocument/documentSymbol", params)
	if err != nil {
		return nil, err
	}
	var items []lspDocumentSymbol
	if len(res) == 0 || string(res) == "null" {
		return items, nil
	}
	if err := json.Unmarshal(res, &items); err != nil {
		return nil, err
	}
	return items, nil
}

func (c *lspClient) nextID() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.id++
	return c.id
}

func (c *lspClient) request(method string, params interface{}) (json.RawMessage, error) {
	id := c.nextID()
	req := map[string]interface{}{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
	if err := c.write(req); err != nil {
		return nil, err
	}
	for {
		msg, err := c.readMessage()
		if err != nil {
			return nil, err
		}
		var frame map[string]json.RawMessage
		if err := json.Unmarshal(msg, &frame); err != nil {
			return nil, err
		}
		if frame["id"] == nil {
			continue
		}
		var respID int64
		if err := json.Unmarshal(frame["id"], &respID); err != nil {
			continue
		}
		if respID != id {
			continue
		}
		if frame["error"] != nil {
			return nil, errors.New(string(frame["error"]))
		}
		return frame["result"], nil
	}
}

func (c *lspClient) notify(method string, params interface{}) error {
	msg := map[string]interface{}{"jsonrpc": "2.0", "method": method, "params": params}
	return c.write(msg)
}

func (c *lspClient) write(v interface{}) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	header := []byte("Content-Length: " + strconv.Itoa(len(b)) + "\r\n\r\n")
	if _, err := c.stdin.Write(header); err != nil {
		return err
	}
	_, err = c.stdin.Write(b)
	return err
}

func (c *lspClient) readMessage() ([]byte, error) {
	var contentLength int
	for {
		line, err := c.stdout.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if strings.HasPrefix(strings.ToLower(line), "content-length:") {
			v := strings.TrimSpace(strings.TrimPrefix(strings.ToLower(line), "content-length:"))
			n, err := strconv.Atoi(v)
			if err != nil {
				return nil, err
			}
			contentLength = n
		}
	}
	if contentLength <= 0 {
		return nil, fmt.Errorf("invalid content length")
	}
	buf := make([]byte, contentLength)
	if _, err := io.ReadFull(c.stdout, buf); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(buf), nil
}

func pathToURI(path string) string {
	abs, _ := filepath.Abs(path)
	abs = filepath.ToSlash(abs)
	if strings.HasPrefix(abs, "/") {
		return "file://" + abs
	}
	return "file:///" + abs
}

func uriToPath(uri string) string {
	if strings.HasPrefix(uri, "file://") {
		p := strings.TrimPrefix(uri, "file://")
		return filepath.FromSlash(p)
	}
	return uri
}

func withTimeout(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, 30*time.Second)
}
