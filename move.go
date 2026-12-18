package logicalfile

import (
	"io"
	"os"
)

// moveFile moves the src file to dst.
// It uses [os.Rename], which only changes the file name and is fast.
// If src and dst are on different file systems, where [os.Rename] always fails,
// it falls back to copying src to dst and removing src. See [copyAndRemove].
func moveFile(src, dst string) error {
	// The actual implementation is in moveFileWith.
	// It is split only so that tests can replace os.Rename.
	return moveFileWith(src, dst, os.Rename)
}

// moveFileWith is the same as [moveFile]
// except that the file is renamed with the rename function.
//
// The rename parameter exists only for testing.
// Production code must call [moveFile], which passes [os.Rename].
// Tests pass a rename function that returns a cross-device error,
// to check the fallback without preparing two file systems.
func moveFileWith(src, dst string, rename func(src, dst string) error) error {
	err := rename(src, dst)
	if err == nil || !isCrossDevice(err) {
		return err
	}
	return copyAndRemove(src, dst)
}

// copyAndRemove copies the src file to dst and removes src.
// dst is created with [os.ModePerm] and the umask, in the same way as
// the other files that this package creates.
// If dst already exists, it is overwritten as [os.Rename] does.
//
// src is removed only after dst has been completely written and synced to the disk.
// If copying fails, dst is removed and src is left as it is.
// Even if the process crashes while copying, src is kept and is copied again
// by the next archiving, which overwrites the incomplete dst.
func copyAndRemove(src, dst string) (err error) {
	srcFile, err := os.OpenFile(src, os.O_RDONLY, 0) // Open src as read-only.
	if err != nil {
		return err
	}
	// Close src if returning early. On success, src has already been closed
	// below and closing it again only returns an error, which is ignored.
	defer func() { _ = srcFile.Close() }()

	dstFile, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.ModePerm)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			// Remove the incomplete dst file. src is kept.
			// Closing an already closed file only returns an error, which is ignored.
			_ = dstFile.Close()
			_ = os.Remove(dst)
		}
	}()

	if _, err = io.CopyBuffer(dstFile, srcFile, make([]byte, 1024<<10)); err != nil {
		return err
	}
	// Make sure that dst is written to the disk before removing src.
	if err = dstFile.Sync(); err != nil {
		return err
	}
	if err = dstFile.Close(); err != nil {
		return err
	}
	if err = srcFile.Close(); err != nil {
		return err
	}
	// If removing src fails, both src and dst exist. No data is lost.
	// src is archived again by the next archiving and dst is overwritten.
	return os.Remove(src)
}
