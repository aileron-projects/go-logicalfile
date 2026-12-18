//go:build unix || windows

package logicalfile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/aileron-projects/go-tester"
)

func TestIsCrossDevice(t *testing.T) {
	t.Parallel()
	testCases := map[string]struct {
		err  error
		want bool
	}{
		"cross device":         {err: errCrossDevice, want: true},
		"wrapped cross device": {err: &os.LinkError{Op: "rename", Old: "a", New: "b", Err: errCrossDevice}, want: true},
		"other error":          {err: &os.LinkError{Op: "rename", Old: "a", New: "b", Err: os.ErrNotExist}, want: false},
		"nil":                  {err: nil, want: false},
	}
	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			tester.AssertEqual(t, tc.want, isCrossDevice(tc.err))
		})
	}
}

// TestMoveFileWith checks that moveFileWith falls back to copying
// only when the rename fails because of different file systems.
// Instead of preparing two file systems, the rename function is replaced
// with a function that returns the error.
func TestMoveFileWith(t *testing.T) {
	t.Parallel()
	errOther := errors.New("other error")
	testCases := map[string]struct {
		renameErr error // The error that the rename function returns. nil means the real os.Rename.
		wantErr   error
		moved     bool // If true, src must be moved to dst. Otherwise, src must be kept.
	}{
		"rename succeeds":       {renameErr: nil, moved: true},
		"cross device, copied":  {renameErr: &os.LinkError{Op: "rename", Err: errCrossDevice}, moved: true},
		"other error, returned": {renameErr: errOther, wantErr: errOther, moved: false},
	}
	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			src := filepath.Join(dir, "src.log")
			dst := filepath.Join(dir, "dst.log")
			tester.AssertEqual(t, nil, os.WriteFile(src, []byte("testdata"), 0o640))

			rename := os.Rename
			if tc.renameErr != nil {
				rename = func(_, _ string) error { return tc.renameErr }
			}
			err := moveFileWith(src, dst, rename)
			tester.AssertEqual(t, tc.wantErr, err)

			_, srcErr := os.Stat(src)
			b, dstErr := os.ReadFile(dst)
			if tc.moved {
				tester.AssertEqual(t, true, os.IsNotExist(srcErr)) // src is removed.
				tester.AssertEqual(t, nil, dstErr)
				tester.AssertEqual(t, "testdata", string(b))
			} else {
				tester.AssertEqual(t, nil, srcErr)                 // src is kept.
				tester.AssertEqual(t, true, os.IsNotExist(dstErr)) // dst is not created.
			}
			// No other file is left.
			entries, err := os.ReadDir(dir)
			tester.AssertEqual(t, nil, err)
			tester.AssertEqual(t, 1, len(entries))
		})
	}
}

func TestCopyAndRemove(t *testing.T) {
	t.Parallel()
	t.Run("success", func(t *testing.T) {
		t.Parallel()
		srcDir, dstDir := t.TempDir(), t.TempDir()
		src := filepath.Join(srcDir, "test.log")
		dst := filepath.Join(dstDir, "test.1.log")
		tester.AssertEqual(t, nil, os.WriteFile(src, []byte("testdata"), 0o640))

		tester.AssertEqual(t, nil, copyAndRemove(src, dst))

		_, err := os.Stat(src)
		tester.AssertEqual(t, true, os.IsNotExist(err)) // src is removed.
		b, err := os.ReadFile(dst)
		tester.AssertEqual(t, nil, err)
		tester.AssertEqual(t, "testdata", string(b))
		entries, err := os.ReadDir(dstDir)
		tester.AssertEqual(t, nil, err)
		tester.AssertEqual(t, 1, len(entries)) // No other file is left.
		assertFilePerm(t, dst)                 // dst must not have the execute bits.
	})
	t.Run("src not found", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		err := copyAndRemove(filepath.Join(dir, "not-found.log"), filepath.Join(dir, "dst.log"))
		tester.AssertEqual(t, true, os.IsNotExist(err))
		entries, err := os.ReadDir(dir)
		tester.AssertEqual(t, nil, err)
		tester.AssertEqual(t, 0, len(entries)) // dst is not created.
	})
	t.Run("dst dir not found", func(t *testing.T) {
		t.Parallel()
		srcDir := t.TempDir()
		src := filepath.Join(srcDir, "test.log")
		tester.AssertEqual(t, nil, os.WriteFile(src, []byte("testdata"), 0o640))
		err := copyAndRemove(src, filepath.Join(t.TempDir(), "not-found", "dst.log"))
		tester.AssertEqual(t, true, err != nil)
		b, err := os.ReadFile(src)
		tester.AssertEqual(t, nil, err) // src is kept.
		tester.AssertEqual(t, "testdata", string(b))
	})
}
