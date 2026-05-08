package laser

import (
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

func sweepJDTLSWorkspaces(cfg Config) {
	if cfg.Input == "" {
		return
	}
	baseDirs := []string{
		filepath.Join(os.TempDir(), "code-laser-jdtls"),
		filepath.Join(os.TempDir(), "code-laser-jdtls-home"),
	}
	cutoff := time.Now().Add(-14 * 24 * time.Hour)
	for _, base := range baseDirs {
		entries, err := os.ReadDir(base)
		if err != nil {
			debugPrint(cfg, "sweep skip base=%s err=%v", base, err)
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			dir := filepath.Join(base, entry.Name())
			if isWorkspaceLocked(dir) {
				debugPrint(cfg, "sweep skip locked dir=%s", dir)
				continue
			}
			st, err := os.Stat(dir)
			if err != nil {
				debugPrint(cfg, "sweep stat failed dir=%s err=%v", dir, err)
				continue
			}
			if st.ModTime().After(cutoff) {
				continue
			}
			if err := os.RemoveAll(dir); err != nil {
				debugPrint(cfg, "sweep remove failed dir=%s err=%v", dir, err)
				continue
			}
			debugPrint(cfg, "sweep removed dir=%s", dir)
		}
	}
}

func touchWorkspaceSentinel(root string) error {
	sentinel := filepath.Join(os.TempDir(), "code-laser-jdtls", invocationKey(root), ".last_used")
	now := time.Now()
	if err := os.Chtimes(sentinel, now, now); err == nil {
		return nil
	}
	f, err := os.OpenFile(sentinel, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	_ = f.Close()
	return os.Chtimes(sentinel, now, now)
}

func isWorkspaceLocked(dir string) bool {
	lockPath := filepath.Join(dir, ".code-laser.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return false
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return true
	}
	_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
	return false
}
