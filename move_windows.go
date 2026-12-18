package logicalfile

import (
	"errors"
	"syscall"
)

// errNotSameDevice is ERROR_NOT_SAME_DEVICE of Windows.
// [os.Rename] returns it when the source and the destination are on different drives.
// The syscall package does not define it, so it is defined here
// to avoid depending on golang.org/x/sys/windows.
const errNotSameDevice = syscall.Errno(17)

// isCrossDevice reports whether the err is returned by [os.Rename]
// because the source and the destination are on different drives.
func isCrossDevice(err error) bool {
	return errors.Is(err, errNotSameDevice)
}
