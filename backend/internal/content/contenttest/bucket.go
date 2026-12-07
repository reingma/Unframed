package contenttest

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// StatusError is how the S3 SDK surfaces an HTTP status.
type StatusError int

func (e StatusError) Error() string       { return fmt.Sprintf("status %d", int(e)) }
func (e StatusError) HTTPStatusCode() int { return int(e) }

type bucketVersion struct {
	id      string
	data    []byte
	deleted bool
}

// Bucket is an in-memory versioned S3 bucket implementing s3source.Client.
// Listings come in pages of PageSize versions, ordered as S3 orders them: by
// key, newest version first.
type Bucket struct {
	Name     string
	PageSize int

	mu       sync.Mutex
	versions map[string][]bucketVersion // newest last
	next     int
	Lists    int
}

// NewBucket returns an empty bucket named name.
func NewBucket(name string) *Bucket {
	return &Bucket{Name: name, PageSize: 1000, versions: map[string][]bucketVersion{}}
}

// Put writes a new version of key and returns its version ID.
func (b *Bucket) Put(key, data string) string {
	return b.add(key, bucketVersion{data: []byte(data)})
}

// Delete adds a delete marker to key, as a versioned bucket does.
func (b *Bucket) Delete(key string) { b.add(key, bucketVersion{deleted: true}) }

// Purge permanently removes one version of key.
func (b *Bucket) Purge(key, id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.versions[key] = slices.DeleteFunc(b.versions[key], func(v bucketVersion) bool { return v.id == id })
}

func (b *Bucket) add(key string, v bucketVersion) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.next++
	v.id = "v" + strconv.Itoa(b.next)
	b.versions[key] = append(b.versions[key], v)
	return v.id
}

type listEntry struct {
	key    string
	v      bucketVersion
	latest bool
}

func (b *Bucket) ListObjectVersions(ctx context.Context, in *s3.ListObjectVersionsInput, _ ...func(*s3.Options)) (*s3.ListObjectVersionsOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if aws.ToString(in.Bucket) != b.Name {
		return nil, StatusError(403)
	}
	b.Lists++
	var entries []listEntry
	for _, key := range slices.Sorted(func(yield func(string) bool) {
		for key := range b.versions {
			if !yield(key) {
				return
			}
		}
	}) {
		versions := b.versions[key]
		for i := len(versions) - 1; i >= 0; i-- {
			entries = append(entries, listEntry{key: key, v: versions[i], latest: i == len(versions)-1})
		}
	}
	start := 0
	if marker := aws.ToString(in.KeyMarker); marker != "" {
		start = slices.IndexFunc(entries, func(e listEntry) bool {
			return e.key == marker && e.v.id == aws.ToString(in.VersionIdMarker)
		}) + 1
	}
	end := min(start+b.PageSize, len(entries))
	out := &s3.ListObjectVersionsOutput{IsTruncated: aws.Bool(end < len(entries))}
	for _, e := range entries[start:end] {
		if e.v.deleted {
			out.DeleteMarkers = append(out.DeleteMarkers, types.DeleteMarkerEntry{Key: aws.String(e.key), VersionId: aws.String(e.v.id), IsLatest: aws.Bool(e.latest)})
			continue
		}
		out.Versions = append(out.Versions, types.ObjectVersion{
			Key: aws.String(e.key), VersionId: aws.String(e.v.id), IsLatest: aws.Bool(e.latest),
			Size: aws.Int64(int64(len(e.v.data))), LastModified: aws.Time(time.Unix(0, 0)),
		})
	}
	if end < len(entries) {
		last := entries[end-1]
		out.NextKeyMarker, out.NextVersionIdMarker = aws.String(last.key), aws.String(last.v.id)
	}
	return out, nil
}

func (b *Bucket) GetObject(ctx context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if aws.ToString(in.Bucket) != b.Name {
		return nil, StatusError(403)
	}
	versions := b.versions[aws.ToString(in.Key)]
	i := len(versions) - 1
	if id := aws.ToString(in.VersionId); id != "" {
		i = slices.IndexFunc(versions, func(v bucketVersion) bool { return v.id == id })
	}
	if i < 0 || versions[i].deleted {
		return nil, StatusError(404)
	}
	v := versions[i]
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(v.data)), VersionId: aws.String(v.id)}, nil
}
