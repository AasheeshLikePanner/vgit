//go:build !unix && !windows

package store

import "sync"

var procLock sync.Mutex

// ponytail: in-process lock only on platforms that are neither unix nor windows (plan9, wasm).
func (s *Store) Lock() (func(), error) {
	procLock.Lock()
	return procLock.Unlock, nil
}
