package laser

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type lspClient struct {
	cmd           *exec.Cmd
	stdin         io.WriteCloser
	stdout        *bufio.Reader
	stderr        *safeBuffer
	cfg           Config
	cancelProcess context.CancelFunc

	id        int64
	writeMu   sync.Mutex
	pendingMu sync.Mutex
	pending   map[int64]chan responseEnvelope

	notifications chan json.RawMessage
	done          chan struct{}
	doneOnce      sync.Once
	exitErr       atomic.Value
	closeOnce     sync.Once

	lockFile              *os.File
	debug                 *debugLogger
	backend               string
	root                  string
	serverVersion         string
	supportsCallHierarchy bool
}

type responseEnvelope struct {
	result json.RawMessage
	err    error
}

type lspExecError struct {
	baseErr error
	stderr  string
	debug   bool
}

func (e *lspExecError) Error() string {
	if e == nil || e.baseErr == nil {
		return "unknown lsp error"
	}
	if strings.TrimSpace(e.stderr) == "" {
		return e.baseErr.Error()
	}
	if e.debug {
		return fmt.Sprintf("%v\n\nLanguage server stderr:\n  %s", e.baseErr, strings.ReplaceAll(strings.TrimSpace(e.stderr), "\n", "\n  "))
	}
	return fmt.Sprintf("%v\n\nLanguage server stderr:\n  %s", e.baseErr, compactMultiline(e.stderr))
}

func (e *lspExecError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.baseErr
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

func (b *safeBuffer) TailLines(max int) string {
	if max <= 0 {
		max = 1
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(b.buf.String()), "\n")
	if len(lines) <= max {
		return strings.TrimSpace(strings.Join(lines, "\n"))
	}
	return strings.TrimSpace(strings.Join(lines[len(lines)-max:], "\n"))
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

var (
	errInitTimeout  = errors.New("lsp init timeout")
	errIndexTimeout = errors.New("lsp indexing timeout")
)

func newLSPClient(processParent, initCtx context.Context, backend, root string, cfg Config) (*lspClient, error) {
	startAt := time.Now()
	path, err := resolveBackendPath(backend)
	if err != nil {
		if backend == "gopls" {
			return nil, fmt.Errorf("Error: required language server not found: gopls\n\nInstall:\n  go install golang.org/x/tools/gopls@latest")
		}
		if backend == "jdtls" {
			return nil, fmt.Errorf("Error: required language server not found: jdtls\n\nInstall:\n  brew install jdtls\n\nor:\n  sdk install jdtls")
		}
		return nil, fmt.Errorf("Error: required language server not found: %s\n\nInstall the backend documented for this language and ensure it is on PATH", backend)
	}

	args, lockFile, err := backendArgs(backend, root, cfg)
	if err != nil {
		return nil, err
	}
	processCtx, cancelProcess := context.WithCancel(processParent)
	cmd := exec.CommandContext(processCtx, path, args...)
	cmd.Dir = root
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancelProcess()
		if lockFile != nil {
			_ = unlockWorkspace(lockFile)
		}
		return nil, fmt.Errorf("Error: failed to start %s.\n\nReason:\n  %v", backend, err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancelProcess()
		if lockFile != nil {
			_ = unlockWorkspace(lockFile)
		}
		return nil, fmt.Errorf("Error: failed to start %s.\n\nReason:\n  %v", backend, err)
	}

	stderr := &safeBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		cancelProcess()
		if lockFile != nil {
			_ = unlockWorkspace(lockFile)
		}
		return nil, fmt.Errorf("Error: failed to start %s.\n\nCommand:\n  %s\n\nReason:\n  %v", backend, backend, err)
	}
	startedAt := time.Now()

	var dbg *debugLogger
	if cfg.Debug {
		dbg, _ = newDebugLogger()
		if dbg != nil {
			dbg.logf("lsp-start backend=%s pid=%d root=%s", backend, cmd.Process.Pid, root)
			dbg.logf("phase=spawn duration_ms=%d", startedAt.Sub(startAt).Milliseconds())
		}
	}

	c := &lspClient{
		cmd:           cmd,
		stdin:         stdin,
		stdout:        bufio.NewReader(stdout),
		stderr:        stderr,
		cfg:           cfg,
		cancelProcess: cancelProcess,
		pending:       map[int64]chan responseEnvelope{},
		notifications: make(chan json.RawMessage, 256),
		done:          make(chan struct{}),
		lockFile:      lockFile,
		debug:         dbg,
		backend:       backend,
		root:          root,
	}
	go c.readLoop()
	initAt := time.Now()
	if err := c.initialize(initCtx, root); err != nil {
		_ = c.close()
		return nil, c.withServerError(err)
	}
	if backend == "csharp-ls" && !versionAtLeast(c.serverVersion, 0, 27, 0) {
		_ = c.close()
		return nil, fmt.Errorf("Error: csharp-ls 0.27.0 or newer is required for outgoing calls (server reported %q)", c.serverVersion)
	}
	if c.debug != nil {
		c.debug.logf("phase=initialize duration_ms=%d", time.Since(initAt).Milliseconds())
		c.debug.logf("phase=new_client_total duration_ms=%d", time.Since(startAt).Milliseconds())
	}
	if backend == "jdtls" {
		_ = touchWorkspaceSentinel(root)
	}
	return c, nil
}

func versionAtLeast(version string, major, minor, patch int) bool {
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	var gotMajor, gotMinor, gotPatch int
	if _, err := fmt.Sscanf(version, "%d.%d.%d", &gotMajor, &gotMinor, &gotPatch); err != nil {
		return false
	}
	if gotMajor != major {
		return gotMajor > major
	}
	if gotMinor != minor {
		return gotMinor > minor
	}
	return gotPatch >= patch
}

func backendArgs(backend, root string, cfg Config) ([]string, *os.File, error) {
	if backend == "typescript-language-server" || backend == "pyright-langserver" {
		return []string{"--stdio"}, nil, nil
	}
	if backend == "csharp-ls" || backend == "gopls" || backend == "rust-analyzer" {
		return nil, nil, nil
	}
	if backend != "jdtls" {
		return nil, nil, fmt.Errorf("Error: unsupported language server backend: %s", backend)
	}
	base := filepath.Join(os.TempDir(), "code-laser-jdtls")
	sessionKey := invocationKey(root)
	for i := 0; i < 50; i++ {
		suffix := ""
		if i > 0 {
			suffix = fmt.Sprintf("_alt%d", i)
		}
		dataDir := filepath.Join(base, sessionKey+suffix)
		if err := os.MkdirAll(dataDir, 0o755); err != nil {
			return nil, nil, fmt.Errorf("Error: failed to create jdtls workspace directory: %v", err)
		}
		wait := cfg.LockWait
		if i > 0 {
			wait = 0
		}
		lockFile, locked, err := lockWorkspace(dataDir, wait)
		if err != nil {
			return nil, nil, err
		}
		if !locked {
			continue
		}
		configDir := filepath.Join(dataDir, ".configuration")
		if err := os.MkdirAll(configDir, 0o755); err != nil {
			_ = unlockWorkspace(lockFile)
			return nil, nil, fmt.Errorf("Error: failed to create jdtls configuration directory: %v", err)
		}
		args := []string{
			"--jvm-arg=-Dosgi.configuration.area=" + configDir,
			"-data", dataDir,
		}
		if cfg.Debug {
			args = append(args,
				"--jvm-arg=-Dlog.level=ALL",
				"--jvm-arg=-Dlog.protocol=true",
			)
		}
		return args, lockFile, nil
	}
	return nil, nil, fmt.Errorf("Error: unable to acquire jdtls workspace lock")
}

func lockWorkspace(dataDir string, wait time.Duration) (*os.File, bool, error) {
	lockPath := filepath.Join(dataDir, ".code-laser.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, false, fmt.Errorf("Error: failed to create workspace lock: %v", err)
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err == nil {
		return f, true, nil
	} else if !errors.Is(err, syscall.EWOULDBLOCK) {
		_ = f.Close()
		return nil, false, fmt.Errorf("Error: failed to lock workspace: %v", err)
	}

	if wait <= 0 {
		_ = f.Close()
		return nil, false, nil
	}

	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err == nil {
			return f, true, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	_ = f.Close()
	return nil, false, nil
}

func unlockWorkspace(f *os.File) error {
	if f == nil {
		return nil
	}
	_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
	return f.Close()
}

func invocationKey(root string) string {
	return sanitizePathKey(root)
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
	var retErr error
	c.closeOnce.Do(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = c.request(shutdownCtx, "shutdown", map[string]interface{}{})
		_ = c.notify("exit", map[string]interface{}{})
		_ = c.stdin.Close()
		if c.cancelProcess != nil {
			c.cancelProcess()
		}
		retErr = c.cmd.Wait()
		<-c.done
		if c.lockFile != nil {
			_ = unlockWorkspace(c.lockFile)
		}
		if c.debug != nil {
			c.debug.close()
		}
	})
	return retErr
}

func (c *lspClient) initialize(ctx context.Context, root string) error {
	params := map[string]interface{}{
		"processId":        nil,
		"rootUri":          pathToURI(root),
		"workspaceFolders": []map[string]string{{"uri": pathToURI(root), "name": filepath.Base(root)}},
		"capabilities": map[string]interface{}{
			"general": map[string]interface{}{"positionEncodings": []string{"utf-16"}},
			"window": map[string]interface{}{
				"workDoneProgress": true,
			},
			"workspace": map[string]interface{}{
				"configuration":    true,
				"workspaceFolders": true,
			},
			"textDocument": map[string]interface{}{
				"callHierarchy":  map[string]interface{}{"dynamicRegistration": false},
				"documentSymbol": map[string]interface{}{"hierarchicalDocumentSymbolSupport": true},
			},
		},
		"clientInfo": map[string]interface{}{"name": "code-laser", "version": version},
	}
	res, err := c.request(ctx, "initialize", params)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return errInitTimeout
		}
		return fmt.Errorf("Error: failed to initialize language server: %v", err)
	}
	var initResult struct {
		Capabilities struct {
			CallHierarchyProvider json.RawMessage `json:"callHierarchyProvider"`
			PositionEncoding      string          `json:"positionEncoding"`
		} `json:"capabilities"`
		ServerInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if err := json.Unmarshal(res, &initResult); err != nil {
		return fmt.Errorf("Error: invalid initialize response: %v", err)
	}
	provider := strings.TrimSpace(string(initResult.Capabilities.CallHierarchyProvider))
	c.supportsCallHierarchy = provider != "" && provider != "null" && provider != "false"
	c.serverVersion = strings.TrimSpace(initResult.ServerInfo.Version)
	if !c.supportsCallHierarchy {
		return fmt.Errorf("Error: %s does not advertise call hierarchy support", c.backend)
	}
	return c.notify("initialized", map[string]interface{}{})
}

func (c *lspClient) waitReady(ctx context.Context, backend string) error {
	if backend != "jdtls" {
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return errIndexTimeout
		case <-c.done:
			if err := c.exitError(); err != nil {
				return err
			}
			return io.EOF
		case msg := <-c.notifications:
			if readyFromNotification(msg) {
				return nil
			}
		}
	}
}

func readyFromNotification(msg json.RawMessage) bool {
	var frame map[string]json.RawMessage
	if err := json.Unmarshal(msg, &frame); err != nil {
		return false
	}
	var method string
	if err := json.Unmarshal(frame["method"], &method); err != nil {
		return false
	}
	if method == "language/status" {
		var params struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(frame["params"], &params)
		return strings.EqualFold(params.Type, "ServiceReady")
	}
	return false
}

func buildCompleteFromNotification(msg json.RawMessage) bool {
	var frame struct {
		Method string `json:"method"`
		Params struct {
			Value struct {
				Kind    string `json:"kind"`
				Title   string `json:"title"`
				Message string `json:"message"`
			} `json:"value"`
		} `json:"params"`
	}
	if json.Unmarshal(msg, &frame) != nil || frame.Method != "$/progress" {
		return false
	}
	return frame.Params.Value.Kind == "end" && (strings.EqualFold(frame.Params.Value.Title, "Building") || strings.EqualFold(frame.Params.Value.Message, "Building"))
}

func (c *lspClient) waitDocumentReady(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return errIndexTimeout
		case <-c.done:
			return c.exitError()
		case msg := <-c.notifications:
			if buildCompleteFromNotification(msg) {
				return nil
			}
		}
	}
}

func (c *lspClient) prepareCallHierarchy(ctx context.Context, uri string, line0, char0 int) ([]lspCallHierarchyItem, error) {
	params := map[string]interface{}{
		"textDocument": map[string]interface{}{"uri": uri},
		"position":     map[string]int{"line": line0, "character": char0},
	}
	res, err := c.request(ctx, "textDocument/prepareCallHierarchy", params)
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

func (c *lspClient) incoming(ctx context.Context, item lspCallHierarchyItem) ([]lspIncomingCall, error) {
	res, err := c.request(ctx, "callHierarchy/incomingCalls", map[string]interface{}{"item": item})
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

func (c *lspClient) outgoing(ctx context.Context, item lspCallHierarchyItem) ([]lspOutgoingCall, error) {
	res, err := c.request(ctx, "callHierarchy/outgoingCalls", map[string]interface{}{"item": item})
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

func (c *lspClient) documentSymbols(ctx context.Context, uri string) ([]lspDocumentSymbol, error) {
	params := map[string]interface{}{
		"textDocument": map[string]interface{}{"uri": uri},
	}
	res, err := c.request(ctx, "textDocument/documentSymbol", params)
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
	return atomic.AddInt64(&c.id, 1)
}

func (c *lspClient) request(ctx context.Context, method string, params interface{}) (json.RawMessage, error) {
	id := c.nextID()
	ch := make(chan responseEnvelope, 1)
	c.pendingMu.Lock()
	c.pending[id] = ch
	c.pendingMu.Unlock()

	c.writeMu.Lock()
	req := map[string]interface{}{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
	if err := c.writeLocked(req); err != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		c.writeMu.Unlock()
		return nil, c.withServerError(err)
	}
	c.writeMu.Unlock()

	select {
	case env := <-ch:
		if env.err != nil {
			return nil, c.withServerError(env.err)
		}
		return env.result, nil
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, context.DeadlineExceeded
		}
		return nil, ctx.Err()
	case <-c.done:
		if err := c.exitError(); err != nil {
			return nil, c.withServerError(err)
		}
		return nil, io.EOF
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
	return &lspExecError{
		baseErr: err,
		stderr:  stderrText,
		debug:   c.cfg.Debug,
	}
}

func (c *lspClient) notify(method string, params interface{}) error {
	msg := map[string]interface{}{"jsonrpc": "2.0", "method": method, "params": params}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.writeLocked(msg)
}

func (c *lspClient) writeLocked(v interface{}) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	header := []byte("Content-Length: " + strconv.Itoa(len(b)) + "\r\n\r\n")
	if _, err := c.stdin.Write(header); err != nil {
		return err
	}
	_, err = c.stdin.Write(b)
	if err == nil && c.debug != nil {
		c.debug.traceTX(b)
	}
	return err
}

func (c *lspClient) readLoop() {
	defer c.doneOnce.Do(func() { close(c.done) })
	for {
		msg, err := c.readMessage()
		if err != nil {
			c.exitErr.Store(err)
			c.failPending(err)
			return
		}
		if c.debug != nil {
			c.debug.traceRX(msg)
		}
		var frame map[string]json.RawMessage
		if err := json.Unmarshal(msg, &frame); err != nil {
			continue
		}
		if frame["id"] == nil {
			select {
			case c.notifications <- msg:
			default:
			}
			continue
		}
		if frame["method"] != nil {
			c.handleServerRequest(frame)
			continue
		}
		var respID int64
		if err := json.Unmarshal(frame["id"], &respID); err != nil {
			continue
		}
		c.pendingMu.Lock()
		ch := c.pending[respID]
		delete(c.pending, respID)
		c.pendingMu.Unlock()
		if ch == nil {
			continue
		}
		if frame["error"] != nil {
			ch <- responseEnvelope{err: errors.New(string(frame["error"]))}
			continue
		}
		ch <- responseEnvelope{result: frame["result"]}
	}
}

func (c *lspClient) handleServerRequest(frame map[string]json.RawMessage) {
	var method string
	_ = json.Unmarshal(frame["method"], &method)
	var result interface{}
	switch method {
	case "workspace/configuration":
		var params struct {
			Items []interface{} `json:"items"`
		}
		_ = json.Unmarshal(frame["params"], &params)
		result = make([]interface{}, len(params.Items))
	case "workspace/workspaceFolders":
		result = []map[string]string{{"uri": pathToURI(c.root), "name": filepath.Base(c.root)}}
	default:
		result = nil
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.writeLocked(map[string]interface{}{"jsonrpc": "2.0", "id": json.RawMessage(frame["id"]), "result": result})
}

func (c *lspClient) failPending(err error) {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	for id, ch := range c.pending {
		ch <- responseEnvelope{err: err}
		close(ch)
		delete(c.pending, id)
	}
}

func (c *lspClient) exitError() error {
	v := c.exitErr.Load()
	if v == nil {
		return io.EOF
	}
	if err, ok := v.(error); ok {
		return err
	}
	return io.EOF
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
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}).String()
}

func uriToPath(uri string) string {
	u, err := url.Parse(uri)
	if err == nil && u.Scheme == "file" {
		p, unescapeErr := url.PathUnescape(u.EscapedPath())
		if unescapeErr == nil {
			return filepath.FromSlash(p)
		}
	}
	return uri
}

func stderrTailFromError(err error, maxLines int) string {
	var lspErr *lspExecError
	if !errors.As(err, &lspErr) || lspErr == nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(lspErr.stderr), "\n")
	if len(lines) == 0 {
		return ""
	}
	if maxLines <= 0 {
		maxLines = 1
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.Join(lines, "\n")
}
