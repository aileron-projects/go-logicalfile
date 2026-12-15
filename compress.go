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
// src is removed after the compression has finished successfully.
// If level is gzip.NoCompression, src is renamed to dst without compression
// (nothing is done when src == dst).
// If src == dst and level is not gzip.NoCompression, it returns [ErrInplace].
// level is clamped to the range from gzip.HuffmanOnly to gzip.BestCompression.
// See also [compress/gzip].
func gzipCompressFile(src, dst string, level int) error {
	if src == dst {
		if level == gzip.NoCompression {
			return nil
		} else {
			return ErrInplace
		}
	}
	if level == gzip.NoCompression {
		return os.Rename(src, dst)
	}

	srcFile, err := os.OpenFile(src, os.O_RDONLY, os.ModePerm)
	if err != nil {
		return err
	}
	defer srcFile.Close()

	dstFile, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.ModePerm)
	if err != nil {
		return err
	}
	defer dstFile.Close()

	level = max(gzip.HuffmanOnly, min(level, gzip.BestCompression))
	gw, _ := gzip.NewWriterLevel(dstFile, level)
	defer gw.Close()

	if _, err := io.CopyBuffer(gw, srcFile, make([]byte, 1024<<10)); err != nil {
		return err
	}
	if err := srcFile.Close(); err != nil { // Close and remove the source file.
		return err
	}
	if err := os.Remove(src); err != nil {
		return err
	}
	return nil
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
