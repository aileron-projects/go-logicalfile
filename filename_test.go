package logicalfile

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/aileron-projects/go-tester"
)

func TestListFiles(t *testing.T) {
	t.Parallel()
	testCases := map[string]struct {
		pattern, dir string
		files        []*fileInfo
		err          error
	}{
		"invalid dir": {dir: "not-found", err: errors.New("placeholder")},
		"sort by index": {
			dir:     "testdata/listfiles/",
			pattern: "sort-by-index.%i.txt",
			files: []*fileInfo{
				{name: "sort-by-index.03.txt", index: 3},
				{name: "sort-by-index.02.txt", index: 2},
				{name: "sort-by-index.01.txt", index: 1},
			},
		},
		"sort by timestamp": {
			dir:     "testdata/listfiles/",
			pattern: "sort-by-time.%Y-%M-%D.txt",
			files: []*fileInfo{
				{name: "sort-by-time.2025-02-28.txt", created: time.Date(2025, 02, 28, 0, 0, 0, 0, time.Local)},
				{name: "sort-by-time.2025-02-01.txt", created: time.Date(2025, 02, 01, 0, 0, 0, 0, time.Local)},
				{name: "sort-by-time.2025-01-31.txt", created: time.Date(2025, 01, 31, 0, 0, 0, 0, time.Local)},
				{name: "sort-by-time.2025-01-01.txt", created: time.Date(2025, 01, 01, 0, 0, 0, 0, time.Local)},
			},
		},
		"sort by unix": {
			dir:     "testdata/listfiles/",
			pattern: "sort-by-unix.%u.txt",
			files: []*fileInfo{
				{name: "sort-by-unix.1800000100.txt", created: time.Unix(1800000100, 0)},
				{name: "sort-by-unix.1800000010.txt", created: time.Unix(1800000010, 0)},
				{name: "sort-by-unix.1800000000.txt", created: time.Unix(1800000000, 0)},
			},
		},
	}
	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			files, err := listFiles(tc.dir, tc.pattern, true, nil)
			if tc.err != nil {
				// Currently we only check if the error is nil or not because the PathError
				// contains platform dependent errors.
				tester.AssertEqual(t, true, err != nil)
				return
			}
			tester.AssertEqual(t, nil, err)
			tester.AssertEqual(t, len(tc.files), len(files))
			for i := range tc.files {
				tester.AssertEqual(t, tc.files[i].name, files[i].name)
				tester.AssertEqual(t, tc.files[i].index, files[i].index)
				tester.AssertEqual(t, tc.files[i].created, files[i].created)
			}
		})
	}
}

// TestListFiles_age checks which time is used to calculate file ages.
// The time parsed from the file name is used only when parsedAge is true
// and the pattern has a date (%u, or all of %Y, %M and %D).
// Otherwise, the last modification time is used.
//
// The test files are in testdata/listfiles/ with the "age-" prefix.
// Their modification time is the time when they were checked out,
// because git does not keep it. So the expected modification time
// is read from the file when the test runs.
func TestListFiles_age(t *testing.T) {
	t.Parallel()
	const dir = "testdata/listfiles/"
	parsed := time.Date(2020, 1, 1, 0, 0, 0, 0, time.Local)

	testCases := map[string]struct {
		file, pattern string
		parsedAge     bool
		useModTime    bool      // If true, the age must be calculated from the modification time.
		parsed        time.Time // The parsed time that the age must be calculated from if useModTime is false.
	}{
		"parsedAge with date":          {file: "age-date.2020-01-01.txt", pattern: "age-date.%Y-%M-%D.txt", parsedAge: true, parsed: parsed},
		"parsedAge with unix":          {file: "age-unix.1577836800.txt", pattern: "age-unix.%u.txt", parsedAge: true, parsed: time.Unix(1577836800, 0)},
		"parsedAge missing time is 00": {file: "age-hour.2020-01-01-10.txt", pattern: "age-hour.%Y-%M-%D-%h.txt", parsedAge: true, parsed: parsed.Add(10 * time.Hour)},
		"parsedAge without date":       {file: "age-nodate.10-20-30.txt", pattern: "age-nodate.%h-%m-%s.txt", parsedAge: true, useModTime: true},
		"parsedAge without day":        {file: "age-noday.2020-01.txt", pattern: "age-noday.%Y-%M.txt", parsedAge: true, useModTime: true},
		"parsedAge without time spec":  {file: "age-index.1.txt", pattern: "age-index.%i.txt", parsedAge: true, useModTime: true},
		"no parsedAge with date":       {file: "age-date.2020-01-01.txt", pattern: "age-date.%Y-%M-%D.txt", parsedAge: false, useModTime: true},
		"no parsedAge without date":    {file: "age-nodate.10-20-30.txt", pattern: "age-nodate.%h-%m-%s.txt", parsedAge: false, useModTime: true},
	}
	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			want := tc.parsed
			if tc.useModTime {
				info, err := os.Stat(filepath.Join(dir, tc.file))
				tester.AssertEqual(t, nil, err)
				want = info.ModTime()
			}

			before := time.Now()
			files, err := listFiles(dir, tc.pattern, tc.parsedAge, nil)
			after := time.Now()
			tester.AssertEqual(t, (*Error)(nil), err)
			tester.AssertEqual(t, 1, len(files))
			tester.AssertEqual(t, tc.file, files[0].name)
			// listFiles calculates the age with its own time.Now(),
			// which is between before and after.
			age := files[0].age
			tester.AssertEqual(t, true, before.Sub(want) <= age && age <= after.Sub(want))
		})
	}
}

func TestReplaceFixedParams(t *testing.T) {
	t.Parallel()
	t.Run("hostname", func(t *testing.T) {
		s := replaceFixedParams("%H")
		tester.AssertEqual(t, true, s != "" && s != "%H")
	})
	t.Run("user id", func(t *testing.T) {
		s := replaceFixedParams("%U")
		tester.AssertEqual(t, true, s != "" && s != "%U")
		v, err := strconv.ParseInt(s, 10, 64)
		tester.AssertEqual(t, nil, err)
		tester.AssertEqual(t, os.Getuid(), int(v))
	})
	t.Run("user group", func(t *testing.T) {
		s := replaceFixedParams("%G")
		tester.AssertEqual(t, true, s != "" && s != "%G")
		v, err := strconv.ParseInt(s, 10, 64)
		tester.AssertEqual(t, nil, err)
		tester.AssertEqual(t, os.Getgid(), int(v))
	})
	t.Run("pid", func(t *testing.T) {
		s := replaceFixedParams("%p")
		tester.AssertEqual(t, true, s != "" && s != "%p")
		v, err := strconv.ParseInt(s, 10, 64)
		tester.AssertEqual(t, nil, err)
		tester.AssertEqual(t, os.Getpid(), int(v))
	})
	t.Run("ppid", func(t *testing.T) {
		s := replaceFixedParams("%P")
		tester.AssertEqual(t, true, s != "" && s != "%P")
		v, err := strconv.ParseInt(s, 10, 64)
		tester.AssertEqual(t, nil, err)
		tester.AssertEqual(t, os.Getppid(), int(v))
	})
}

func TestFormatFileName(t *testing.T) {
	t.Parallel()
	testCases := map[string]struct {
		format, str string
		t           time.Time
		serial      uint64
		index       uint64
		ok          bool
	}{
		"Y only":        {"%Y", "2025", time.Date(2025, 12, 31, 23, 59, 59, 0, time.Local), 0, 0, true},
		"M only":        {"%M", "12", time.Date(2025, 12, 31, 23, 59, 59, 0, time.Local), 0, 0, true},
		"D only":        {"%D", "31", time.Date(2025, 12, 31, 23, 59, 59, 0, time.Local), 0, 0, true},
		"h only":        {"%h", "23", time.Date(2025, 12, 31, 23, 59, 59, 0, time.Local), 0, 0, true},
		"m only":        {"%m", "59", time.Date(2025, 12, 31, 23, 59, 59, 0, time.Local), 0, 0, true},
		"s only":        {"%m", "59", time.Date(2025, 12, 31, 23, 59, 59, 0, time.Local), 0, 0, true},
		"u only":        {"%u", "1234567890", time.Unix(1234567890, 0), 0, 0, true},
		"i only":        {"%i", "99", time.Time{}, 0, 99, true},
		"YMD":           {"%Y%M%D", "20250423", time.Date(2025, 4, 23, 23, 59, 59, 0, time.Local), 0, 0, true},
		"YMD-i":         {"%Y%M%D-%i", "20250423-123", time.Date(2025, 4, 23, 23, 59, 59, 0, time.Local), 0, 123, true},
		"hms":           {"%h%m%m", "235959", time.Date(2025, 4, 23, 23, 59, 59, 0, time.Local), 0, 0, true},
		"hms-i":         {"%h%m%m-%i", "235959-123", time.Date(2025, 4, 23, 23, 59, 59, 0, time.Local), 0, 123, true},
		"Y-M-D":         {"%Y-%M-%D", "2025-04-23", time.Date(2025, 4, 23, 23, 59, 59, 0, time.Local), 0, 0, true},
		"Y_M_D":         {"%Y_%M_%D", "2025_04_23", time.Date(2025, 4, 23, 23, 59, 59, 0, time.Local), 0, 0, true},
		"YMD-hms":       {"%Y%M%D-%h%m%s", "20250423-235959", time.Date(2025, 4, 23, 23, 59, 59, 0, time.Local), 0, 0, true},
		"YMD_hms":       {"%Y%M%D_%h%m%s", "20250423_235959", time.Date(2025, 4, 23, 23, 59, 59, 0, time.Local), 0, 0, true},
		"contain Y-M-D": {"test-%Y-%M-%D.log", "test-2025-04-23.log", time.Date(2025, 4, 23, 23, 59, 59, 0, time.Local), 0, 0, true},
		"contain i":     {"test-%i.log", "test-1234.log", time.Time{}, 0, 1234, true},
		"I only":        {"%I", "99", time.Time{}, 99, 0, true},
		"I-i":           {"%I-%i", "12-3", time.Time{}, 12, 3, true},
		"no spec":       {"test", "test", time.Time{}, 0, 0, true},
		"undefined":     {"%x", "", time.Time{}, 0, 0, false},
	}
	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			str, ok := formatFileName(tc.format, tc.t, tc.serial, tc.index)
			tester.AssertEqual(t, tc.str, str)
			tester.AssertEqual(t, tc.ok, ok)
		})
	}
}

func TestParseFileName(t *testing.T) {
	t.Parallel()
	testCases := map[string]struct {
		format, str string
		t           time.Time
		serial      uint64
		index       uint64
		ok          bool
	}{
		"Y only":        {"%Y", "2025", time.Time{}, 0, 0, true},
		"M only":        {"%M", "12", time.Time{}, 0, 0, true},
		"D only":        {"%D", "31", time.Time{}, 0, 0, true},
		"h only":        {"%h", "23", time.Time{}, 0, 0, true},
		"m only":        {"%m", "59", time.Time{}, 0, 0, true},
		"s only":        {"%m", "59", time.Time{}, 0, 0, true},
		"u only":        {"%u", "1234567890", time.Unix(1234567890, 0), 0, 0, true},
		"i only":        {"%i", "99", time.Time{}, 0, 99, true},
		"Y invalid":     {"%Y", "abcd", time.Time{}, 0, 0, false},
		"M invalid":     {"%M", "13", time.Time{}, 0, 0, false},
		"D invalid":     {"%D", "32", time.Time{}, 0, 0, false},
		"h invalid":     {"%h", "24", time.Time{}, 0, 0, false},
		"m invalid":     {"%m", "60", time.Time{}, 0, 0, false},
		"s invalid":     {"%m", "60", time.Time{}, 0, 0, false},
		"u invalid":     {"%u", "xx", time.Time{}, 0, 0, false},
		"i invalid":     {"%i", "xx", time.Time{}, 0, 0, false},
		"YMD":           {"%Y%M%D", "20250423", time.Date(2025, 4, 23, 0, 0, 0, 0, time.Local), 0, 0, true},
		"YMD-i":         {"%Y%M%D-%i", "20250423-123", time.Date(2025, 4, 23, 0, 0, 0, 0, time.Local), 0, 123, true},
		"hms":           {"%h%m%m", "235959", time.Time{}, 0, 0, true},
		"hms-i":         {"%h%m%m-%i", "235959-123", time.Time{}, 0, 123, true},
		"Y-M-D":         {"%Y-%M-%D", "2025-04-23", time.Date(2025, 4, 23, 0, 0, 0, 0, time.Local), 0, 0, true},
		"Y_M_D":         {"%Y_%M_%D", "2025_04_23", time.Date(2025, 4, 23, 0, 0, 0, 0, time.Local), 0, 0, true},
		"YMD-hms":       {"%Y%M%D-%h%m%s", "20250423-235959", time.Date(2025, 4, 23, 23, 59, 59, 0, time.Local), 0, 0, true},
		"YMD_hms":       {"%Y%M%D_%h%m%s", "20250423_235959", time.Date(2025, 4, 23, 23, 59, 59, 0, time.Local), 0, 0, true},
		"contain Y-M-D": {"test-%Y-%M-%D.log", "test-2025-04-23.log", time.Date(2025, 4, 23, 0, 0, 0, 0, time.Local), 0, 0, true},
		"contain i":     {"test-%i.log", "test-1234.log", time.Time{}, 0, 1234, true},
		"I only":        {"%I", "99", time.Time{}, 99, 0, true},
		"I invalid":     {"%I", "xx", time.Time{}, 0, 0, false},
		"I-i":           {"%I-%i", "12-3", time.Time{}, 12, 3, true},
		"YMD-I-i":       {"%Y%M%D-%I-%i", "20250423-12-3", time.Date(2025, 4, 23, 0, 0, 0, 0, time.Local), 12, 3, true},
		"no spec 1":     {"test", "test", time.Time{}, 0, 0, true},
		"no spec 2":     {"test", "hello", time.Time{}, 0, 0, false},
		"not match":     {"test%i.log", "hello123.log", time.Time{}, 0, 0, false},
		"undefined":     {"%x", "xx", time.Time{}, 0, 0, false},
	}
	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			tm, serial, index, ok := parseFileName(tc.format, tc.str)
			tester.AssertEqual(t, tc.t, tm)
			tester.AssertEqual(t, tc.serial, serial)
			tester.AssertEqual(t, tc.index, index)
			tester.AssertEqual(t, tc.ok, ok)
		})
	}
}

func TestScanFormat(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		format       string
		prefix, rest string
		char         byte
	}{
		0: {"", "", "", 0x00},
		1: {"%", "", "", 0x00},
		2: {"%d", "", "", 'd'},
		3: {"d%", "d", "", 0x00},
		4: {"test", "test", "", 0x00},
		5: {"%test", "", "est", 't'},
		6: {"test%", "test", "", 0x00},
		7: {"te%st", "te", "t", 's'},
	}
	for i, tc := range testCases {
		t.Run("case:"+strconv.Itoa(i), func(t *testing.T) {
			prefix, rest, char := scanFormat(tc.format)
			tester.AssertEqual(t, tc.prefix, prefix)
			tester.AssertEqual(t, tc.rest, rest)
			tester.AssertEqual(t, tc.char, char)
		})
	}
}

func TestScanNumber(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		str   string
		digit int
		num   uint64
		rest  string
		ok    bool
	}{
		0:  {"", 0, 0, "", false}, // Parse number (empty string) error.
		1:  {"0123", 0, 123, "", true},
		2:  {"0123", 1, 0, "123", true},
		3:  {"0123", 2, 1, "23", true},
		4:  {"0123", 3, 12, "3", true},
		5:  {"0123", 4, 123, "", true},
		6:  {"0123", 5, 0, "", false}, // Digits over.
		7:  {"0123", -1, 123, "", true},
		8:  {"0123test", 0, 123, "test", true},
		9:  {"0123test", 1, 0, "123test", true},
		10: {"0123test", 2, 1, "23test", true},
		11: {"0123test", 3, 12, "3test", true},
		12: {"0123test", 4, 123, "test", true},
		13: {"0123test", 5, 0, "", false}, // Invalid number.
		14: {"0123test", -1, 123, "test", true},
		15: {"test", -1, 0, "", false}, // Parse number (empty string) error.
		16: {"test", 1, 0, "", false},  // Parse number (empty string) error.
		17: {"0123test", 3, 12, "3test", true},
		18: {"0123test", 5, 0, "", false}, // Invalid number.
	}
	for i, tc := range testCases {
		t.Run("case:"+strconv.Itoa(i), func(t *testing.T) {
			num, rest, ok := scanNumber(tc.str, tc.digit)
			tester.AssertEqual(t, tc.num, num)
			tester.AssertEqual(t, tc.rest, rest)
			tester.AssertEqual(t, tc.ok, ok)
		})
	}
}
