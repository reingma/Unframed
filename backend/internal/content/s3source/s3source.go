// Package s3source reads a content tree from a versioned S3 bucket.
package s3source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/reingma/Unframed/backend/internal/content"
)

// Client is the S3 API the Source needs.
type Client interface {
	ListObjectVersions(ctx context.Context, in *s3.ListObjectVersionsInput, opts ...func(*s3.Options)) (*s3.ListObjectVersionsOutput, error)
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

// Source is a content.Source over a whole bucket, where each object key is a
// content path. Files lists the latest version of every object, skipping
// deleted ones, and ReadFile reads exactly the version Files listed. A build
// therefore sees one consistent tree even while an upload is in progress;
// objects written after the listing appear in the next one.
type Source struct {
	client Client
	bucket string
	logger *slog.Logger

	mu     sync.Mutex
	listed map[string]content.File
}

var _ content.Source = (*Source)(nil)

// New returns a Source reading bucket. Logger must not be nil.
func New(client Client, bucket string, logger *slog.Logger) *Source {
	return &Source{client: client, bucket: bucket, logger: logger}
}

// Files lists the bucket. Keys that are not content paths, such as hidden
// files, folder placeholders or keys with empty or ".." segments, are skipped
// and counted in the log record, which never names them.
func (s *Source) Files(ctx context.Context) ([]content.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	started := time.Now()
	var files []content.File
	skipped := 0
	in := &s3.ListObjectVersionsInput{Bucket: aws.String(s.bucket)}
	for {
		out, err := s.client.ListObjectVersions(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("list content bucket: %w", err)
		}
		for _, version := range out.Versions {
			if !aws.ToBool(version.IsLatest) {
				continue
			}
			key := aws.ToString(version.Key)
			if !content.IsContentPath(key) {
				skipped++
				continue
			}
			files = append(files, content.File{
				Path:    key,
				Size:    aws.ToInt64(version.Size),
				ModTime: aws.ToTime(version.LastModified),
				Version: aws.ToString(version.VersionId),
			})
		}
		if !aws.ToBool(out.IsTruncated) {
			break
		}
		in.KeyMarker, in.VersionIdMarker = out.NextKeyMarker, out.NextVersionIdMarker
	}
	listed := make(map[string]content.File, len(files))
	for _, file := range files {
		listed[file.Path] = file
	}
	s.mu.Lock()
	s.listed = listed
	s.mu.Unlock()
	s.logger.InfoContext(ctx, "content bucket listed",
		"bucket", s.bucket, "files", len(files), "skipped_keys", skipped, "duration", time.Since(started))
	return files, nil
}

// ReadFile reads the version of name that the last Files call listed. Files
// it did not list fail with fs.ErrNotExist.
func (s *Source) ReadFile(ctx context.Context, name string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !content.IsContentPath(name) {
		return nil, fmt.Errorf("%w: %q", content.ErrInvalidPath, name)
	}
	s.mu.Lock()
	file, ok := s.listed[name]
	s.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("read content file %q: %w", name, fs.ErrNotExist)
	}
	if file.Size > content.MaxFileBytes {
		return nil, fmt.Errorf("%w: %q has %d bytes", content.ErrTooLarge, name, file.Size)
	}
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket:    aws.String(s.bucket),
		Key:       aws.String(name),
		VersionId: aws.String(file.Version),
	})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if isNotFound(err) {
			err = fmt.Errorf("%w: %w", fs.ErrNotExist, err)
		}
		return nil, fmt.Errorf("read content file %q: %w", name, err)
	}
	defer out.Body.Close()
	data, err := io.ReadAll(io.LimitReader(out.Body, content.MaxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read content file %q: %w", name, err)
	}
	if len(data) > content.MaxFileBytes {
		return nil, fmt.Errorf("%w: %q", content.ErrTooLarge, name)
	}
	return data, nil
}

// isNotFound reports S3's 404, which a listed version gets once it has been
// permanently deleted.
func isNotFound(err error) bool {
	var status interface{ HTTPStatusCode() int }
	return errors.As(err, &status) && status.HTTPStatusCode() == 404
}
