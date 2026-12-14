package s3snapshot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/reingma/Unframed/backend/internal/snapshot"
)

// maxObjectBytes bounds what a reader buffers from one object.
const maxObjectBytes = 64 << 20

// ObjectGetter is the S3 read the Store needs.
type ObjectGetter interface {
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

// Store serves the snapshot the pointer last named. It holds a complete
// snapshot or none; a failed refresh keeps the previous one.
type Store struct {
	client ObjectGetter
	bucket string
	logger *slog.Logger

	mu      sync.Mutex // serializes refreshes; guards etag
	etag    string
	current atomic.Pointer[snapshot.Snapshot]
}

// NewStore returns an empty Store reading bucket.
func NewStore(client ObjectGetter, bucket string, logger *slog.Logger) *Store {
	return &Store{client: client, bucket: bucket, logger: logger}
}

// Current returns the serving snapshot, or nil before the first good load.
func (s *Store) Current() *snapshot.Snapshot { return s.current.Load() }

// Refresh checks the pointer with a conditional GET and loads the artifact it
// names only when the pointer changed. It returns whether a new snapshot was
// loaded. On error the serving snapshot is unchanged.
func (s *Store) Refresh(ctx context.Context) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	in := &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(PointerKey)}
	if s.etag != "" {
		in.IfNoneMatch = aws.String(s.etag)
	}
	data, etag, err := s.get(ctx, in)
	if isNotModified(err) {
		return false, nil
	}
	if err != nil {
		return false, s.fail(ctx, fmt.Errorf("get pointer: %w", err))
	}
	p, err := parsePointer(data)
	if err != nil {
		return false, s.fail(ctx, err)
	}
	if cur := s.current.Load(); cur != nil && cur.BuildID() == p.BuildID {
		s.etag = etag
		return false, nil
	}
	data, _, err = s.get(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(p.Snapshot)})
	if err != nil {
		return false, s.fail(ctx, fmt.Errorf("get %s: %w", p.Snapshot, err))
	}
	next, err := snapshot.UnmarshalArtifact(data)
	if err != nil {
		return false, s.fail(ctx, fmt.Errorf("load %s: %w", p.Snapshot, err))
	}
	if next.BuildID() != p.BuildID {
		return false, s.fail(ctx, fmt.Errorf("%s holds build %q", p.Snapshot, next.BuildID()))
	}
	s.current.Store(next)
	s.etag = etag
	s.logger.InfoContext(ctx, "snapshot loaded", "build_id", next.BuildID(), "envelopes", next.Envelopes())
	return true, nil
}

// fail logs a refresh failure. The pointer ETag is kept, so the next request
// retries only if the pointer changes again or nothing has loaded yet.
func (s *Store) fail(ctx context.Context, err error) error {
	attrs := []any{"error", err}
	if cur := s.current.Load(); cur != nil {
		attrs = append(attrs, "serving_build_id", cur.BuildID())
	}
	s.logger.WarnContext(ctx, "snapshot refresh failed; serving previous snapshot", attrs...)
	return err
}

func (s *Store) get(ctx context.Context, in *s3.GetObjectInput) ([]byte, string, error) {
	out, err := s.client.GetObject(ctx, in)
	if err != nil {
		return nil, "", err
	}
	defer out.Body.Close()
	data, err := io.ReadAll(io.LimitReader(out.Body, maxObjectBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxObjectBytes {
		return nil, "", fmt.Errorf("object exceeds %d bytes", maxObjectBytes)
	}
	return data, aws.ToString(out.ETag), nil
}

// isNotModified reports S3's 304 answer to If-None-Match, which the SDK
// returns as an error carrying the HTTP status.
func isNotModified(err error) bool { return hasStatus(err, 304) }

// hasStatus reports whether err carries the HTTP status code.
func hasStatus(err error, code int) bool {
	var status interface{ HTTPStatusCode() int }
	return errors.As(err, &status) && status.HTTPStatusCode() == code
}
