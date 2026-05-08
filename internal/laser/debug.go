package laser

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type debugLogger struct {
	mu   sync.Mutex
	file *os.File
}

func newDebugLogger() (*debugLogger, error) {
	name := fmt.Sprintf("code-laser-debug-%s-%d.log", time.Now().UTC().Format("20060102T150405Z"), os.Getpid())
	path := filepath.Join(os.TempDir(), name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "Debug log: %s\n", path)
	return &debugLogger{file: f}, nil
}

func (d *debugLogger) close() {
	if d == nil || d.file == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_ = d.file.Close()
}

func debugPrint(cfg Config, format string, args ...interface{}) {
	if !cfg.Debug {
		return
	}
	_, _ = fmt.Fprintf(os.Stderr, "DEBUG "+format+"\n", args...)
}

func (d *debugLogger) logf(format string, args ...interface{}) {
	if d == nil || d.file == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = fmt.Fprintf(d.file, "%s %s\n", time.Now().UTC().Format(time.RFC3339Nano), fmt.Sprintf(format, args...))
}

func (d *debugLogger) traceTX(payload []byte) {
	d.trace("tx", payload)
}

func (d *debugLogger) traceRX(payload []byte) {
	d.trace("rx", payload)
}

func (d *debugLogger) trace(dir string, payload []byte) {
	if d == nil || d.file == nil {
		return
	}
	var data map[string]interface{}
	_ = json.Unmarshal(payload, &data)
	data["ts"] = time.Now().UTC().Format(time.RFC3339Nano)
	data["dir"] = dir
	line, _ := json.Marshal(data)
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.file.Write(append(line, '\n'))
}
