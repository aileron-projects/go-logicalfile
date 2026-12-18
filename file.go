package logicalfile

import (
	"io"
	"log"
	"os"
	"sync"
	"time"
)

// stderrLogger is the logger used by the default HandleError.
// It writes to os.Stderr with the date and time, in the same format as log.Println.
// It is a different logger from the standard logger of the log package,
// whose output may be set to a logical file by log.SetOutput.
var stderrLogger = log.New(os.Stderr, "", log.LstdFlags)

// FileProvider provides physical files as [io.Writer].
type FileProvider interface {
	Put(io.Writer) error
	Get() (io.Writer, int64, error)
	Wait()
}

// FileConfig is the configuration for a logical file.
// Use [NewFile] to create a new logical file.
type FileConfig struct {
	// ManagerConfig is the configuration of the physical file manager.
	ManagerConfig
	// MaxBytes is the maximum size in bytes of a single physical file.
	// The physical file is rotated before a write would exceed the size.
	// Zero means no limit, which means no size-based rotation.
	MaxBytes uint64
	// RotateAt optionally returns the next time to rotate the physical file.
	// It is called again after each rotation.
	// RotateAt must return a time in the future.
	RotateAt func() time.Time
	// HandleError optionally handles errors that occur in the logical file.
	// If nil, errors are written to os.Stderr with the date and time.
	//
	// HandleError must not write to this logical file, directly or indirectly.
	// It may be called while the file is locked, so such a write deadlocks.
	// For example, do not use log.Println in HandleError
	// when the file is set to the log package by log.SetOutput.
	HandleError func(error)
	// Fallback is called with the data when writing to the
	// current physical file fails.
	// If nil, os.Stderr.Write is used.
	Fallback func([]byte) (int, error)
}

// NewFile returns a new [File].
func NewFile(c *FileConfig) (*File, error) {
	m, err := newManager(c.ManagerConfig)
	if err != nil {
		return nil, err
	}
	// Do not use log.Println here. The file is often used with log.SetOutput,
	// and then log.Println would write to this file and deadlock.
	handleError := func(err error) { stderrLogger.Println(err) }
	if he := c.HandleError; he != nil {
		handleError = he
	}
	fallback := os.Stderr.Write
	if fb := c.Fallback; fb != nil {
		fallback = fb
	}
	m.handleError = handleError // Report errors in the background archiving.
	f := &File{
		provider:    m,
		maxBytes:    c.MaxBytes,
		rotateAt:    c.RotateAt,
		handleError: handleError,
		fallback:    fallback,
		closed:      make(chan struct{}),
	}
	f.cronRotate() // Run the scheduled rotation in another goroutine, if configured.
	return f, f.Rotate()
}

// File is a logical file.
type File struct {
	mu sync.Mutex
	// provider provides the physical files.
	provider FileProvider
	// writer is the current target writer.
	writer io.Writer
	// maxBytes is the maximum size in bytes that can be written to the writer.
	// The writer is renewed using the provider before exceeding the size.
	// Zero means no limit, which means no size-based rotation.
	maxBytes uint64
	// curBytes is the number of bytes written to the writer.
	curBytes uint64
	// rotateAt optionally specifies the time to rotate.
	rotateAt func() time.Time
	// handleError handles errors that occur in the file.
	// handleError must not be nil.
	handleError func(error)
	// fallback is called with the data when an operation
	// on the physical file fails.
	// fallback must not be nil.
	fallback func([]byte) (int, error)
	// closed is closed when the file is closed by Close.
	// Once closed, the file must not be used anymore.
	closed chan struct{}
}

// Write writes the given data to the file.
// It will be immediately written to the underlying physical file.
// Write implements [io.Writer.Write].
// Write is safe for concurrent use.
func (f *File) Write(b []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	select {
	case <-f.closed:
		return 0, ErrFileClosed
	default:
	}
	if f.maxBytes > 0 && (f.curBytes >= f.maxBytes || uint64(len(b)) > f.maxBytes-f.curBytes) {
		if err := f.rotate(); err != nil { // Write should not depend on the rotate error.
			f.handleError(err)
			return f.fallback(b) // Fallback if non nil.
		}
	}
	if f.writer == nil {
		if err := f.rotate(); err != nil {
			f.handleError(err)
			return f.fallback(b) // Fallback if non nil.
		}
	}
	n, err := f.writer.Write(b)
	f.curBytes += uint64(n)
	if err != nil {
		f.handleError(err)
		return f.fallback(b) // Fallback if non nil.
	}
	return n, nil
}

// Close closes the logical file and waits until
// the archiving of physical files finishes.
// Once Close is called, the file cannot be written to.
// It returns nil when the file is already closed.
func (f *File) Close() error {
	f.mu.Lock()
	select {
	case <-f.closed:
		f.mu.Unlock()
		return nil // already closed
	default:
		close(f.closed)
	}
	put := f.writer // return the writer
	f.writer = nil  // reset
	f.curBytes = 0  // reset
	var err error
	if put != nil {
		err = f.provider.Put(put)
	}
	f.mu.Unlock()

	// Wait for the archiving to finish without holding f.mu.
	// Errors in the archiving are passed to handleError, which may write
	// to this file, for example when the file is used with log.SetOutput.
	// Such a write would block forever if f.mu were held here.
	f.provider.Wait()
	return err
}

func (f *File) cronRotate() {
	if f.rotateAt == nil {
		return
	}
	go func() {
		for {
			wait := time.Until(f.rotateAt())
			select {
			case <-time.After(wait):
				// continue
			case <-f.closed:
				return
			}
			if err := f.Rotate(); err != nil {
				f.handleError(err)
			}
		}
	}()
}

// Rotate replaces the underlying physical file with a new one immediately.
// The current physical file is archived.
// It returns [ErrFileClosed] if the file has already been closed.
func (f *File) Rotate() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	select {
	case <-f.closed:
		return ErrFileClosed
	default:
	}
	return f.rotate()
}

func (f *File) rotate() error {
	if f.writer != nil {
		put := f.writer // return the writer
		f.writer = nil  // reset
		f.curBytes = 0  // reset
		if err := f.provider.Put(put); err != nil {
			return err
		}
	}
	writer, bytes, err := f.provider.Get()
	if err != nil {
		f.writer, f.curBytes = nil, 0
		return err
	}
	f.writer, f.curBytes = writer, uint64(bytes)
	return nil
}
