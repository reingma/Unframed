package content

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"strings"
	"time"
)

// ErrInvalidPath reports a path that is not a content path of a Source.
var ErrInvalidPath = errors.New("invalid content path")

// ErrTooLarge reports a file larger than MaxFileBytes.
var ErrTooLarge = errors.New("content file too large")

// MaxFileBytes bounds what ReadFile returns from one file, so a stray huge
// file fails as one unreadable item instead of exhausting a build's memory.
const MaxFileBytes = 1 << 20

// ConfigurationFile is the root and directory configuration file name.
const ConfigurationFile = ".configuration"

// File describes one regular file in a content tree.
type File struct {
	// Path is slash-separated and relative to the content root, as accepted
	// by io/fs.ValidPath, such as "Mathematics/On-Martingales.md".
	Path    string
	Size    int64
	ModTime time.Time
	// Version identifies the listed revision of the file when the source
	// keeps revisions, such as an S3 version ID; it is empty otherwise.
	Version string
}

// Source is a content tree: a local directory or an S3 bucket.
//
// Sources expose content paths only: regular files whose path segments are
// not hidden (dot-prefixed), except files named ".configuration". Hidden
// directories, symbolic links and other non-regular entries are omitted.
// Directories are implied by file paths, so a directory without files does
// not exist in the tree.
//
// Both methods honor cancellation and deadlines, returning the context's error.
type Source interface {
	// Files lists every content file, in no particular order.
	Files(ctx context.Context) ([]File, error)
	// ReadFile returns a file's contents. Paths that are not content paths
	// fail with ErrInvalidPath, missing files with fs.ErrNotExist and files
	// over MaxFileBytes with ErrTooLarge.
	ReadFile(ctx context.Context, name string) ([]byte, error)
}

// IsContentPath reports whether name is a content path of a Source: a valid
// io/fs path whose segments are not hidden, except for a final
// ".configuration" segment.
func IsContentPath(name string) bool {
	if name == "." || !fs.ValidPath(name) {
		return false
	}
	dir, base := path.Split(name)
	if strings.HasPrefix(base, ".") && base != ConfigurationFile {
		return false
	}
	for segment := range strings.SplitSeq(strings.TrimSuffix(dir, "/"), "/") {
		if strings.HasPrefix(segment, ".") {
			return false
		}
	}
	return true
}
