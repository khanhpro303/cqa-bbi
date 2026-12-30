//go:build !darwin

package sandbox

import "syscall"

// limitMemory bounds the data this process, and each program it starts, may
// allocate.
func limitMemory() error {
	return syscall.Setrlimit(syscall.RLIMIT_DATA, &syscall.Rlimit{Cur: memoryBytes, Max: memoryBytes})
}
