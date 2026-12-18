package logicalfile

import (
	"compress/gzip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aileron-projects/go-tester"
)

func TestNewManager(t *testing.T) {
	t.Parallel()
	t.Run("empty", func(t *testing.T) {
		_, err := newManager(ManagerConfig{})
		want := &Error{
			Op:  OpNewManager,
			Msg: "Pattern must not be empty",
		}
		tester.AssertEqualErr(t, want, err)
	})
	t.Run("ActiveFile contains directory", func(t *testing.T) {
		_, err := newManager(ManagerConfig{
			ActiveFile: "foo/bar.txt",
		})
		want := &Error{
			Op:  OpNewManager,
			Msg: "ActiveFile must not contain directories",
		}
		tester.AssertEqualErr(t, want, err)
	})
	t.Run("Pattern contains directory", func(t *testing.T) {
		_, err := newManager(ManagerConfig{
			Pattern: "foo/bar.txt",
		})
		want := &Error{
			Op:  OpNewManager,
			Msg: "Pattern must not contain directories",
		}
		tester.AssertEqualErr(t, want, err)
	})
	t.Run("ActiveFile contains invalid format specifier", func(t *testing.T) {
		_, err := newManager(ManagerConfig{
			ActiveFile: "test.%x.txt",
		})
		want := &Error{
			Op:  OpNewManager,
			Msg: "invalid active file pattern",
		}
		tester.AssertEqualErr(t, want, err)
	})
	t.Run("no format specifier", func(t *testing.T) {
		got, err := newManager(ManagerConfig{
			Pattern: "test.log",
		})
		tester.AssertEqual(t, nil, err)
		want := &manager{
			srcDir:      ".",
			dstDir:      ".",
			pattern:     "test.%i.log",
			activeFiles: map[string]struct{}{},
		}
		want.lastTime = got.lastTime // lastTime is the current time.
		tester.AssertDeepEqual(t, want, got)
	})
	t.Run("pattern", func(t *testing.T) {
		// ".%i" is inserted when no time or index specifier is found.
		// %i is replaced with %I when the pattern has a time but no date.
		testCases := map[string]struct {
			pattern, want string
		}{
			"no spec":             {"test.log", "test.%i.log"},
			"fixed values only":   {"test.%p.log", "test." + strconv.Itoa(os.Getpid()) + ".%i.log"},
			"index":               {"test.%i.log", "test.%i.log"},
			"serial":              {"test.%I.log", "test.%I.log"},
			"date and index":      {"test.%Y%M%D.%i.log", "test.%Y%M%D.%i.log"},
			"date time and index": {"test.%Y%M%D%h%m%s.%i.log", "test.%Y%M%D%h%m%s.%i.log"},
			"unix and index":      {"test.%u.%i.log", "test.%u.%i.log"},
			"unix and hour":       {"test.%h.%u.%i.log", "test.%h.%u.%i.log"},
			"time and index":      {"test.%h%m.%i.log", "test.%h%m.%I.log"},
			"no year and index":   {"test.%M%D.%i.log", "test.%M%D.%I.log"},
			"time only":           {"test.%h%m.log", "test.%h%m.log"},
			"time and both":       {"test.%h.%I.%i.log", "test.%h.%I.%i.log"},
		}
		for name, tc := range testCases {
			t.Run(name, func(t *testing.T) {
				got, err := newManager(ManagerConfig{DstDir: t.TempDir(), Pattern: tc.pattern})
				tester.AssertEqual(t, nil, err)
				tester.AssertEqual(t, tc.want, got.pattern)
			})
		}
	})
	t.Run("config fields", func(t *testing.T) {
		// All fields of ManagerConfig must be passed to the manager.
		srcDir := t.TempDir()
		dstDir := t.TempDir()
		got, err := newManager(ManagerConfig{
			MaxAge:        time.Hour,
			MaxHistory:    3,
			MaxTotalBytes: 1000,
			CompressLv:    gzip.BestSpeed,
			SrcDir:        srcDir,
			DstDir:        dstDir,
			Pattern:       "test.%Y%M%D.%i.log",
			ActiveFile:    "test.log",
		})
		tester.AssertEqual(t, nil, err)
		want := &manager{
			maxAge:      time.Hour,
			maxHistory:  3,
			maxTotal:    1000,
			compressLv:  gzip.BestSpeed,
			srcDir:      srcDir,
			dstDir:      dstDir,
			pattern:     "test.%Y%M%D.%i.log",
			activeFile:  "test.log",
			activeFiles: map[string]struct{}{},
		}
		want.lastTime = got.lastTime // lastTime is the current time.
		tester.AssertDeepEqual(t, want, got)
	})
	t.Run("invalid format specifier", func(t *testing.T) {
		_, err := newManager(ManagerConfig{
			Pattern: "test.%x.log",
		})
		want := &Error{Op: OpNewManager, Msg: "invalid pattern"}
		tester.AssertEqualErr(t, want, err)
	})
	t.Run("internal format specifier", func(t *testing.T) {
		// %_ is only for internal use.
		_, err := newManager(ManagerConfig{
			Pattern: "test%_.log",
		})
		want := &Error{Op: OpNewManager, Msg: "invalid pattern"}
		tester.AssertEqualErr(t, want, err)
	})
	t.Run("src dir create error", func(t *testing.T) {
		_, err := newManager(ManagerConfig{
			SrcDir:  "src-\x00",
			Pattern: "test.log",
		})
		want := &Error{Op: OpNewManager, Msg: "failed to create source directory"}
		tester.AssertEqualErr(t, want, err)
	})
	t.Run("dst dir create error", func(t *testing.T) {
		_, err := newManager(ManagerConfig{
			SrcDir:  t.TempDir(),
			DstDir:  "dst-\x00",
			Pattern: "test.log",
		})
		want := &Error{Op: OpNewManager, Msg: "failed to create destination directory"}
		tester.AssertEqualErr(t, want, err)
	})
}

func TestManager_Get(t *testing.T) {
	t.Parallel()
	t.Run("active name only", func(t *testing.T) {
		tmp := t.TempDir()
		srcDir, dstDir := filepath.Join(tmp, "src"), filepath.Join(tmp, "dst")
		os.MkdirAll(srcDir, os.ModePerm)
		os.MkdirAll(dstDir, os.ModePerm)
		m := &manager{
			srcDir:      srcDir,
			dstDir:      dstDir,
			activeFile:  "active.log",
			activeFiles: map[string]struct{}{},
		}
		w, n, err := m.Get()
		tester.AssertEqual(t, nil, err)
		tester.AssertEqual(t, 0, n)
		f := w.(*os.File)
		tester.AssertEqual(t, filepath.Join(srcDir, "active.log"), f.Name())
		f.Close()
	})
	t.Run("active and archive name", func(t *testing.T) {
		tmp := t.TempDir()
		srcDir, dstDir := filepath.Join(tmp, "src"), filepath.Join(tmp, "dst")
		os.MkdirAll(srcDir, os.ModePerm)
		os.MkdirAll(dstDir, os.ModePerm)
		m := &manager{
			srcDir:      srcDir,
			dstDir:      dstDir,
			pattern:     "active.%i.log",
			activeFile:  "active.log",
			activeFiles: map[string]struct{}{},
		}
		w, n, err := m.Get()
		tester.AssertEqual(t, nil, err)
		tester.AssertEqual(t, 0, n)
		f := w.(*os.File)
		tester.AssertEqual(t, filepath.Join(srcDir, "active.log"), f.Name())
		f.Close()
	})
	t.Run("archive name only", func(t *testing.T) {
		tmp := t.TempDir()
		srcDir, dstDir := filepath.Join(tmp, "src"), filepath.Join(tmp, "dst")
		os.MkdirAll(srcDir, os.ModePerm)
		os.MkdirAll(dstDir, os.ModePerm)
		m := &manager{
			srcDir:      srcDir,
			dstDir:      dstDir,
			pattern:     "archive.%i.log",
			activeFiles: map[string]struct{}{},
		}
		w, n, err := m.Get()
		tester.AssertEqual(t, nil, err)
		tester.AssertEqual(t, 0, n)
		f := w.(*os.File)
		tester.AssertEqual(t, filepath.Join(srcDir, "archive.1.log"), f.Name())
		f.Close()
	})
	t.Run("file permission", func(t *testing.T) {
		// The active file must not have the execute bits.
		tmp := t.TempDir()
		m := &manager{
			srcDir:      tmp,
			dstDir:      tmp,
			pattern:     "test.%i.log",
			activeFile:  "test.log",
			activeFiles: map[string]struct{}{},
		}
		w, _, err := m.Get()
		tester.AssertEqual(t, nil, err)
		defer func() { _ = w.(*os.File).Close() }()
		assertFilePerm(t, filepath.Join(tmp, "test.log"))
	})
	t.Run("open file error", func(t *testing.T) {
		tmp := t.TempDir()
		srcDir, dstDir := filepath.Join(tmp, "src"), filepath.Join(tmp, "dst")
		m := &manager{
			srcDir:     srcDir,
			dstDir:     dstDir,
			activeFile: "active.log",
		}
		w, n, err := m.Get()
		tester.AssertEqual(t, true, err != nil)
		tester.AssertEqual(t, nil, w)
		tester.AssertEqual(t, 0, n)
	})
}

func TestManager_Put(t *testing.T) {
	t.Parallel()
	t.Run("temporary file not overwritten", func(t *testing.T) {
		// Temporary files that have not been archived yet must not be
		// overwritten, for example when the file is rotated twice in a second.
		// The temporary files for the next few seconds are created
		// so that the test does not depend on the time of Put.
		srcDir, dstDir := t.TempDir(), t.TempDir()
		now := time.Now().Unix()
		for i := range int64(4) {
			writeTestFile(t, filepath.Join(srcDir, "test.log.tmp-"+strconv.FormatInt(now+i, 10)), "old")
		}
		m := &manager{
			srcDir:      srcDir,
			dstDir:      dstDir,
			pattern:     "test.log",
			activeFile:  "test.log",
			activeFiles: map[string]struct{}{},
			handleError: func(err error) { t.Error(err) }, // No error is expected.
		}
		w, _, err := m.Get()
		tester.AssertEqual(t, nil, err)
		_, _ = w.Write([]byte("new"))
		tester.AssertEqual(t, nil, m.Put(w))
		m.Wait()
		// All the 5 files are archived with "_n" suffixes.
		got := readTestFiles(t, dstDir)
		slices.Sort(got)
		tester.AssertDeepEqual(t, []string{"new", "old", "old", "old", "old"}, got)
	})
	t.Run("active name used", func(t *testing.T) {
		tmp := t.TempDir()
		m := &manager{
			srcDir:      tmp,
			dstDir:      tmp,
			pattern:     "test.%i.log",
			activeFile:  "test.log",
			activeFiles: map[string]struct{}{},
			handleError: func(err error) { t.Error(err) }, // No error is expected.
		}
		w, _, err := m.Get()
		tester.AssertEqual(t, nil, err)
		_, err = os.Stat(filepath.Join(tmp, "test.log"))
		tester.AssertEqual(t, nil, err)
		err = m.Put(w)
		tester.AssertEqual(t, nil, err)
		m.Wait()
		_, err = os.Stat(filepath.Join(tmp, "test.1.log"))
		tester.AssertEqual(t, nil, err)
	})
	t.Run("archive name only", func(t *testing.T) {
		tmp := t.TempDir()
		m := &manager{
			srcDir:      tmp,
			dstDir:      tmp,
			pattern:     "test.%i.log",
			activeFiles: map[string]struct{}{},
			handleError: func(err error) { t.Error(err) }, // No error is expected.
		}
		w, _, err := m.Get()
		tester.AssertEqual(t, nil, err)
		_, err = os.Stat(filepath.Join(tmp, "test.1.log"))
		tester.AssertEqual(t, nil, err)
		err = m.Put(w)
		tester.AssertEqual(t, nil, err)
		m.Wait()
		_, err = os.Stat(filepath.Join(tmp, "test.1.log"))
		tester.AssertEqual(t, nil, err)
	})
	t.Run("background error", func(t *testing.T) {
		// Errors in the background tasks spawned by Put
		// must be passed to handleError instead of being ignored.
		srcDir := t.TempDir()
		dstDir := filepath.Join(t.TempDir(), "dst")
		var mu sync.Mutex
		var errs []error
		m := &manager{
			srcDir:      srcDir,
			dstDir:      dstDir, // Does not exist, so archiving fails.
			pattern:     "test.%i.log",
			activeFile:  "test.log",
			activeFiles: map[string]struct{}{},
			handleError: func(err error) {
				mu.Lock()
				defer mu.Unlock()
				errs = append(errs, err)
			},
		}
		w, _, err := m.Get()
		tester.AssertEqual(t, nil, err)
		err = m.Put(w)
		tester.AssertEqual(t, nil, err) // Put itself succeeds.
		m.Wait()

		mu.Lock()
		defer mu.Unlock()
		// archiveFiles fails to move the file to dstDir,
		// and manageArchives fails to list the files in dstDir.
		tester.AssertEqual(t, 2, len(errs))
		tester.AssertEqual(t, OpArchive, errs[0].(*Error).Op)
		tester.AssertEqual(t, OpListFiles, errs[1].(*Error).Op)
	})
	t.Run("close error", func(t *testing.T) {
		tmp := t.TempDir()
		m := &manager{
			srcDir:      tmp,
			dstDir:      tmp,
			pattern:     "test.%i.log",
			activeFiles: map[string]struct{}{},
			handleError: func(err error) { t.Error(err) }, // No error is expected.
		}
		w, _, err := m.Get()
		tester.AssertEqual(t, nil, err)
		f := w.(*os.File)
		f.Close()
		err = m.Put(w)
		tester.AssertEqual(t, true, err != nil) // already closed
	})
}

func TestManager_manageArchives(t *testing.T) {
	t.Parallel()
	t.Run("no files", func(t *testing.T) {
		srcDir := t.TempDir()
		dstDir := t.TempDir()
		m := &manager{
			srcDir:     srcDir,
			dstDir:     dstDir,
			pattern:    "test.%i.log",
			compressLv: 0,
		}
		err := m.manageArchives()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := []string{}
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("maxAge", func(t *testing.T) {
		dstDir := t.TempDir()
		now := time.Now()
		testFiles := []string{
			"test." + ageUnix(now, 50*time.Second) + ".log", // older
			"test." + ageUnix(now, 40*time.Second) + ".log",
			"test." + ageUnix(now, 30*time.Second) + ".log",
			"test." + ageUnix(now, 20*time.Second) + ".log",
			"test." + ageUnix(now, 10*time.Second) + ".log", // newer
		}
		createTestFiles(t, dstDir, testFiles)
		m := &manager{
			dstDir:  dstDir,
			pattern: "test.%u.log",
			maxAge:  35 * time.Second,
		}
		err := m.manageArchives()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := testFiles[2:]
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("maxAge remove all", func(t *testing.T) {
		dstDir := t.TempDir()
		now := time.Now()
		testFiles := []string{
			"test." + ageUnix(now, 50*time.Second) + ".log", // older
			"test." + ageUnix(now, 40*time.Second) + ".log",
			"test." + ageUnix(now, 30*time.Second) + ".log",
			"test." + ageUnix(now, 20*time.Second) + ".log",
			"test." + ageUnix(now, 10*time.Second) + ".log", // newer
		}
		createTestFiles(t, dstDir, testFiles)
		m := &manager{
			dstDir:  dstDir,
			pattern: "test.%u.log",
			maxAge:  5 * time.Second,
		}
		err := m.manageArchives()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := []string{}
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("maxAge with date", func(t *testing.T) {
		// The age is calculated from the date in the file name,
		// not from the modification time.
		// The file with an old date must be removed even if it was just created.
		dstDir := t.TempDir()
		today, _ := formatFileName("test.%Y%M%D.1.log", time.Now(), 0, 0)
		createTestFiles(t, dstDir, []string{"test.20200101.1.log", today})
		m := &manager{
			dstDir:  dstDir,
			pattern: "test.%Y%M%D.%i.log",
			maxAge:  48 * time.Hour, // The file of today is younger than 24 hours.
		}
		err := m.manageArchives()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		tester.AssertDeepEqual(t, []string{today}, archives)
	})
	t.Run("maxAge without date", func(t *testing.T) {
		// The time cannot be parsed because the Pattern has no date,
		// so the modification time is used. The new files must not be removed.
		dstDir := t.TempDir()
		testFiles := []string{"test.10-20-30.1.log", "test.10-20-31.2.log"}
		createTestFiles(t, dstDir, testFiles)
		m := &manager{
			dstDir:  dstDir,
			pattern: "test.%h-%m-%s.%i.log",
			maxAge:  time.Hour,
		}
		err := m.manageArchives()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		tester.AssertDeepEqual(t, testFiles, archives)
	})
	t.Run("maxAge remove none", func(t *testing.T) {
		dstDir := t.TempDir()
		now := time.Now()
		testFiles := []string{
			"test." + ageUnix(now, 50*time.Second) + ".log", // older
			"test." + ageUnix(now, 40*time.Second) + ".log",
			"test." + ageUnix(now, 30*time.Second) + ".log",
			"test." + ageUnix(now, 20*time.Second) + ".log",
			"test." + ageUnix(now, 10*time.Second) + ".log", // newer
		}
		createTestFiles(t, dstDir, testFiles)
		m := &manager{
			dstDir:  dstDir,
			pattern: "test.%u.log",
			maxAge:  60 * time.Second,
		}
		err := m.manageArchives()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := testFiles
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("maxHistory", func(t *testing.T) {
		dstDir := t.TempDir()
		testFiles := []string{
			"test.1.log", // older
			"test.2.log",
			"test.3.log",
			"test.4.log",
			"test.5.log", // newer
		}
		createTestFiles(t, dstDir, testFiles)
		m := &manager{
			dstDir:     dstDir,
			pattern:    "test.%i.log",
			maxHistory: 3,
		}
		err := m.manageArchives()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := testFiles[2:]
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("maxHistory remain 1", func(t *testing.T) {
		dstDir := t.TempDir()
		testFiles := []string{
			"test.1.log", // older
			"test.2.log",
			"test.3.log",
			"test.4.log",
			"test.5.log", // newer
		}
		createTestFiles(t, dstDir, testFiles)
		m := &manager{
			dstDir:     dstDir,
			pattern:    "test.%i.log",
			maxHistory: 1,
		}
		err := m.manageArchives()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := testFiles[4:]
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("maxTotal", func(t *testing.T) {
		dstDir := t.TempDir()
		testFiles := []string{ // all files have 100 bytes
			"test.1.log", // older
			"test.2.log",
			"test.3.log",
			"test.4.log",
			"test.5.log", // newer
		}
		createTestFiles(t, dstDir, testFiles)
		m := &manager{
			dstDir:   dstDir,
			pattern:  "test.%i.log",
			maxTotal: 300,
		}
		err := m.manageArchives()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := testFiles[2:]
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("maxTotal remove all", func(t *testing.T) {
		dstDir := t.TempDir()
		testFiles := []string{ // all files have 100 bytes
			"test.1.log", // older
			"test.2.log",
			"test.3.log",
			"test.4.log",
			"test.5.log", // newer
		}
		createTestFiles(t, dstDir, testFiles)
		m := &manager{
			dstDir:   dstDir,
			pattern:  "test.%i.log",
			maxTotal: 99,
		}
		err := m.manageArchives()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := []string{}
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("maxTotal removes all older files", func(t *testing.T) {
		// Once a file does not fit in maxTotal, it and all older files must be
		// removed, even if the older files are small enough to fit.
		dstDir := t.TempDir()
		sizes := map[string]int{ // test.4.log is the newest.
			"test.1.log": 10,
			"test.2.log": 10,
			"test.3.log": 80, // 30+80 > 100, so this and older files are removed.
			"test.4.log": 30,
		}
		// Use the same modification time for all files,
		// so that they are sorted only by the index.
		modTime := time.Now()
		for name, size := range sizes {
			path := filepath.Join(dstDir, name)
			tester.AssertEqual(t, nil, os.WriteFile(path, make([]byte, size), 0o600))
			tester.AssertEqual(t, nil, os.Chtimes(path, modTime, modTime))
		}
		m := &manager{
			dstDir:   dstDir,
			pattern:  "test.%i.log",
			maxTotal: 100,
		}
		err := m.manageArchives()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		tester.AssertDeepEqual(t, []string{"test.4.log"}, archives)
	})
	t.Run("modification time does not change the order", func(t *testing.T) {
		// The newest archive by the name has an old modification time,
		// for example because it was copied or touched.
		// It must not be removed as the oldest one.
		dstDir := t.TempDir()
		testFiles := []string{"test.1.log", "test.2.log", "test.3.log"}
		createTestFiles(t, dstDir, testFiles)
		old := time.Now().Add(-time.Hour)
		tester.AssertEqual(t, nil, os.Chtimes(filepath.Join(dstDir, "test.3.log"), old, old))
		m := &manager{
			dstDir:     dstDir,
			pattern:    "test.%i.log",
			maxHistory: 2,
		}
		err := m.manageArchives()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		tester.AssertDeepEqual(t, []string{"test.2.log", "test.3.log"}, archives)
	})
	t.Run("files with suffix", func(t *testing.T) {
		// Archives with "_n" suffixes are also managed,
		// including compressed ones whose "_n" is before ".log", not ".gz".
		// The file with a larger number is newer.
		for _, compressLv := range []int{0, gzip.BestSpeed} {
			cmpExt := ""
			if compressLv != 0 {
				cmpExt = compressExt
			}
			dstDir := t.TempDir()
			testFiles := []string{"test.20200101.log" + cmpExt, "test.20200101_1.log" + cmpExt, "test.20200101_2.log" + cmpExt}
			createTestFiles(t, dstDir, testFiles)
			m := &manager{
				dstDir:     dstDir,
				pattern:    "test.%Y%M%D.log",
				compressLv: compressLv,
				maxHistory: 2,
			}
			err := m.manageArchives()
			tester.AssertEqual(t, (*Error)(nil), err)
			archives := listTestFiles(t, dstDir)
			tester.AssertDeepEqual(t, testFiles[1:], archives)
		}
	})
	t.Run("compressed file", func(t *testing.T) {
		dstDir := t.TempDir()
		testFiles := []string{
			"test.1.log.gz", // older
			"test.2.log.gz",
			"test.3.log.gz",
			"test.4.log.gz",
			"test.5.log.gz", // newer
		}
		createTestFiles(t, dstDir, testFiles)
		m := &manager{
			dstDir:     dstDir,
			pattern:    "test.%i.log",
			compressLv: gzip.BestSpeed,
			maxHistory: 3,
		}
		err := m.manageArchives()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := testFiles[2:]
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("exclude file", func(t *testing.T) {
		dstDir := t.TempDir()
		testFiles := []string{
			"test.1.log", // older
			"test.2.log",
			"test.0.log", // should be excluded
			"test.3.log",
			"test.4.log",
			"test.5.log", // newer
		}
		createTestFiles(t, dstDir, testFiles)
		m := &manager{
			dstDir:      dstDir,
			pattern:     "test.%i.log",
			maxHistory:  3,
			activeFiles: map[string]struct{}{filepath.Join(dstDir, "test.0.log"): {}},
		}
		err := m.manageArchives()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := testFiles[2:]
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("listfile error", func(t *testing.T) {
		m := &manager{
			dstDir:  filepath.Join(t.TempDir(), "dst"), // does not exist
			pattern: "test.%i.log",
		}
		err := m.manageArchives()
		tester.AssertEqualErr(t, &Error{Op: OpListFiles}, err)
	})
}

func ageUnix(now time.Time, age time.Duration) string {
	unix := now.Unix() - int64(age.Seconds())
	return strconv.FormatInt(unix, 10)
}

func TestManager_archiveFiles(t *testing.T) {
	t.Parallel()
	t.Run("no files", func(t *testing.T) {
		srcDir := t.TempDir()
		dstDir := t.TempDir()
		m := &manager{
			srcDir:     srcDir,
			dstDir:     dstDir,
			pattern:    "test.%i.log",
			compressLv: 0,
		}
		err := m.archiveFiles()
		tester.AssertEqualErr(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := []string{}
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("src!=dst, no compression", func(t *testing.T) {
		srcDir := t.TempDir()
		dstDir := t.TempDir()
		testFiles := []string{
			"test.1.log.tmp-1789874230",
			"test.2.log.tmp-1789874240",
			"test.3.log.tmp-1789874330",
			"test.4.log.tmp-1789875230",
			"test.5.log.tmp-1789884230",
		}
		createTestFiles(t, srcDir, testFiles)
		m := &manager{
			srcDir:     srcDir,
			dstDir:     dstDir,
			pattern:    "test.%i.log",
			compressLv: 0,
		}
		err := m.archiveFiles()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := []string{
			"test.1.log",
			"test.2.log",
			"test.3.log",
			"test.4.log",
			"test.5.log",
		}
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("src!=dst, compression<0", func(t *testing.T) {
		srcDir := t.TempDir()
		dstDir := t.TempDir()
		testFiles := []string{
			"test.1.log.tmp-1789874230",
			"test.2.log.tmp-1789874240",
			"test.3.log.tmp-1789874330",
			"test.4.log.tmp-1789875230",
			"test.5.log.tmp-1789884230",
		}
		createTestFiles(t, srcDir, testFiles)
		m := &manager{
			srcDir:     srcDir,
			dstDir:     dstDir,
			pattern:    "test.%i.log",
			compressLv: gzip.HuffmanOnly, // -2
		}
		err := m.archiveFiles()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := []string{
			"test.1.log.gz",
			"test.2.log.gz",
			"test.3.log.gz",
			"test.4.log.gz",
			"test.5.log.gz",
		}
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("src!=dst, compression>0", func(t *testing.T) {
		srcDir := t.TempDir()
		dstDir := t.TempDir()
		testFiles := []string{
			"test.1.log.tmp-1789874230",
			"test.2.log.tmp-1789874240",
			"test.3.log.tmp-1789874330",
			"test.4.log.tmp-1789875230",
			"test.5.log.tmp-1789884230",
		}
		createTestFiles(t, srcDir, testFiles)
		m := &manager{
			srcDir:     srcDir,
			dstDir:     dstDir,
			pattern:    "test.%i.log",
			compressLv: gzip.BestCompression, // 9
		}
		err := m.archiveFiles()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := []string{
			"test.1.log.gz",
			"test.2.log.gz",
			"test.3.log.gz",
			"test.4.log.gz",
			"test.5.log.gz",
		}
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("src=dst, no compression", func(t *testing.T) {
		srcDir := t.TempDir()
		dstDir := srcDir
		testFiles := []string{
			"test.1.log.tmp-1789874230",
			"test.2.log.tmp-1789874240",
			"test.3.log.tmp-1789874330",
			"test.4.log.tmp-1789875230",
			"test.5.log.tmp-1789884230",
		}
		createTestFiles(t, srcDir, testFiles)
		m := &manager{
			srcDir:     srcDir,
			dstDir:     dstDir,
			pattern:    "test.%i.log",
			compressLv: 0,
		}
		err := m.archiveFiles()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := []string{
			"test.1.log",
			"test.2.log",
			"test.3.log",
			"test.4.log",
			"test.5.log",
		}
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("src=dst, compression<0", func(t *testing.T) {
		srcDir := t.TempDir()
		dstDir := srcDir
		testFiles := []string{
			"test.1.log.tmp-1789874230",
			"test.2.log.tmp-1789874240",
			"test.3.log.tmp-1789874330",
			"test.4.log.tmp-1789875230",
			"test.5.log.tmp-1789884230",
		}
		createTestFiles(t, srcDir, testFiles)
		m := &manager{
			srcDir:     srcDir,
			dstDir:     dstDir,
			pattern:    "test.%i.log",
			compressLv: gzip.HuffmanOnly, // -2
		}
		err := m.archiveFiles()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := []string{
			"test.1.log.gz",
			"test.2.log.gz",
			"test.3.log.gz",
			"test.4.log.gz",
			"test.5.log.gz",
		}
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("src=dst, compression>0", func(t *testing.T) {
		srcDir := t.TempDir()
		dstDir := srcDir
		testFiles := []string{
			"test.1.log.tmp-1789874230",
			"test.2.log.tmp-1789874240",
			"test.3.log.tmp-1789874330",
			"test.4.log.tmp-1789875230",
			"test.5.log.tmp-1789884230",
		}
		createTestFiles(t, srcDir, testFiles)
		m := &manager{
			srcDir:     srcDir,
			dstDir:     dstDir,
			pattern:    "test.%i.log",
			compressLv: gzip.BestCompression, // 9
		}
		err := m.archiveFiles()
		tester.AssertEqual(t, (*Error)(nil), err)
		archives := listTestFiles(t, dstDir)
		want := []string{
			"test.1.log.gz",
			"test.2.log.gz",
			"test.3.log.gz",
			"test.4.log.gz",
			"test.5.log.gz",
		}
		tester.AssertDeepEqual(t, want, archives)
	})
	t.Run("listfile error", func(t *testing.T) {
		tmp := t.TempDir()
		m := &manager{
			srcDir:  filepath.Join(tmp, "src"), // does not exist
			dstDir:  tmp,
			pattern: "test.%i.log",
		}
		err := m.archiveFiles()
		tester.AssertEqualErr(t, &Error{Op: OpListFiles}, err)
	})
	t.Run("compression error", func(t *testing.T) {
		srcDir := t.TempDir()
		dstDir := filepath.Join(t.TempDir(), "dst") // does not exist
		testFiles := []string{
			"test.1.log.tmp-1789874230",
			"test.2.log.tmp-1789874240",
		}
		createTestFiles(t, srcDir, testFiles)
		m := &manager{
			srcDir:     srcDir,
			dstDir:     dstDir,
			pattern:    "test.%i.log",
			compressLv: gzip.BestSpeed,
		}
		err := m.archiveFiles()
		tester.AssertEqualErr(t, &Error{Op: OpArchive}, err)
	})
	t.Run("same names", func(t *testing.T) {
		// Archives with the same name get "_n" suffixes
		// instead of overwriting the existing archives.
		// The older file gets the smaller number.
		srcDir, dstDir := t.TempDir(), t.TempDir()
		writeTestFile(t, filepath.Join(dstDir, "test.20200101.log"), "existing")
		writeTestFile(t, filepath.Join(srcDir, "test.20200101.log.tmp-200"), "newer")
		writeTestFile(t, filepath.Join(srcDir, "test.20200101.log.tmp-100"), "older")
		m := &manager{srcDir: srcDir, dstDir: dstDir, pattern: "test.%Y%M%D.log"}
		tester.AssertEqual(t, (*Error)(nil), m.archiveFiles())
		tester.AssertDeepEqual(t, []string{"test.20200101.log", "test.20200101_1.log", "test.20200101_2.log"}, listTestFiles(t, dstDir))
		tester.AssertDeepEqual(t, []string{"existing", "older", "newer"}, readTestFiles(t, dstDir))
	})
	t.Run("same names, compression", func(t *testing.T) {
		// "_n" is inserted before ".log", not before ".gz".
		srcDir, dstDir := t.TempDir(), t.TempDir()
		writeTestFile(t, filepath.Join(dstDir, "test.20200101.log.gz"), "existing")
		writeTestFile(t, filepath.Join(srcDir, "test.20200101.log.tmp-100"), "new")
		m := &manager{srcDir: srcDir, dstDir: dstDir, pattern: "test.%Y%M%D.log", compressLv: gzip.BestSpeed}
		tester.AssertEqual(t, (*Error)(nil), m.archiveFiles())
		tester.AssertDeepEqual(t, []string{"test.20200101.log.gz", "test.20200101_1.log.gz"}, listTestFiles(t, dstDir))
	})
}

// TestManager_nextName checks the numbers of %I and %i.
// %I is never reset. %i is reset when the rest of the name changes.
func TestManager_nextName(t *testing.T) {
	t.Parallel()
	day1 := time.Date(2025, 1, 1, 0, 0, 0, 0, time.Local)
	day2 := time.Date(2025, 1, 2, 0, 0, 0, 0, time.Local)
	t.Run("start from 1", func(t *testing.T) {
		m := &manager{pattern: "test.%Y%M%D.%I.%i.log"}
		tester.AssertEqual(t, "test.20250101.1.1.log", m.nextName(day1))
		tester.AssertEqual(t, "test.20250101.2.2.log", m.nextName(day1))
		tester.AssertEqual(t, "test.20250102.3.1.log", m.nextName(day2)) // %i is reset.
		tester.AssertEqual(t, "test.20250102.4.2.log", m.nextName(day2))
	})
	t.Run("no time specifier", func(t *testing.T) {
		// %i is never reset because the rest of the name never changes.
		m := &manager{pattern: "test.%i.log"}
		tester.AssertEqual(t, "test.1.log", m.nextName(day1))
		tester.AssertEqual(t, "test.2.log", m.nextName(day2))
	})
	t.Run("continue from archives", func(t *testing.T) {
		// %I continues from the largest serial number of the archived files.
		// %i continues from the largest index of the files with the current key.
		// The largest numbers are used regardless of the order of the files.
		// The compressed files are also checked.
		pattern := "test.%Y%M%D.%I.%i.log"
		now := time.Now()
		name := func(t time.Time, serial, index uint64) string {
			name, _ := formatFileName(pattern, t, serial, index)
			return name + ".gz"
		}
		dir := t.TempDir()
		createTestFiles(t, dir, []string{
			name(now, 5, 2),
			name(now, 3, 1),
			name(now.AddDate(0, 0, -1), 4, 9), // Not the current key.
			name(now.AddDate(0, 0, -1), 2, 8), // Not the current key.
		})
		m, err := newManager(ManagerConfig{
			DstDir:     dir,
			Pattern:    pattern,
			CompressLv: gzip.BestSpeed,
		})
		tester.AssertEqual(t, nil, err)
		tester.AssertEqual(t, name(now, 6, 3), m.nextName(now)+".gz")
	})
	t.Run("keep the index", func(t *testing.T) {
		// The numbers of the file that is not archived yet are kept
		// after the archives are managed.
		dir := t.TempDir()
		m, err := newManager(ManagerConfig{
			DstDir:  dir,
			Pattern: "test.%Y%M%D.%I.%i.log",
		})
		tester.AssertEqual(t, nil, err)
		tester.AssertEqual(t, "test.20250101.1.1.log", m.nextName(day1))
		tester.AssertEqual(t, nil, m.manageArchives())
		tester.AssertEqual(t, "test.20250101.2.2.log", m.nextName(day1))
	})
}

func createTestFiles(t *testing.T, dir string, files []string) []string {
	t.Helper()
	if err := os.MkdirAll(dir, os.ModePerm); err != nil {
		t.Error(err)
		return nil
	}
	content := strings.Repeat("1234567890", 10)
	paths := make([]string, 0, len(files))
	for _, file := range files {
		path := filepath.Join(dir, file)
		err := os.WriteFile(path, []byte(content), os.ModePerm)
		if err != nil {
			t.Error(err)
			return nil
		}
		paths = append(paths, path)
	}
	return paths
}

func listTestFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Error(err)
		return nil
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		files = append(files, entry.Name())
	}
	return files
}

// writeTestFile writes the content to a new file at the path.
func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Error(err)
	}
}

// readTestFiles returns the contents of all the files in the dir,
// sorted by the file names.
func readTestFiles(t *testing.T, dir string) []string {
	t.Helper()
	contents := []string{}
	for _, name := range listTestFiles(t, dir) {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Error(err)
		}
		contents = append(contents, string(b))
	}
	return contents
}

// assertFilePerm checks that the file at the path is created with [filePerm].
// The actual permission depends on the umask, so only the execute bits
// and the read/write bits of the owner are checked.
func assertFilePerm(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	tester.AssertEqual(t, nil, err)
	perm := info.Mode().Perm()
	tester.AssertEqual(t, os.FileMode(0), perm&0o111)     // No execute bits.
	tester.AssertEqual(t, os.FileMode(0o600), perm&0o600) // The owner can read and write.
}
