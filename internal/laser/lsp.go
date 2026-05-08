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
	stderr *safeBuffer
	mu     sync.Mutex
	id     int64
}

type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.buf.String())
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

	args, err := backendArgs(backend, root)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = root
	if env, err := backendEnv(backend, root); err != nil {
		return nil, err
	} else if len(env) > 0 {
		cmd.Env = env
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("Error: failed to start %s.\n\nReason:\n  %v", backend, err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("Error: failed to start %s.\n\nReason:\n  %v", backend, err)
	}
	stderr := &safeBuffer{}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("Error: failed to start %s.\n\nCommand:\n  %s\n\nReason:\n  %v", backend, backend, err)
	}

	c := &lspClient{cmd: cmd, stdin: stdin, stdout: bufio.NewReader(stdout), stderr: stderr}
	if err := c.initialize(root); err != nil {
		_ = c.close()
		if stderrText := stderr.String(); stderrText != "" {
			return nil, fmt.Errorf("%v\n\nLanguage server stderr:\n  %s", err, compactMultiline(stderrText))
		}
		return nil, err
	}
	return c, nil
}

func backendArgs(backend, root string) ([]string, error) {
	if backend != "jdtls" {
		return nil, nil
	}
	sessionKey := invocationKey(root)
	dataDir := filepath.Join(os.TempDir(), "code-laser-jdtls", sessionKey)
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("Error: failed to create jdtls workspace directory: %v", err)
	}
	homeDir := filepath.Join(os.TempDir(), "code-laser-jdtls-home", sessionKey)
	configDir := filepath.Join(homeDir, ".eclipse", "configuration")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return nil, fmt.Errorf("Error: failed to create jdtls configuration directory: %v", err)
	}
	return []string{
		"--jvm-arg=-Duser.home=" + homeDir,
		"--jvm-arg=-Dosgi.configuration.area=" + configDir,
		"-data", dataDir,
	}, nil
}

func backendEnv(backend, root string) ([]string, error) {
	if backend != "jdtls" {
		return nil, nil
	}
	homeDir := filepath.Join(os.TempDir(), "code-laser-jdtls-home", invocationKey(root))
	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		return nil, fmt.Errorf("Error: failed to create jdtls home directory: %v", err)
	}
	env := os.Environ()
	env = append(env, "HOME="+homeDir)
	env = append(env, "XDG_CONFIG_HOME="+filepath.Join(homeDir, ".config"))
	env = append(env, "XDG_CACHE_HOME="+filepath.Join(homeDir, ".cache"))
	env = append(env, "XDG_DATA_HOME="+filepath.Join(homeDir, ".local", "share"))
	return env, nil
}

func invocationKey(root string) string {
	return fmt.Sprintf("%s_%d", sanitizePathKey(root), os.Getpid())
}

func sanitizePathKey(path string) string {
	replacer := strings.NewReplacer("/", "_", "\\", "_", ":", "_", " ", "_")
	key := strings.Trim(replacer.Replace(path), "_")
	if key == "" {
		return "workspace"
	}
	return key
}

func compactMultiline(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > 12 {
		lines = lines[:12]
		lines = append(lines, "... stderr truncated ...")
	}
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.Join(lines, "\n  ")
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

func (c *lspClient) didOpen(uri, languageID, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	params := map[string]interface{}{
		"textDocument": map[string]interface{}{
			"uri":        uri,
			"languageId": languageID,
			"version":    1,
			"text":       string(data),
		},
	}
	return c.notify("textDocument/didOpen", params)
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
		return nil, c.withServerError(err)
	}
	for {
		msg, err := c.readMessage()
		if err != nil {
			return nil, c.withServerError(err)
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

func (c *lspClient) withServerError(err error) error {
	if err == nil || c == nil || c.stderr == nil {
		return err
	}
	stderrText := c.stderr.String()
	if stderrText == "" {
		return err
	}
	return fmt.Errorf("%v\n\nLanguage server stderr:\n  %s", err, compactMultiline(stderrText))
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
