<!-- markdownlint-disable MD013 MD033 MD041 -->

<div align="center">

[![Release](https://img.shields.io/github/v/release/aileron-projects/go-logicalfile?sort=semver)](https://github.com/aileron-projects/go-logicalfile/releases)
[![Reference](https://pkg.go.dev/badge/github.com/aileron-projects/go-logicalfile.svg)](https://pkg.go.dev/github.com/aileron-projects/go-logicalfile)
[![Test](https://github.com/aileron-projects/go-logicalfile/actions/workflows/test.yaml/badge.svg)](https://github.com/aileron-projects/go-logicalfile/actions/workflows/test.yaml)
[![Wiki](https://img.shields.io/badge/-DeepWiki-grey?logo=github)](https://deepwiki.com/aileron-projects/go-logicalfile)
[![Insights](https://img.shields.io/badge/-OSS%20Insights-grey?logo=github)](https://deps.dev/go/github.com%2Faileron-projects%2Fgo-logicalfile)

</div>

# go-logicalfile

**A logical file library that abstracts away physical file management for Go.**

`go-logicalfile` provides a logical file, an `io.Writer` whose underlying physical files are managed automatically.
Your application just writes; rotation, archiving, retention, compression, and file naming are handled behind it.

## Features

- Plain `io.Writer` (`*logicalfile.File`), safe for concurrent use
- Rotation by size (`MaxBytes`), by schedule (`RotateAt`), or on demand (`Rotate`)
- Retention of archived files by age, count, and total size
- Optional gzip compression of archived files (pluggable via `ReplaceCompressor`)
- File name patterns with timestamps, indexes, hostname, PID, and more
- Separate directories for the active file and archives

## Installation

```sh
go get github.com/aileron-projects/go-logicalfile
```

Requires Go 1.27 or later (see [go.mod](./go.mod)).

## Quick start

```go
package main

import (
    "compress/gzip"
    "log"

    "github.com/aileron-projects/go-logicalfile"
)

func main() {
    f, err := logicalfile.NewFile(&logicalfile.FileConfig{
        ManagerConfig: logicalfile.ManagerConfig{
            DstDir:     "./logs",
            ActiveFile: "app.log",      // Current write target.
            Pattern:    "app.%i.log",   // Archived file names.
            MaxHistory: 5,              // Keep at most 5 archives.
            CompressLv: gzip.BestSpeed, // Archives become app.N.log.gz.
        },
        MaxBytes: 10 << 20, // Rotate before exceeding 10 MiB.
    })
    if err != nil {
        log.Fatal(err)
    }
    defer f.Close() // Close waits for pending archiving to finish.

    log.SetOutput(f)
    log.Println("hello, gopher!")
}
```

`ManagerConfig` is embedded in `FileConfig`, so its fields can also be set directly
(e.g. `&logicalfile.FileConfig{DstDir: "./logs", ...}`) as in the [examples](./examples/).

## How it works

```txt
SrcDir                         DstDir
  app.log  ──── rotation ────▶   app.1.log(.gz)
  (ActiveFile)                   app.2.log(.gz)
                                 app.3.log(.gz)   ◀── retention removes old ones
```

- Data is written to the active file in `SrcDir`.
- On rotation (and on `Close`), the active file is renamed by `Pattern`, then moved (and optionally compressed) to `DstDir`.
  Archiving and retention run in the background.
- If `ActiveFile` is empty, each physical file is created directly with a name generated from `Pattern`.
- If only one of `SrcDir` and `DstDir` is set, it is used for both. If neither is set, the current directory is used.

## File name patterns

`Pattern` supports the following specifiers. If it contains none of the time or index specifiers,
`.%i` is inserted before the extension (e.g. `app.log` becomes `app.%i.log`).

| Specifier                | Value                                          |
| :----------------------- | :--------------------------------------------- |
| `%Y` `%M` `%D`           | Year (4 digits), month, day (2 digits)         |
| `%h` `%m` `%s`           | Hour, minute, second (2 digits)                |
| `%u`                     | Unix time in seconds                           |
| `%I`                     | Serial number, never reset                     |
| `%i`                     | Index, reset when the rest of the name changes |
| `%H` `%U` `%G` `%p` `%P` | Hostname, UID, GID, PID, PPID (fixed values)   |

`%I` and `%i` start from 1 and continue from the existing archived files.
`%i` is reset to 1 when the file name without the numbers of `%I` and `%i` changes.
For example, `app.%Y%M%D.%i.log` generates `app.20250101.1.log`, `app.20250101.2.log`,
and then `app.20250102.1.log` on the next day.

Archived files are never overwritten. If an archived file with the same name already exists,
`_n` (n = 1, 2, ...) is inserted before the extension. For example, `app.%Y%M%D.log` generates
`app.20250101.log`, `app.20250101_1.log` and `app.20250101_2.log` when it is rotated three times in a day.
Files with `_n` are also managed as archived files.

`ActiveFile` accepts only the fixed-value specifiers (`%H`, `%U`, `%G`, `%p`, `%P`).
Neither `Pattern` nor `ActiveFile` may contain directories.
Times are formatted in the local timezone.

## Rotation

| Option         | Behavior                                                           |
| :------------- | :----------------------------------------------------------------- |
| `MaxBytes`     | Rotates before a write would exceed the size. `0` means no limit.  |
| `RotateAt`     | Returns the next rotation time. Called again after each rotation.  |
| `File.Rotate`  | Forces a rotation immediately.                                     |

With none of them, the file is never rotated.

```go
// Rotate every hour, on the hour.
RotateAt: func() time.Time {
    return time.Now().Truncate(time.Hour).Add(time.Hour)
},
```

## Retention

Archived files in `DstDir` that match `Pattern` are removed when **any** configured limit is exceeded.
Zero means no limit.

| Option          | Removes archives that are...               |
| :-------------- | :----------------------------------------- |
| `MaxAge`        | older than the given duration              |
| `MaxHistory`    | beyond the given count (oldest first)      |
| `MaxTotalBytes` | beyond the given total size (oldest first) |

### Order of archives

`MaxHistory` and `MaxTotalBytes` keep archives from the newest one.
The order is decided by the file names first, and by the modification time only when the names cannot decide it.
So copying or touching archives does not change the order.

1. `%I`, when the pattern has `%I`.
2. The time in the file name, when the pattern has `%u`, or all of `%Y`, `%M` and `%D`.
3. `%i`, when the times in the file names are the same, or when the pattern has no date.
4. The number of `_n`. The file without `_n` is the oldest.
5. The modification time.
6. The file name.

| Pattern             | Sorted by            |
| :------------------ | :------------------- |
| `app.%i.log`        | `%i`                 |
| `app.%I.log`        | `%I`                 |
| `app.%Y%M%D.%i.log` | Date, then `%i`      |
| `app.%Y%M%D.%I.log` | `%I`                 |
| `app.%u.%i.log`     | Unix time, then `%i` |

When the pattern has a time but no date (neither `%u` nor all of `%Y`, `%M` and `%D`) and does not have `%I`,
`%i` is replaced with `%I`. For example, `app.%h%m.%i.log` is used as `app.%h%m.%I.log`.
Otherwise, the same file names are generated again on the next day because `%i` is reset when the time changes.

### File age

`MaxAge` uses the time in the file name when the pattern has `%u`, or all of `%Y`, `%M` and `%D`.
Missing `%h`, `%m` and `%s` are treated as `00`, so `app.%Y%M%D.log` is treated as created at 00:00 of the day.
Otherwise, the modification time is used.
Times in file names are in the local timezone, so ages can shift by the offset when the timezone or daylight saving time changes.
Use `%u` to avoid it.
See [examples/max-age/](./examples/max-age/) for examples.

## Error handling

When rotation or writing to the physical file fails, the error is passed to `HandleError`
(default: written to `os.Stderr` with the date and time) and the data is written to `Fallback` (default: `os.Stderr`) instead.
`HandleError` must not write to the logical file itself, for example with `log.Println`
when the file is set by `log.SetOutput`. It deadlocks.
After `Close`, `Write` and `Rotate` return `ErrFileClosed`.

## Docs & Examples

- [GoDoc](https://pkg.go.dev/github.com/aileron-projects/go-logicalfile)
- [examples/max-age/](./examples/max-age/): `MaxAge`
- [examples/max-history/](./examples/max-history/): `MaxHistory`
- [examples/max-total/](./examples/max-total/): `MaxTotalBytes`
- [examples/all/](./examples/all/): all retention limits with separate `SrcDir` / `DstDir`
- [examples/cron/](./examples/cron/): rotation with `RotateAt`
- [examples/graceful-close/](./examples/graceful-close/): compression and graceful close on interrupt
- [examples/no-rotations/](./examples/no-rotations/): no rotation

## References

- [natefinch/lumberjack](https://github.com/natefinch/lumberjack)
- [DeRuina/timberjack](https://github.com/DeRuina/timberjack)
- [easyCZ/logrotate](https://github.com/easyCZ/logrotate)
- [lestrrat-go/file-rotatelogs](https://github.com/lestrrat-go/file-rotatelogs)
- [Logback: Rolling file appenders](https://logback.qos.ch/manual/appenders-rolling.html)
- [Log4j 2: Rolling file appenders](https://logging.apache.org/log4j/2.x/manual/appenders/rolling-file.html)
