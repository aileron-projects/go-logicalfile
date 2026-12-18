//go:build !unix && !windows

package logicalfile

// isCrossDevice always returns false on platforms other than unix and windows,
// so the fallback to copying is not used there.
func isCrossDevice(err error) bool {
	return false
}
