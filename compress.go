package logicalfile

import (
	"compress/gzip"
	"io"
	"os"
)

var (
	compressExt  = ".gz"
	compressFile = gzipCompressFile
)

// gzipCompressFile compresses the src file into the dst file.
// src is removed only after dst has been completely written and closed.
// If the compression fails, dst is removed and src is left as it is.
// If level is gzip.NoCompression, src is renamed to dst without compression
// (nothing is done when src == dst).
// If src == dst and level is not gzip.NoCompression, it returns [ErrInplace].
// level is clamped to the range from gzip.HuffmanOnly to gzip.BestCompression.
// See also [compress/gzip].
func gzipCompressFile(src, dst string, level int) error {
	// The actual implementation is in gzipCompressFileWith.
	// It is split only so that tests can replace the dst file.
	return gzipCompressFileWith(src, dst, level, createFile)
}

// writeSyncCloser is the destination of the compressed data.
// [*os.File] implements it.
//
// This interface exists only for testing. Production code always uses
// [*os.File] created by [createFile]. Tests use a fake implementation
// whose Write, Sync or Close fails, to check the error handling
// of [gzipCompressFileWith]. See TestGzipCompressFile_dstError.
type writeSyncCloser interface {
	io.Writer
	Sync() error
	Close() error
}

// createFile creates the named file for writing.
// If the file already exists, it is truncated.
// It is the create function that [gzipCompressFile] passes to [gzipCompressFileWith].
func createFile(name string) (writeSyncCloser, error) {
	return os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.ModePerm)
}

// gzipCompressFileWith is the same as [gzipCompressFile]
// except that the dst file is created with the create function.
//
// The create parameter exists only for testing.
// Production code must call [gzipCompressFile], which passes [createFile].
// Tests pass a create function that returns a failing file,
// to simulate errors such as a full disk without a real disk.
func gzipCompressFileWith(src, dst string, level int, create func(string) (writeSyncCloser, error)) (err error) {
	if src == dst {
		if level == gzip.NoCompression {
			return nil
		}
		return ErrInplace
	}
	if level == gzip.NoCompression {
		return os.Rename(src, dst)
	}

	srcFile, err := os.OpenFile(src, os.O_RDONLY, 0) // Open src as read-only.
	if err != nil {
		return err
	}
	defer srcFile.Close()

	dstFile, err := create(dst)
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

	level = max(gzip.HuffmanOnly, min(level, gzip.BestCompression))
	gw, _ := gzip.NewWriterLevel(dstFile, level)
	if _, err = io.CopyBuffer(gw, srcFile, make([]byte, 1024<<10)); err != nil {
		return err
	}
	// Flush the remaining data and write the gzip footer.
	if err = gw.Close(); err != nil {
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
	return os.Remove(src)
}

// ReplaceCompressor replaces the default compression method (gzip).
// It changes the global state, so it affects all logical files.
// ext is the file extension of compressed files, such as ".gz". It must not be empty.
// compress is the function that compresses the src file into the dst file
// with the given level. It must not be nil.
func ReplaceCompressor(ext string, compress func(src, dst string, level int) error) error {
	if ext == "" {
		return ErrEmptyExt
	}
	if compress == nil {
		return ErrNilFunc
	}
	compressExt = ext
	compressFile = compress
	return nil
}
