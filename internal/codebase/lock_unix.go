//go:build unix

package codebase

import (
	"os"
	"syscall"

	"github.com/Dawil/draiver/internal/store"
)

// withLock serialises registry read-modify-writes across processes with an flock
// on a sibling lock file, so two concurrent `draiver new` runs can't assign the
// same ID to different paths or drop each other's registration.
func withLock(root store.Root, fn func() error) error {
	if err := os.MkdirAll(root.Dir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(root.CodebasesPath()+".lock", os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN) //nolint:errcheck
	return fn()
}
