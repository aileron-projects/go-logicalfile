package logicalfile

import (
	"cmp"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// filePerm is the permission for the files that this package creates:
// active files and archived files.
// The umask is applied to it, as [os.Create] does.
// So the actual permission is decided by the OS, for example 0644 with umask 022.
// The execute bits are not set because log files are not executable.
//
// Directories are created with [os.ModePerm] and the umask,
// because the execute bit is needed to access files in them.
const filePerm os.FileMode = 0o666

// ManagerConfig is the configuration for the physical file manager.
type ManagerConfig struct {
	// MaxAge is the maximum age of archived files to keep.
	// Zero or a negative value means no limit.
	// The age is calculated from the time in the file name
	// when the Pattern contains %u, or all of %Y, %M and %D.
	// %h, %m and %s are treated as 00 when they are not in the Pattern.
	// For example, "app.%Y%M%D.log" is treated as created at 00:00 of the day.
	// Otherwise, the age is calculated from the last modification time
	// obtained by [io/fs.FileInfo].ModTime().
	// The time in the file name is in the local time zone, so the age
	// can differ by the offset when the time zone or daylight saving time changes.
	MaxAge time.Duration
	// MaxHistory is the maximum number of archived files to keep.
	// Archived files are kept from the newest one.
	// See Pattern for how the order of archived files is decided.
	// Zero or a negative value means no limit.
	MaxHistory int
	// MaxTotalBytes is the maximum total size in bytes of archived files to keep.
	// Archived files are kept from the newest one. Once the total size exceeds
	// the limit, that file and all older files are removed.
	// See Pattern for how the order of archived files is decided.
	// Zero means no limit.
	MaxTotalBytes uint64
	// CompressLv specifies the compression level.
	// Zero means no compression.
	CompressLv int
	// SrcDir is the directory containing the active file.
	// If empty, DstDir is used.
	// If both SrcDir and DstDir are empty, the current directory is used.
	SrcDir string
	// DstDir is the directory containing archived files.
	// If empty, SrcDir is used.
	// If both DstDir and SrcDir are empty, the current directory is used.
	DstDir string
	// Pattern is the name pattern of the files to be managed.
	// Pattern must not contain directories.
	// If Pattern is empty, ActiveFile is used as the pattern.
	// ".%i" is inserted before the extension when the pattern
	// contains none of the time or index specifiers.
	// The following specifiers can be used in the pattern:
	//	%Y : YYYY 4-digit year. 0 <= YYYY
	//	%M : MM 2-digit month. 1 <= MM <= 12
	//	%D : DD 2-digit day of the month. 1 <= DD <= 31
	//	%h : hh 2-digit hour. 0 <= hh <= 23
	//	%m : mm 2-digit minute. 0 <= mm <= 59
	//	%s : ss 2-digit second. 0 <= ss <= 59
	//	%u : Unix time in seconds, any number of digits. 0 <= unix
	//	%I : serial number, any number of digits. 0 <= serial
	//	%i : index, any number of digits. 0 <= index
	//	%H : hostname
	//	%U : real user ID. "-1" on Windows.
	//	%G : real group ID. "-1" on Windows.
	//	%p : PID (process ID)
	//	%P : PPID (parent process ID)
	// %I is incremented every time a new file name is generated.
	// %i is also incremented, but it is reset to 1 when the rest
	// of the file name (the name without the numbers of %I and %i) changes.
	// For example, "app.%Y%M%D.%i.log" generates "app.20250101.1.log",
	// "app.20250101.2.log", and then "app.20250102.1.log" on the next day.
	// Both numbers continue from the existing archived files.
	//
	// Archived files are never overwritten. If an archived file with the same
	// name already exists, "_n" (n = 1, 2, ...) is inserted before the extension.
	// For example, "app.%Y%M%D.log" generates "app.20250101.log",
	// "app.20250101_1.log" and "app.20250101_2.log" when it is rotated
	// three times in a day. The extension is the one returned by [filepath.Ext].
	// "_n" is added at the end when the extension contains specifiers,
	// such as "app.%i". Files with "_n" are also managed as archived files.
	//
	// The order of archived files, from the newest to the oldest,
	// is decided by the file names as follows:
	//  1. %I, when the Pattern contains %I.
	//  2. The time in the file names, when the Pattern contains %u,
	//     or all of %Y, %M and %D. %h, %m and %s are treated as 00
	//     when they are not in the Pattern.
	//  3. %i, when the times in the file names are the same,
	//     or when the Pattern contains no date.
	//  4. The number of "_n". The file without "_n" is the oldest.
	//  5. The last modification time, when the file names cannot decide.
	//  6. The file name in descending order.
	// For example, "app.%Y%M%D.%i.log" is sorted by the date and then by %i,
	// and "app.%i.log" is sorted by %i.
	// %i is replaced with %I when the Pattern has a time but no date
	// (neither %u nor all of %Y, %M and %D) and does not have %I.
	// For example, "app.%h%m.%i.log" is used as "app.%h%m.%I.log".
	// Otherwise, the same file names are generated again on the next day
	// because %i is reset when the time changes.
	Pattern string
	// ActiveFile is the name of the file to write to.
	// ActiveFile is optional. Set it to write to a fixed file name.
	// If empty, each physical file is created with a name generated from Pattern.
	// ActiveFile must not contain directories.
	// The following specifiers can be used in the name:
	//	%H : hostname
	//	%U : real user ID. "-1" on Windows.
	//	%G : real group ID. "-1" on Windows.
	//	%p : PID (process ID)
	//	%P : PPID (parent process ID)
	ActiveFile string
}

// newManager creates a new [manager].
func newManager(c ManagerConfig) (*manager, *Error) {
	if dir, _ := filepath.Split(c.Pattern); dir != "" {
		return nil, &Error{Op: OpNewManager, Msg: "Pattern must not contain directories", Detail: c.Pattern}
	}
	if dir, _ := filepath.Split(c.ActiveFile); dir != "" {
		return nil, &Error{Op: OpNewManager, Msg: "ActiveFile must not contain directories", Detail: c.ActiveFile}
	}

	activeFile := replaceFixedParams(c.ActiveFile)
	if _, _, char := scanFormat(activeFile); char != 0x00 {
		return nil, &Error{Op: OpNewManager, Msg: "invalid active file pattern", Detail: c.ActiveFile}
	}

	pattern := replaceFixedParams(cmp.Or(c.Pattern, activeFile))
	if pattern == "" {
		return nil, &Error{Op: OpNewManager, Msg: "Pattern must not be empty"}
	}
	// Add '%i' when no time or index specifier is found.
	specs := specifiers(pattern)
	if !strings.ContainsAny(specs, "YMDhmsuIi") {
		ext := filepath.Ext(pattern)
		pattern = strings.TrimSuffix(pattern, ext) + ".%i" + ext
	}
	// Use '%I' instead of '%i' when the pattern has a time but no date.
	// Otherwise, the same file names are generated again, for example
	// on the next day, because '%i' is reset when the time changes.
	// '%I' is never reset, so the file names are never the same.
	hasDate := strings.Contains(specs, "u") || (strings.Contains(specs, "Y") && strings.Contains(specs, "M") && strings.Contains(specs, "D"))
	if !hasDate && strings.ContainsAny(specs, "YMDhms") && !strings.Contains(specs, "I") {
		pattern = strings.ReplaceAll(pattern, "%i", "%I")
	}
	// Validate the pattern.
	if _, ok := formatFileName(pattern, time.Time{}, 123, 123); !ok {
		return nil, &Error{Op: OpNewManager, Msg: "invalid pattern", Detail: c.Pattern}
	}

	c.SrcDir = filepath.Clean(cmp.Or(c.SrcDir, c.DstDir))
	c.DstDir = filepath.Clean(cmp.Or(c.DstDir, c.SrcDir))
	if err := os.MkdirAll(c.SrcDir, os.ModePerm); err != nil {
		return nil, &Error{Inner: err, Op: OpNewManager, Msg: "failed to create source directory"}
	}
	if err := os.MkdirAll(c.DstDir, os.ModePerm); err != nil {
		return nil, &Error{Inner: err, Op: OpNewManager, Msg: "failed to create destination directory"}
	}
	m := &manager{
		maxAge:      c.MaxAge,
		maxHistory:  c.MaxHistory,
		maxTotal:    c.MaxTotalBytes,
		compressLv:  c.CompressLv,
		srcDir:      c.SrcDir,
		dstDir:      c.DstDir,
		pattern:     pattern,
		activeFile:  activeFile,
		activeFiles: map[string]struct{}{},
		// Continue the index of the current time from the archived files.
		lastTime: time.Now(),
	}
	if err := m.manageArchives(); err != nil { // Manage archives to update the index.
		return nil, err
	}
	m.Wait()
	if err := m.archiveFiles(); err != nil { // Archive files left from a previous run, if any.
		return nil, err
	}
	if err := m.manageArchives(); err != nil { // Manage again.
		return nil, err
	}
	m.Wait()
	return m, nil
}

// manager manages files whose names match the pattern.
// It archives files from srcDir to dstDir and removes old archives.
// Use [newManager] to create a [manager].
//
// manager has the following features:
//
//   - maxAge: Remove archived files older than the age.
//   - maxHistory: Limit the number of archived files.
//   - maxTotal: Limit the total size of archived files.
//   - compressLv: Compress archived files.
type manager struct {
	mu sync.Mutex
	// maxAge is the maximum age of the archived files.
	// Files older than this age are removed.
	// Zero or negative means no limit.
	maxAge time.Duration
	// maxHistory is the maximum number of the archived files.
	// If the number of archived files exceeds this value,
	// archived files are removed, starting from the oldest one.
	// Zero or negative means no limit.
	maxHistory int
	// maxTotal is the maximum total size in bytes of the archived files.
	// Zero means no limit.
	maxTotal uint64
	// compressLv is the compression level.
	// Zero means no compression.
	compressLv int
	// srcDir is the source directory.
	// Files are moved from srcDir to dstDir when they are archived.
	// The current working directory is used if empty.
	srcDir string
	// dstDir is the destination directory.
	// Files are moved from srcDir to dstDir when they are archived.
	// The current working directory is used if empty.
	dstDir string
	// pattern is the name pattern of archived files.
	pattern string
	// activeFile is the name of the active file.
	activeFile string
	// serial is the last serial number of %I.
	serial uint64
	// index is the last index number of %i.
	// It is reset when the file name without the numbers
	// of %I and %i changes from the one generated at lastTime.
	index uint64
	// lastTime is the time used to generate the last file name.
	lastTime time.Time
	// activeFiles is the list of files that have been issued by Get
	// but not yet returned to the manager by Put.
	// activeFiles are excluded from archive file management.
	activeFiles map[string]struct{}
	// wg is the wait group that waits for all background tasks
	// spawned by Put.
	wg sync.WaitGroup
	// handleError handles errors that occur
	// in the background tasks spawned by Put.
	// It is set by [NewFile].
	// handleError must not be nil.
	handleError func(error)
}

func (m *manager) Get() (io.Writer, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	path := ""
	if m.activeFile != "" {
		path = filepath.Join(m.srcDir, m.activeFile)
	} else {
		path = filepath.Join(m.srcDir, m.nextName(time.Now()))
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, filePerm)
	if err != nil {
		return nil, 0, err
	}
	size := int64(0)
	if stat, err := f.Stat(); err == nil {
		size = stat.Size()
	}
	m.activeFiles[path] = struct{}{}
	return f, size, nil
}

func (m *manager) Put(w io.Writer) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := w.(*os.File)
	delete(m.activeFiles, f.Name())
	if err := f.Close(); err != nil {
		return err
	}
	tmpPath := f.Name()
	if m.activeFile != "" {
		tmpPath = filepath.Join(m.srcDir, m.nextName(time.Now()))
	}
	// Do not overwrite the temporary file that has not been archived yet,
	// for example when the file is rotated twice in a second.
	unix := time.Now().Unix()
	for exists(tmpPath + ".tmp-" + strconv.FormatInt(unix, 10)) {
		unix++
	}
	if err := os.Rename(f.Name(), tmpPath+".tmp-"+strconv.FormatInt(unix, 10)); err != nil {
		return &Error{Inner: err, Op: OpRename}
	}

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		// Errors cannot be returned from the background task,
		// so they are passed to handleError.
		// archiveFiles and manageArchives return *Error, so check them
		// before converting them to error to avoid non-nil interfaces.
		if err := m.archiveFiles(); err != nil {
			m.handleError(err)
		}
		if err := m.manageArchives(); err != nil {
			m.handleError(err)
		}
	}()
	return nil
}

func (m *manager) Wait() {
	m.wg.Wait()
}

// nextName returns the next file name generated from the pattern.
// It increments the serial number of %I and the index of %i.
// The index is reset to 1 when the file name without
// the numbers of %I and %i changes.
// It must be called while m.mu is locked.
func (m *manager) nextName(t time.Time) string {
	// Compare the names with the numbers fixed to zero.
	current, _ := formatFileName(m.pattern, t, 0, 0)
	last, _ := formatFileName(m.pattern, m.lastTime, 0, 0)
	if current != last {
		m.index = 0
	}
	m.lastTime = t
	m.serial++
	m.index++
	name, _ := formatFileName(m.pattern, t, m.serial, m.index)
	return name
}

// manageArchives manages archived files in the dstDir.
// It lists archived files and applies the maxHistory, maxAge and maxTotal limits.
// Files beyond maxHistory, older than maxAge, or beyond maxTotal are removed.
func (m *manager) manageArchives() *Error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cmpExt := "" // cmpExt is the extension of compressed files.
	if m.compressLv != 0 {
		cmpExt = compressExt
	}
	exclude := func(info *fileInfo) bool {
		_, ok := m.activeFiles[info.path]
		return ok
	}
	files, err := listFiles(m.dstDir, dupPattern(m.pattern)+cmpExt, exclude)
	if err != nil {
		return err
	}
	// Update the numbers so that new file names continue from
	// the existing archived files.
	// The index is updated only from the files whose names differ
	// from the name generated at lastTime only in the numbers.
	for _, file := range files {
		m.serial = max(m.serial, file.serial)
		name, _ := formatFileName(m.pattern, m.lastTime, file.serial, file.index)
		if dupName(name, m.pattern, file.dup)+cmpExt == file.name {
			m.index = max(m.index, file.index)
		}
	}
	var errs []error
	totalSize := uint64(0)
	exceeded := false // exceeded becomes true once the total size exceeds maxTotal.
	for i, file := range files {
		if m.maxHistory > 0 && i >= m.maxHistory {
			errs = appendNonNil(errs, os.Remove(file.path))
			continue
		}
		if m.maxAge > 0 && file.age > 0 && file.age > m.maxAge {
			errs = appendNonNil(errs, os.Remove(file.path))
			continue
		}
		// files are sorted from the newest to the oldest.
		// Once a file does not fit in maxTotal, remove it and all older files,
		// even if some older files are small enough to fit.
		if m.maxTotal > 0 && (exceeded || m.maxTotal < file.size || totalSize > m.maxTotal-file.size) {
			exceeded = true
			errs = appendNonNil(errs, os.Remove(file.path))
			continue
		}
		totalSize += file.size
	}
	if err := errors.Join(errs...); err != nil {
		return &Error{Inner: err, Op: OpRemove}
	}
	return nil
}

// archiveFiles moves files from srcDir to dstDir.
// Files are compressed when compressLv is not zero.
func (m *manager) archiveFiles() *Error {
	m.mu.Lock()
	defer m.mu.Unlock()
	files, err := listFiles(m.srcDir, m.pattern+".tmp-%u", nil)
	if err != nil {
		return &Error{Inner: err, Op: OpArchive}
	}

	cmpExt := "" // cmpExt is the extension of compressed files.
	if m.compressLv != 0 {
		cmpExt = compressExt
	}
	var errs []error
	// Archive from the oldest file so that older files get smaller "_n" numbers
	// when their names are the same.
	for _, file := range slices.Backward(files) {
		name, _, _ := strings.CutLast(file.name, ".tmp-")
		dstPath := m.uniquePath(name, cmpExt)
		if m.compressLv == 0 {
			errs = appendNonNil(errs, moveFile(file.path, dstPath))
			continue
		}
		errs = appendNonNil(errs, compressFile(file.path, dstPath, m.compressLv))
	}
	if err := errors.Join(errs...); err != nil {
		return &Error{Inner: err, Op: OpArchive}
	}
	return nil
}

// uniquePath returns the path of the archived file in the dstDir.
// The name is the file name generated from the pattern, and cmpExt is
// the extension of compressed files appended to it.
// If a file with the path already exists, it inserts the "_n" suffix
// (n = 1, 2, ...) before the extension of the pattern, not before cmpExt,
// so that the existing file is not overwritten. See [dupName].
// For example, it returns "app.20250101_1.log.gz" for "app.20250101.log"
// with cmpExt ".gz" when "app.20250101.log.gz" already exists.
// It always finds a path because the number of files in the dstDir is finite.
func (m *manager) uniquePath(name, cmpExt string) string {
	for n := uint64(0); ; n++ {
		path := filepath.Join(m.dstDir, dupName(name, m.pattern, n)+cmpExt)
		if !exists(path) {
			return path
		}
	}
}

// exists reports whether a file exists at the path.
func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func appendNonNil(errs []error, err error) []error {
	if err == nil {
		return errs
	}
	return append(errs, err)
}
