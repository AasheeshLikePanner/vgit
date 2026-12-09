//go:build !unix

package store

import "sync"

var procLock sync.Mutex

// ponytail: in-process lock only on non-unix; add LockFileEx for multi-process Windows use.
func (s *Store) Lock() (func(), error) {
	procLock.Lock()
	return procLock.Unlock, nil
}
