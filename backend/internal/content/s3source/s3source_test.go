package s3source_test

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/reingma/Unframed/backend/internal/content"
	"github.com/reingma/Unframed/backend/internal/content/contenttest"
	"github.com/reingma/Unframed/backend/internal/content/s3source"
)

func newSource(t *testing.T) (*contenttest.Bucket, *s3source.Source, *bytes.Buffer) {
	t.Helper()
	bucket := contenttest.NewBucket("content")
	bucket.PageSize = 3
	var logs bytes.Buffer
	return bucket, s3source.New(bucket, bucket.Name, slog.New(slog.NewTextHandler(&logs, nil))), &logs
}

func list(t *testing.T, source *s3source.Source) map[string]content.File {
	t.Helper()
	files, err := source.Files(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]content.File{}
	for _, file := range files {
		if _, dup := listed[file.Path]; dup {
			t.Fatalf("Files listed %q twice", file.Path)
		}
		listed[file.Path] = file
	}
	return listed
}

func read(t *testing.T, source *s3source.Source, name string) string {
	t.Helper()
	data, err := source.ReadFile(context.Background(), name)
	if err != nil {
		t.Fatalf("ReadFile(%q) = %v", name, err)
	}
	return string(data)
}

// A build reads the tree as listed, even when an upload lands mid-build.
func TestReadsTheListedVersion(t *testing.T) {
	bucket, source, _ := newSource(t)
	first := bucket.Put("Essay.md", "first")
	bucket.Put("Other.md", "other")
	if got := list(t, source)["Essay.md"].Version; got != first {
		t.Fatalf("listed version = %q, want %q", got, first)
	}
	second := bucket.Put("Essay.md", "second")
	bucket.Put("New.md", "new")
	if got := read(t, source, "Essay.md"); got != "first" {
		t.Errorf("ReadFile after a newer upload = %q, want the listed version", got)
	}
	if _, err := source.ReadFile(context.Background(), "New.md"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadFile(unlisted) = %v; want fs.ErrNotExist", err)
	}
	listed := list(t, source)
	if listed["Essay.md"].Version != second || read(t, source, "Essay.md") != "second" || read(t, source, "New.md") != "new" {
		t.Errorf("next listing did not pick up the upload: %+v", listed)
	}
}

func TestDeletedObjectsAreNotListed(t *testing.T) {
	bucket, source, _ := newSource(t)
	bucket.Put("Gone.md", "gone")
	bucket.Delete("Gone.md")
	bucket.Put("Back.md", "old")
	bucket.Delete("Back.md")
	bucket.Put("Back.md", "back")
	bucket.Put("Kept.md", "one")
	bucket.Put("Kept.md", "two")
	listed := list(t, source)
	if keys := slices.Sorted(func(yield func(string) bool) {
		for key := range listed {
			yield(key)
		}
	}); !slices.Equal(keys, []string{"Back.md", "Kept.md"}) {
		t.Fatalf("Files = %v", keys)
	}
	if read(t, source, "Back.md") != "back" || read(t, source, "Kept.md") != "two" {
		t.Error("read a version other than the latest")
	}
}

// A listed version that is permanently deleted before the read, such as by
// lifecycle expiry, reads as missing.
func TestPurgedVersionIsMissing(t *testing.T) {
	bucket, source, _ := newSource(t)
	id := bucket.Put("Essay.md", "first")
	list(t, source)
	bucket.Put("Essay.md", "second")
	bucket.Purge("Essay.md", id)
	if _, err := source.ReadFile(context.Background(), "Essay.md"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadFile(purged) = %v; want fs.ErrNotExist", err)
	}
}

func TestSkippedKeysAreCountedNotNamed(t *testing.T) {
	bucket, source, logs := newSource(t)
	bucket.Put(".configuration", "")
	for _, key := range []string{"Math/", "Math//Double.md", "../Escape.md", "/Absolute.md", ".git/secret-name", "Math/.DS_Store"} {
		bucket.Put(key, "x")
	}
	if listed := list(t, source); len(listed) != 1 {
		t.Fatalf("Files = %v", listed)
	}
	out := logs.String()
	if !strings.Contains(out, "skipped_keys=6") || strings.Contains(out, "secret-name") {
		t.Errorf("log = %q", out)
	}
}

func TestListingFailure(t *testing.T) {
	bucket := contenttest.NewBucket("content")
	source := s3source.New(bucket, "other", slog.New(slog.DiscardHandler))
	var status contenttest.StatusError
	if _, err := source.Files(context.Background()); !errors.As(err, &status) || status != 403 {
		t.Errorf("Files on a forbidden bucket = %v", err)
	}
}
