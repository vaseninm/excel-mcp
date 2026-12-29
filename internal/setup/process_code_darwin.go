package setup

import (
	"syscall"
	"unsafe"
)

const (
	sysCsops   = 169
	csOpsHash  = 5 // CS_OPS_CDHASH
	codeHashes = 20
)

// processCodeHash is the code directory hash the kernel validated for a running
// process. It fails for an unsigned program and for another user's process.
func processCodeHash(processID int) ([codeHashes]byte, error) {
	var hash [codeHashes]byte
	_, _, code := syscall.Syscall6(sysCsops, uintptr(processID), csOpsHash, uintptr(unsafe.Pointer(&hash)), codeHashes, 0, 0)
	if code != 0 {
		return hash, code
	}
	if hash == ([codeHashes]byte{}) {
		return hash, ErrUnsupportedPlatform
	}
	return hash, nil
}
