// Package staged holds the contract types of the staging storage of mock
// uploads (implemented by internal/infrastructure/staging), shared by the
// api module (which writes uploads) and the cleanup module (which removes
// files nothing needs). It has no dependencies.
package staged

import (
	"io"
	"time"
)

// Upload is a file being written to the staging storage. Its methods are
// not safe for concurrent use.
type Upload interface {
	io.Writer
	// Commit makes the file durable under a new generated key with the
	// given extension (png, jpg or ppm) and returns the key. On error
	// nothing is left behind and the reservation is released.
	Commit(ext string) (string, error)
	// Abort removes the file and releases its reservation. It is
	// idempotent and a no-op after a successful Commit.
	Abort()
}

// File is a file in the staging storage.
type File struct {
	// Name is the key of a finalized file ("ab/ab...ef.png"), or the base
	// name of a temporary file.
	Name    string
	Size    int64
	ModTime time.Time
}

// Listing is the content of the staging root.
type Listing struct {
	Files []File
	Temps []File
	// Unexpected counts entries outside the generated layout (including
	// symbolic links); they are never touched.
	Unexpected int
	// Bytes is the total size of Files.
	Bytes int64
}

// Usage is the staging space accounting.
type Usage struct {
	// Used is the size of finalized files.
	Used int64
	// Reserved is reserved by uploads in progress.
	Reserved int64
	// Quota bounds Used + Reserved.
	Quota int64
}
