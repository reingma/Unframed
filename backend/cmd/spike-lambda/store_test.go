package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/reingma/Unframed/backend/internal/build"
	"github.com/reingma/Unframed/backend/internal/content"
	"github.com/reingma/Unframed/backend/internal/publish"
	"github.com/reingma/Unframed/backend/internal/snapshot"
)

type fakeS3 struct {
	objects map[string][]byte
	etags   map[string]string
	gets    int
}

func (f *fakeS3) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	f.gets++
	key := aws.ToString(in.Key)
	data, ok := f.objects[key]
	if !ok {
		return nil, &awshttp.ResponseError{ResponseError: &smithyhttp.ResponseError{Response: &smithyhttp.Response{Response: &http.Response{StatusCode: 404}}}}
	}
	if in.IfNoneMatch != nil && *in.IfNoneMatch == f.etags[key] {
		return nil, &awshttp.ResponseError{ResponseError: &smithyhttp.ResponseError{Response: &smithyhttp.Response{Response: &http.Response{StatusCode: 304}}}}
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(data)), ETag: aws.String(f.etags[key])}, nil
}

func (f *fakeS3) put(key string, data []byte, etag string) {
	f.objects[key], f.etags[key] = data, etag
}

func artifact(t *testing.T, buildID string) []byte {
	t.Helper()
	source, err := content.OpenFS("../../../examples/site")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	result, err := build.Build(context.Background(), source, publish.NewLocal(), slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	result.BuildID = buildID
	s, err := snapshot.New(result, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	data, err := s.MarshalArtifact()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestRefreshReloadsOnlyOnPointerChange(t *testing.T) {
	f := &fakeS3{objects: map[string][]byte{}, etags: map[string]string{}}
	store := &s3Store{client: f, bucket: "b", logger: slog.Default()}
	if _, err := store.Refresh(context.Background()); err == nil || store.Current() != nil {
		t.Fatal("missing pointer must fail with nothing loaded")
	}
	f.put("snapshots/a.json.gz", artifact(t, "a"), "sa")
	f.put(PointerKey, []byte(`{"snapshot":"snapshots/a.json.gz"}`), "p1")
	if tm, err := store.Refresh(context.Background()); err != nil || !tm.Reloaded || store.Current().BuildID() != "a" {
		t.Fatalf("first load: %v %+v", err, tm)
	}
	if tm, err := store.Refresh(context.Background()); err != nil || tm.Reloaded {
		t.Fatalf("unchanged ETag reloaded: %v %+v", err, tm)
	}
	f.put(PointerKey, []byte(`{"snapshot":"snapshots/missing.json.gz"}`), "p2")
	if _, err := store.Refresh(context.Background()); err == nil || store.Current().BuildID() != "a" {
		t.Fatal("broken pointer must keep the last good snapshot")
	}
	f.put("snapshots/b.json.gz", []byte("corrupt"), "sb")
	f.put(PointerKey, []byte(`{"snapshot":"snapshots/b.json.gz"}`), "p3")
	if _, err := store.Refresh(context.Background()); err == nil || store.Current().BuildID() != "a" {
		t.Fatal("corrupt snapshot must keep the last good snapshot")
	}
	f.put("snapshots/c.json.gz", artifact(t, "c"), "sc")
	f.put(PointerKey, []byte(`{"snapshot":"snapshots/c.json.gz"}`), "p4")
	if tm, err := store.Refresh(context.Background()); err != nil || !tm.Reloaded || store.Current().BuildID() != "c" {
		t.Fatalf("new snapshot: %v %+v", err, tm)
	}
}
