package logicalfile

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/aileron-projects/go-tester"
)

func TestGzipCompressFile(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	srcFile := tmp + "/test.txt"
	dstFile := tmp + "/compressed.gz"

	testCases := map[string]struct {
		src, dst string
		level    int
		err      error
	}{
		"invalid src":            {src: "not-found", dst: dstFile, level: gzip.BestSpeed, err: errors.New("dummy")},
		"invalid dst":            {src: srcFile, dst: "invalid-\x00", level: gzip.BestSpeed, err: errors.New("dummy")},
		"src=dst no compression": {src: srcFile, dst: srcFile, level: gzip.NoCompression},
		"src=dst":                {src: srcFile, dst: srcFile, level: gzip.HuffmanOnly, err: ErrInplace},
		"no compression":         {src: srcFile, dst: dstFile, level: gzip.NoCompression},
		"huffman only":           {src: srcFile, dst: dstFile, level: gzip.HuffmanOnly},
		"best compression":       {src: srcFile, dst: dstFile, level: gzip.BestCompression},
	}
	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			os.Remove(dstFile)
			os.Remove(srcFile)
			os.WriteFile(srcFile, []byte("testdata"), os.ModePerm)

			err := gzipCompressFile(tc.src, tc.dst, tc.level)
			if tc.err != nil {
				// Currently we only check if the error is nil or not because the PathError
				// contains platform dependent errors.
				tester.AssertEqual(t, true, err != nil)
				return
			}
			tester.AssertEqual(t, nil, err)
			b, err := os.ReadFile(tc.dst)
			tester.AssertEqual(t, nil, err)
			var r io.Reader
			if tc.level == gzip.NoCompression {
				r = bytes.NewReader(b)
			} else {
				r, _ = gzip.NewReader(bytes.NewReader(b))
			}
			bb, _ := io.ReadAll(r)
			tester.AssertEqual(t, "testdata", string(bb))
		})
	}
}

// errFailingFile is the error that failingFile returns from the method
// configured to fail. Tests check it with errors.Is to make sure that
// gzipCompressFileWith returns the error as it is.
var errFailingFile = errors.New("failing file: intended error")

// failingFile is a dst file for gzipCompressFileWith that fails on purpose.
// It writes to a real file so that tests can check that the file is removed.
type failingFile struct {
	*os.File
	failWriteAt int  // Write fails from the n-th call (1-based). Zero means never.
	failSync    bool // Sync fails if true.
	failClose   bool // Close fails if true. The real file is closed anyway.
	writes      int  // writes is the number of Write calls.
}

func (f *failingFile) Write(b []byte) (int, error) {
	f.writes++
	if f.failWriteAt > 0 && f.writes >= f.failWriteAt {
		return 0, errFailingFile
	}
	return f.File.Write(b)
}

func (f *failingFile) Sync() error {
	if f.failSync {
		return errFailingFile
	}
	return f.File.Sync()
}

func (f *failingFile) Close() error {
	err := f.File.Close()
	if f.failClose {
		return errFailingFile
	}
	return err
}

// TestGzipCompressFile_dstError checks that no data is lost
// when writing the dst file fails, for example because the disk is full.
// In every case, gzipCompressFileWith must return the error,
// keep the src file and remove the incomplete dst file.
func TestGzipCompressFile_dstError(t *testing.T) {
	t.Parallel()

	testCases := map[string]*failingFile{
		// The gzip writer writes the header at the first Write,
		// so the error is returned while io.CopyBuffer is running.
		"fail at write": {failWriteAt: 1},
		// The small src data stays in the buffer of the gzip writer during the copy.
		// Only the header is written (1st Write). The data and the footer are
		// written when gw.Close() flushes them (2nd Write), which fails.
		"fail at gzip close": {failWriteAt: 2},
		// The data is written but cannot be flushed to the disk.
		"fail at sync": {failSync: true},
		// The data is written but closing dst fails.
		"fail at close": {failClose: true},
	}
	for name, ff := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tmp := t.TempDir()
			src := filepath.Join(tmp, "test.log")
			dst := filepath.Join(tmp, "test.log.gz")
			tester.AssertEqual(t, nil, os.WriteFile(src, []byte("testdata"), 0o600))

			// Create the real dst file and wrap it with failingFile.
			create := func(name string) (writeSyncCloser, error) {
				f, err := createFile(name)
				if err != nil {
					return nil, err
				}
				ff.File = f.(*os.File)
				return ff, nil
			}
			err := gzipCompressFileWith(src, dst, gzip.BestSpeed, create)
			tester.AssertEqual(t, true, errors.Is(err, errFailingFile))

			// src must be kept with its content, so that it can be archived again later.
			b, err := os.ReadFile(src)
			tester.AssertEqual(t, nil, err)
			tester.AssertEqual(t, "testdata", string(b))
			// The incomplete dst must be removed, so that a broken archive is not left.
			_, err = os.Stat(dst)
			tester.AssertEqual(t, true, os.IsNotExist(err))
		})
	}
}

func TestCreateFile(t *testing.T) {
	t.Parallel()
	t.Run("file permission", func(t *testing.T) {
		// The gzip archive must not have the execute bits.
		path := filepath.Join(t.TempDir(), "test.log.gz")
		f, err := createFile(path)
		tester.AssertEqual(t, nil, err)
		defer func() { _ = f.Close() }()
		assertFilePerm(t, path)
	})
}

func TestReplaceCompressor(t *testing.T) {
	ext, compress := compressExt, compressFile
	defer func() {
		compressExt, compressFile = ext, compress
	}()

	dummyFunc := func(src, dst string, lv int) error {
		return errors.New(src + dst)
	}

	t.Run("empty ext", func(t *testing.T) {
		err := ReplaceCompressor("", dummyFunc)
		tester.AssertEqual(t, ErrEmptyExt, err)
	})
	t.Run("nil func", func(t *testing.T) {
		err := ReplaceCompressor(".zst", nil)
		tester.AssertEqual(t, ErrNilFunc, err)
	})
	t.Run("replace", func(t *testing.T) {
		err := ReplaceCompressor(".zst", dummyFunc)
		tester.AssertEqual(t, nil, err)
		tester.AssertEqual(t, compressExt, ".zst")
		err = compressFile("src", "dst", 0)
		tester.AssertDeepEqual(t, "srcdst", err.Error())
	})
}
