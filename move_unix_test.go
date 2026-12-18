//go:build unix

package logicalfile

import "syscall"

// errCrossDevice is the error that os.Rename returns
// when the source and the destination are on different file systems.
var errCrossDevice error = syscall.EXDEV
