//go:build windows

package store

import (
	"os"
	"syscall"
	"unsafe"
)

var lockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

// Lock takes the repository-wide write lock (LockFileEx on .vgit/lock). It is
// released by the returned func, or by Windows if the process dies.
func (s *Store) Lock() (func(), error) {
	f, err := os.OpenFile(s.Path("lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	const exclusive = 2 // LOCKFILE_EXCLUSIVE_LOCK; blocks until granted
	var ol syscall.Overlapped
	r, _, e := lockFileEx.Call(f.Fd(), exclusive, 0, 1, 0, uintptr(unsafe.Pointer(&ol)))
	if r == 0 {
		f.Close()
		return nil, e
	}
	return func() { f.Close() }, nil // closing the handle releases the lock
}
