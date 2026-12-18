//go:build unix

package logicalfile

import (
	"errors"
	"syscall"
)

// isCrossDevice reports whether the err is returned by [os.Rename]
// because the source and the destination are on different file systems.
func isCrossDevice(err error) bool {
	return errors.Is(err, syscall.EXDEV)
}
