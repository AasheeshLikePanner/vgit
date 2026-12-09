//go:build unix

package store

import (
	"os"
	"syscall"
)

// Lock takes the repository-wide write lock (flock on .vgit/lock). It is
// released by the returned func, or by the OS if the process dies.
func (s *Store) Lock() (func(), error) {
	f, err := os.OpenFile(s.Path("lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}
