//go:build windows

package workflow

import (
	"errors"
	"math"

	"golang.org/x/sys/windows"
)

// pidAlive keeps the lock whenever the owner cannot be checked safely.
func pidAlive(pid int) bool {
	if pid <= 0 || uint64(pid) > math.MaxUint32 {
		return true
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		// A missing PID yields ERROR_INVALID_PARAMETER. Access denied and
		// other failures do not establish that the owner has exited.
		return !errors.Is(err, windows.ERROR_INVALID_PARAMETER)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	// An exited process can still have a handle held by another process.
	status, err := windows.WaitForSingleObject(h, 0)
	return err != nil || status != windows.WAIT_OBJECT_0
}
