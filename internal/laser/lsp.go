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

	lockFile *os.File
	debug    *debugLogger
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

func newLSPClient(ctx context.Context, backend, root string, cfg Config) (*lspClient, error) {
	startAt := time.Now()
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

	args, lockFile, err := backendArgs(backend, root, cfg)
	if err != nil {
		return nil, err
	}
	processCtx, cancelProcess := context.WithCancel(context.Background())
	cmd := exec.CommandContext(processCtx, path, args...)
	cmd.Dir = root
	if env, envErr := backendEnv(backend, root); envErr != nil {
		cancelProcess()
		if lockFile != nil {
			_ = unlockWorkspace(lockFile)
		}
		return nil, envErr
	} else if len(env) > 0 {
		cmd.Env = env
	}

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
	}
	go c.readLoop()
	initAt := time.Now()
	if err := c.initialize(ctx, root); err != nil {
		_ = c.close()
		return nil, c.withServerError(err)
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

func backendArgs(backend, root string, cfg Config) ([]string, *os.File, error) {
	if backend != "jdtls" {
		return nil, nil, nil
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
		homeDir := filepath.Join(os.TempDir(), "code-laser-jdtls-home", sessionKey+suffix)
		configDir := filepath.Join(homeDir, ".eclipse", "configuration")
		if err := os.MkdirAll(configDir, 0o755); err != nil {
			_ = unlockWorkspace(lockFile)
			return nil, nil, fmt.Errorf("Error: failed to create jdtls configuration directory: %v", err)
		}
		args := []string{
			"--jvm-arg=-Duser.home=" + homeDir,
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
		"processId": nil,
		"rootUri":   pathToURI(root),
		"capabilities": map[string]interface{}{
			"window": map[string]interface{}{
				"workDoneProgress": true,
			},
			"textDocument": map[string]interface{}{
				"callHierarchy": map[string]interface{}{"dynamicRegistration": false},
			},
		},
		"clientInfo": map[string]interface{}{"name": "code-laser", "version": version},
	}
	_, err := c.request(ctx, "initialize", params)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return errInitTimeout
		}
		return fmt.Errorf("Error: failed to initialize language server: %v", err)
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
		return strings.EqualFold(params.Type, "Started")
	}
	if method == "$/progress" {
		var params struct {
			Value struct {
				Kind  string `json:"kind"`
				Title string `json:"title"`
			} `json:"value"`
		}
		_ = json.Unmarshal(frame["params"], &params)
		title := strings.ToLower(params.Value.Title)
		if params.Value.Kind == "end" && (strings.Contains(title, "import") || strings.Contains(title, "build") || strings.Contains(title, "validat")) {
			return true
		}
	}
	return false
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
