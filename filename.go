package logicalfile

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// fileInfo is the file information of archived files.
type fileInfo struct {
	name    string        // name is the file name. It does not contain '/'.
	path    string        // path is the file path. It may contain '/'.
	size    uint64        // size is the file size in bytes.
	created time.Time     // created is the time parsed from the file name. It can be zero.
	modTime time.Time     // modTime is the last modification time.
	age     time.Duration // age is the file age. It can be zero.
	serial  uint64        // serial is the serial number of %I. It can be zero.
	index   uint64        // index is the index number of %i. It can be zero.
	dup     uint64        // dup is the number of the "_n" suffix. See [dupName]. It can be zero.
}

// listFiles returns the info of the files in the dir whose names
// match the given pattern.
// The pattern must be valid for [parseFileName].
// It does not search sub-directories of the dir.
// To also match the files with the "_n" suffix, use [dupPattern].
// The returned slice is sorted from the newest file to the oldest.
// See [newerFile] for the order.
// Ages are calculated from the time parsed from the file names.
// If the time cannot be parsed because the pattern has neither %u
// nor all of %Y, %M and %D, the last modification time is used.
func listFiles(dir, pattern string, exclude func(*fileInfo) bool) ([]*fileInfo, *Error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, &Error{Inner: err, Op: OpListFiles}
	}
	now := time.Now()
	files := make([]*fileInfo, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if !entry.Type().IsRegular() || err != nil {
			continue
		}
		created, serial, index, dup, ok := parseFileName(pattern, entry.Name())
		if !ok {
			continue
		}
		age := now.Sub(info.ModTime())
		if !created.IsZero() {
			age = now.Sub(created)
		}
		fileInfo := &fileInfo{
			name:    entry.Name(),
			path:    filepath.Join(dir, entry.Name()), // On Windows, '\' is used.
			size:    uint64(info.Size()),
			created: created,
			modTime: info.ModTime(),
			age:     age,
			serial:  serial,
			index:   index,
			dup:     dup,
		}
		if exclude != nil && exclude(fileInfo) {
			continue // excluded
		}
		files = append(files, fileInfo)
	}
	sort.Slice(files, func(i, j int) bool {
		return newerFile(files[i], files[j])
	})
	return files, nil
}

// newerFile reports whether the file a is newer than the file b.
// Both files must match the same pattern.
// The files are compared in the following order:
//
//  1. The serial number of %I. It is the most reliable because it is never reset.
//     It is always zero when the pattern does not have %I.
//  2. The time in the file names, when it can be parsed.
//     That is, when the pattern has %u, or all of %Y, %M and %D.
//  3. The index of %i, when the times in the file names are the same.
//     The times are always the same (zero) when the pattern has no date.
//  4. The number of the "_n" suffix. See [dupName].
//     The file with a larger number was archived later.
//  5. The last modification time.
//  6. The file name, so that the order is always the same.
func newerFile(a, b *fileInfo) bool {
	if a.serial != b.serial {
		return a.serial > b.serial
	}
	if !a.created.Equal(b.created) {
		return a.created.After(b.created)
	}
	// The times are the same here. Both are zero when the pattern has no date.
	// In that case, the pattern has no time specifiers and %i is never reset,
	// because %i is replaced with %I when the pattern has a time but no date.
	// See [newManager].
	if a.index != b.index {
		return a.index > b.index
	}
	if a.dup != b.dup {
		return a.dup > b.dup
	}
	if !a.modTime.Equal(b.modTime) {
		return a.modTime.After(b.modTime)
	}
	return a.name > b.name
}

// replaceFixedParams replaces the following format specifiers with their values.
//   - %H : hostname
//   - %U : real user ID. "-1" on Windows.
//   - %G : real group ID. "-1" on Windows.
//   - %p : PID (process ID)
//   - %P : PPID (parent process ID)
func replaceFixedParams(pattern string) string {
	hostname, _ := os.Hostname()
	pattern = strings.ReplaceAll(pattern, "%H", hostname)
	pattern = strings.ReplaceAll(pattern, "%U", strconv.Itoa(os.Getuid())) // -1 on Windows.
	pattern = strings.ReplaceAll(pattern, "%G", strconv.Itoa(os.Getgid())) // -1 on Windows.
	pattern = strings.ReplaceAll(pattern, "%p", strconv.Itoa(os.Getpid()))
	pattern = strings.ReplaceAll(pattern, "%P", strconv.Itoa(os.Getppid()))
	return pattern
}

// formatFileName returns the file name generated from the format.
// Use [parseFileName] to parse the time and numbers from file names.
// The time zone is always [time.Local].
//
// Allowed format specifiers are:
//
//	%Y : YYYY 4-digit year. 0 <= YYYY
//	%M : MM 2-digit month. 1 <= MM <= 12
//	%D : DD 2-digit day of the month. 1 <= DD <= 31
//	%h : hh 2-digit hour. 0 <= hh <= 23
//	%m : mm 2-digit minute. 0 <= mm <= 59
//	%s : ss 2-digit second. 0 <= ss <= 59
//	%u : Unix time in seconds, any number of digits. 0 <= unix
//	%I : serial number, any number of digits. 0 <= serial
//	%i : index, any number of digits. 0 <= index
func formatFileName(format string, t time.Time, serial, index uint64) (str string, ok bool) {
	var builder strings.Builder
	builder.Grow(len(format) + 5) // Add +5 just in case.
	var prefix string
	var char byte
	t = t.Local() // Force local time.
	year, month, day := t.Date()
	for format != "" {
		prefix, format, char = scanFormat(format)
		_, _ = builder.WriteString(prefix)
		if char == 0x00 {
			return builder.String(), format == ""
		}
		switch char {
		case 'Y':
			_, _ = fmt.Fprintf(&builder, "%04d", year)
		case 'M':
			_, _ = fmt.Fprintf(&builder, "%02d", month)
		case 'D':
			_, _ = fmt.Fprintf(&builder, "%02d", day)
		case 'h':
			_, _ = fmt.Fprintf(&builder, "%02d", t.Hour())
		case 'm':
			_, _ = fmt.Fprintf(&builder, "%02d", t.Minute())
		case 's':
			_, _ = fmt.Fprintf(&builder, "%02d", t.Second())
		case 'u':
			_, _ = fmt.Fprint(&builder, strconv.FormatInt(t.Unix(), 10))
		case 'I':
			_, _ = fmt.Fprint(&builder, strconv.FormatUint(serial, 10))
		case 'i':
			_, _ = fmt.Fprint(&builder, strconv.FormatUint(index, 10))
		default:
			// '%_' is also unsupported because it is only for parsing.
			// See [dupPattern].
			return "", false // Unsupported format specifier.
		}
	}
	return builder.String(), true
}

// parseFileName parses the time and numbers from str using the format.
// It returns the parsed time t, the serial number of %I,
// the index of %i and the number of the "_n" suffix of %_ (see [dupPattern])
// with true when str matches the format, and false when it does not.
// Use [formatFileName] to generate file names that match the format.
// The time zone of the parsed time is always [time.Local].
// If the format contains both '%u' and other time specifiers,
// the Unix time is used as the returned time t.
// Time components that are not in the format are treated as zero.
// For example, when the format has '%Y-%M-%D', the hour, minute and second
// ('%h', '%m' and '%s') are treated as zero.
// The returned time is always the zero value if any of '%Y', '%M' or '%D' is missing.
// See also https://www.w3.org/TR/NOTE-datetime.
//
// Allowed format specifiers are:
//
//   - %Y : YYYY 4-digit year. 0 <= YYYY
//   - %M : MM 2-digit month. 1 <= MM <= 12
//   - %D : DD 2-digit day of the month. 1 <= DD <= 31
//   - %h : hh 2-digit hour. 0 <= hh <= 23
//   - %m : mm 2-digit minute. 0 <= mm <= 59
//   - %s : ss 2-digit second. 0 <= ss <= 59
//   - %u : Unix time in seconds, any number of digits. 0 <= unix
//   - %I : serial number, any number of digits. 0 <= serial
//   - %i : index, any number of digits. 0 <= index
//   - %_ : optional "_n" suffix, any number of digits. 0 <= n. Internal use only.
func parseFileName(format, str string) (t time.Time, serial, index, dup uint64, ok bool) {
	var prefix string
	var char byte
	var year, month, day, hour, minute, second, unix uint64
	for format != "" {
		prefix, format, char = scanFormat(format)
		if !strings.HasPrefix(str, prefix) {
			return time.Time{}, 0, 0, 0, false
		}
		str = strings.TrimPrefix(str, prefix)
		if char == 0x00 {
			break
		}
		var ok bool
		switch char {
		case 'Y':
			year, str, ok = scanNumber(str, 4)
		case 'M':
			month, str, ok = scanNumber(str, 2)
		case 'D':
			day, str, ok = scanNumber(str, 2)
		case 'h':
			hour, str, ok = scanNumber(str, 2)
		case 'm':
			minute, str, ok = scanNumber(str, 2)
		case 's':
			second, str, ok = scanNumber(str, 2)
		case 'u':
			unix, str, ok = scanNumber(str, -1) // Free digits.
		case 'I':
			serial, str, ok = scanNumber(str, -1) // Free digits.
		case 'i':
			index, str, ok = scanNumber(str, -1) // Free digits.
		case '_':
			ok = true // The suffix is optional.
			if rest, found := strings.CutPrefix(str, "_"); found {
				if n, rest, numOK := scanNumber(rest, -1); numOK {
					dup, str = n, rest
				}
			}
		default:
			ok = false // Unsupported format specifier.
		}
		if !ok {
			return time.Time{}, 0, 0, 0, false
		}
	}
	if month > 12 || day > 31 || hour > 23 || minute > 59 || second > 59 {
		return time.Time{}, 0, 0, 0, false // Invalid number.
	}
	if unix > 0 {
		t = time.Unix(int64(unix), 0)
	} else if year > 0 && month > 0 && day > 0 {
		t = time.Date(int(year), time.Month(month), int(day), int(hour), int(minute), int(second), 0, time.Local)
	}
	return t, serial, index, dup, str == "" && format == ""
}

// splitExt splits the pattern into the base and the extension.
// The extension is the one returned by [filepath.Ext].
// It is empty when it contains format specifiers,
// for example ".%i" of "app.%i".
func splitExt(pattern string) (base, ext string) {
	ext = filepath.Ext(pattern)
	if strings.Contains(ext, "%") {
		return pattern, ""
	}
	return strings.TrimSuffix(pattern, ext), ext
}

// dupPattern returns the pattern that also matches the file names
// returned by [dupName]. It inserts "%_" before the extension.
// For example, it returns "app.%Y%M%D%_.log" for "app.%Y%M%D.log".
func dupPattern(pattern string) string {
	base, ext := splitExt(pattern)
	return base + "%_" + ext
}

// dupName returns the name with the "_n" suffix inserted before the extension
// of the pattern. The name must be generated from the pattern.
// It is used to avoid overwriting existing archived files.
// For example, it returns "app.20250101_2.log" for "app.20250101.log"
// with the pattern "app.%Y%M%D.log" and n=2.
// It returns the name as is when n is zero.
func dupName(name, pattern string, n uint64) string {
	if n == 0 {
		return name
	}
	_, ext := splitExt(pattern)
	return strings.TrimSuffix(name, ext) + "_" + strconv.FormatUint(n, 10) + ext
}

// specifiers returns all the format specifiers in the format.
// For example, it returns "YMDi" for "app.%Y%M%D.%i.log".
func specifiers(format string) string {
	var specs []byte
	for format != "" {
		var char byte
		_, format, char = scanFormat(format)
		if char != 0x00 {
			specs = append(specs, char)
		}
	}
	return string(specs)
}

// scanFormat scans the format string and identifies the first format specifier
// indicated by '%'. It returns the string before the specifier as 'prefix',
// the string after the specifier as 'rest', and the format specifier itself as 'char'.
//
// For example, given the string "foo%dbar", it returns:
//
//	prefix: "foo"
//	rest:   "bar"
//	char:   'd'
//
// If no format specifier is found, the entire format string is returned as 'prefix',
// with an empty 'rest' and 0x00 as 'char'.
func scanFormat(format string) (prefix, rest string, char byte) {
	i := strings.Index(format, "%")
	switch i {
	case -1:
		return format, "", 0x00
	case len(format) - 1:
		return format[:i], "", 0x00
	default:
		return format[:i], format[i+2:], format[i+1]
	}
}

// scanNumber scans a number with the specified number of digits from the beginning of str.
// It returns the parsed number and the rest of str.
// It returns false when a number with the given digits is not found.
// For digit<=0, scanNumber parses all available digits from the beginning of str.
//
// Examples:
//
//	scanNumber("012alice", -1) -> 12, "alice", true
//	scanNumber("012alice", 0) -> 12, "alice", true
//	scanNumber("012alice", 1) -> 0, "12alice", true
//	scanNumber("012alice", 2) -> 1, "2alice", true
//	scanNumber("012alice", 3) -> 12, "alice", true
//	scanNumber("alice012", 2) -> 0, "", false
func scanNumber(str string, digit int) (num uint64, rest string, ok bool) {
	n := 0
	for i := range str {
		if '0' <= str[i] && str[i] <= '9' {
			n = i + 1
			continue
		}
		break
	}
	if digit <= 0 {
		digit = n // Use all available digits.
	} else {
		if n < digit {
			return 0, "", false // Not enough digits.
		}
	}
	// Both "123" and "0123" are allowed.
	// Empty string results in an error.
	num, err := strconv.ParseUint(str[:digit], 10, 64)
	if err != nil {
		return 0, "", false
	}
	return num, str[digit:], true
}
