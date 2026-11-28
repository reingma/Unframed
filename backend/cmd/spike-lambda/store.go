package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/reingma/Unframed/backend/internal/snapshot"
)

// PointerKey names the object holding the current snapshot's key.
const PointerKey = "current.json"

type pointer struct {
	Snapshot string `json:"snapshot"`
}

// objectGetter is the one S3 operation the store uses.
type objectGetter interface {
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

// s3Store serves the snapshot the S3 pointer names. Refresh does a
// conditional GET of the pointer and reloads only when its ETag changes; a
// failed reload keeps the last good snapshot.
type s3Store struct {
	client  objectGetter
	bucket  string
	logger  *slog.Logger
	mu      sync.Mutex
	etag    string
	current atomic.Pointer[snapshot.Snapshot]
}

func (s *s3Store) Current() *snapshot.Snapshot { return s.current.Load() }

// refreshTiming reports one Refresh for the spike's measurements.
type refreshTiming struct {
	Pointer  time.Duration
	Load     time.Duration
	Reloaded bool
	Bytes    int
}

func (s *s3Store) Refresh(ctx context.Context) (refreshTiming, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var t refreshTiming
	start := time.Now()
	in := &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(PointerKey)}
	if s.etag != "" {
		in.IfNoneMatch = aws.String(s.etag)
	}
	out, err := s.client.GetObject(ctx, in)
	if err != nil {
		t.Pointer = time.Since(start)
		var status interface{ HTTPStatusCode() int }
		if errors.As(err, &status) && status.HTTPStatusCode() == 304 {
			return t, nil
		}
		return t, fmt.Errorf("get pointer: %w", err)
	}
	body, err := io.ReadAll(out.Body)
	out.Body.Close()
	t.Pointer = time.Since(start)
	if err != nil {
		return t, fmt.Errorf("read pointer: %w", err)
	}
	var p pointer
	if err := json.Unmarshal(body, &p); err != nil || p.Snapshot == "" {
		return t, fmt.Errorf("invalid pointer %q: %v", body, err)
	}

	start = time.Now()
	obj, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(p.Snapshot)})
	if err != nil {
		return t, fmt.Errorf("get snapshot %s: %w", p.Snapshot, err)
	}
	data, err := io.ReadAll(obj.Body)
	obj.Body.Close()
	if err != nil {
		return t, fmt.Errorf("read snapshot %s: %w", p.Snapshot, err)
	}
	next, err := snapshot.UnmarshalArtifact(data)
	if err != nil {
		return t, fmt.Errorf("snapshot %s: %w", p.Snapshot, err)
	}
	s.current.Store(next)
	s.etag = aws.ToString(out.ETag)
	t.Load, t.Reloaded, t.Bytes = time.Since(start), true, len(data)
	return t, nil
}
