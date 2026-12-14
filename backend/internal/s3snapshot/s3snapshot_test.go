package s3snapshot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/reingma/Unframed/backend/internal/content/contenttest"
	"github.com/reingma/Unframed/backend/internal/publish"
	"github.com/reingma/Unframed/backend/internal/rebuild"
	"github.com/reingma/Unframed/backend/internal/snapshot"
)

const bucket = "snapshots"

// statusError is how the SDK surfaces an HTTP status.
type statusError int

func (e statusError) Error() string       { return fmt.Sprintf("status %d", int(e)) }
func (e statusError) HTTPStatusCode() int { return int(e) }

type object struct {
	data []byte
	etag string
}

// fakeS3 is an in-memory bucket with S3's conditional request semantics.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string]object
	version int
	gets    map[string]int
	puts    []string
	fail    map[string]error // injected per-key errors
}

func newFakeS3() *fakeS3 {
	return &fakeS3{objects: map[string]object{}, gets: map[string]int{}, fail: map[string]error{}}
}

func (f *fakeS3) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if aws.ToString(in.Bucket) != bucket {
		return nil, statusError(403)
	}
	key := aws.ToString(in.Key)
	f.gets[key]++
	if err := f.fail[key]; err != nil {
		return nil, err
	}
	obj, ok := f.objects[key]
	if !ok {
		return nil, statusError(404)
	}
	if aws.ToString(in.IfNoneMatch) == obj.etag {
		return nil, statusError(304)
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(obj.data)), ETag: aws.String(obj.etag)}, nil
}

func (f *fakeS3) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := aws.ToString(in.Key)
	if err := f.fail[key]; err != nil {
		return nil, err
	}
	obj, exists := f.objects[key]
	if exists && aws.ToString(in.IfNoneMatch) == "*" {
		return nil, statusError(412)
	}
	if match := aws.ToString(in.IfMatch); match != "" && (!exists || obj.etag != match) {
		return nil, statusError(412)
	}
	data, err := io.ReadAll(in.Body)
	if err != nil {
		return nil, err
	}
	f.set(key, data)
	f.puts = append(f.puts, key)
	return &s3.PutObjectOutput{ETag: aws.String(f.objects[key].etag)}, nil
}

func (f *fakeS3) set(key string, data []byte) {
	f.version++
	f.objects[key] = object{data: data, etag: fmt.Sprintf(`"%d"`, f.version)}
}

func (f *fakeS3) put(key string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.set(key, data)
}

func (f *fakeS3) remove(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, key)
}

func (f *fakeS3) getCount(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets[key]
}

func build(t testing.TB, body string) *snapshot.Snapshot {
	t.Helper()
	site := contenttest.MemSource{
		".configuration": "title = \"Unframed\"\n[theme]\naccent = \"#336699\"\nbackground = \"#FFFFFF\"\ntext = \"#111111\"\n",
		"index.md":       body + "\n",
		"Essays/One.md":  "One.\n",
	}
	snap, err := rebuild.FromSource(site, publish.NewLocal(), slog.New(slog.DiscardHandler))(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func newStore(client ObjectGetter) *Store {
	return NewStore(client, bucket, slog.New(slog.DiscardHandler))
}

func mustPublish(t testing.TB, s3 *fakeS3, snap *snapshot.Snapshot) {
	t.Helper()
	rev, err := ReadRevision(context.Background(), s3, bucket)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(context.Background(), s3, bucket, snap, rev); err != nil {
		t.Fatal(err)
	}
}

func TestEmptyStoreServesNothing(t *testing.T) {
	store := newStore(newFakeS3())
	if _, err := store.Refresh(t.Context()); err == nil {
		t.Fatal("refresh without a pointer succeeded")
	}
	if store.Current() != nil {
		t.Fatal("empty store has a snapshot")
	}
}

func TestPublishedSnapshotRoundTrips(t *testing.T) {
	s3 := newFakeS3()
	want := build(t, "Home")
	mustPublish(t, s3, want)
	store := newStore(s3)
	if loaded, err := store.Refresh(t.Context()); err != nil || !loaded {
		t.Fatalf("loaded %v, err %v", loaded, err)
	}
	got := store.Current()
	if got.BuildID() != want.BuildID() || got.Manifest().Hash != want.Manifest().Hash || got.Envelopes() != want.Envelopes() {
		t.Fatalf("got build %s, want %s", got.BuildID(), want.BuildID())
	}
}

func TestUnchangedPointerDoesNotReload(t *testing.T) {
	s3 := newFakeS3()
	snap := build(t, "Home")
	mustPublish(t, s3, snap)
	before := s3.getCount(PointerKey)
	store := newStore(s3)
	for i := range 5 {
		loaded, err := store.Refresh(t.Context())
		if err != nil || loaded != (i == 0) {
			t.Fatalf("refresh %d: loaded %v, err %v", i, loaded, err)
		}
	}
	if n := s3.getCount(snapshotKey(snap.BuildID())); n != 1 {
		t.Fatalf("artifact fetched %d times", n)
	}
	if n := s3.getCount(PointerKey) - before; n != 5 {
		t.Fatalf("pointer checked %d times, want once per refresh", n)
	}
}

func TestChangedPointerLoadsNewSnapshot(t *testing.T) {
	s3 := newFakeS3()
	store := newStore(s3)
	for _, body := range []string{"First", "Second", "Third"} {
		snap := build(t, body)
		mustPublish(t, s3, snap)
		if loaded, err := store.Refresh(t.Context()); err != nil || !loaded {
			t.Fatalf("%s: loaded %v, err %v", body, loaded, err)
		}
		if store.Current().BuildID() != snap.BuildID() {
			t.Fatalf("%s: serving %s", body, store.Current().BuildID())
		}
	}
}

func TestFailuresKeepLastGoodSnapshot(t *testing.T) {
	good := build(t, "Good")
	for name, breakIt := range map[string]func(*fakeS3, *snapshot.Snapshot){
		"pointer deleted": func(s *fakeS3, _ *snapshot.Snapshot) { s.remove(PointerKey) },
		"pointer corrupt": func(s *fakeS3, _ *snapshot.Snapshot) { s.put(PointerKey, []byte("{")) },
		"pointer format": func(s *fakeS3, n *snapshot.Snapshot) {
			s.put(PointerKey, fmt.Appendf(nil, `{"format":2,"buildId":%q,"snapshot":%q}`, n.BuildID(), snapshotKey(n.BuildID())))
		},
		"pointer elsewhere": func(s *fakeS3, n *snapshot.Snapshot) {
			s.put(PointerKey, fmt.Appendf(nil, `{"format":1,"buildId":%q,"snapshot":"current.json"}`, n.BuildID()))
		},
		"artifact missing": func(s *fakeS3, n *snapshot.Snapshot) { s.remove(snapshotKey(n.BuildID())) },
		"artifact corrupt": func(s *fakeS3, n *snapshot.Snapshot) { s.put(snapshotKey(n.BuildID()), []byte("not gzip")) },
		"artifact swapped": func(s *fakeS3, n *snapshot.Snapshot) {
			s.put(snapshotKey(n.BuildID()), s.objects[snapshotKey(good.BuildID())].data)
		},
		"s3 unavailable": func(s *fakeS3, _ *snapshot.Snapshot) { s.fail[PointerKey] = statusError(503) },
	} {
		t.Run(name, func(t *testing.T) {
			s3 := newFakeS3()
			mustPublish(t, s3, good)
			store := newStore(s3)
			if _, err := store.Refresh(t.Context()); err != nil {
				t.Fatal(err)
			}
			next := build(t, "Next")
			mustPublish(t, s3, next)
			breakIt(s3, next)
			for range 2 {
				if _, err := store.Refresh(t.Context()); err == nil {
					t.Fatal("refresh of a broken publish succeeded")
				}
				if got := store.Current(); got == nil || got.BuildID() != good.BuildID() {
					t.Fatalf("serving %v after failure, want %s", got, good.BuildID())
				}
			}
		})
	}
}

func TestPublishWritesArtifactBeforePointer(t *testing.T) {
	s3 := newFakeS3()
	snap := build(t, "Home")
	mustPublish(t, s3, snap)
	if want := []string{snapshotKey(snap.BuildID()), PointerKey}; strings.Join(s3.puts, ",") != strings.Join(want, ",") {
		t.Fatalf("puts %v, want %v", s3.puts, want)
	}
}

func TestFailedUploadLeavesPointer(t *testing.T) {
	s3 := newFakeS3()
	old := build(t, "Old")
	mustPublish(t, s3, old)
	next := build(t, "Next")
	s3.fail[snapshotKey(next.BuildID())] = statusError(500)
	rev, err := ReadRevision(t.Context(), s3, bucket)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(t.Context(), s3, bucket, next, rev); err == nil {
		t.Fatal("publish succeeded despite failed upload")
	}
	store := newStore(s3)
	if _, err := store.Refresh(t.Context()); err != nil || store.Current().BuildID() != old.BuildID() {
		t.Fatalf("pointer moved: %v", err)
	}
}

func TestPublishNeverOverwritesArtifact(t *testing.T) {
	s3 := newFakeS3()
	snap := build(t, "Home")
	mustPublish(t, s3, snap)
	var status interface{ HTTPStatusCode() int }
	rev, err := ReadRevision(t.Context(), s3, bucket)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(t.Context(), s3, bucket, snap, rev); !errors.As(err, &status) || status.HTTPStatusCode() != 412 || errors.Is(err, ErrPointerChanged) {
		t.Fatalf("republish: %v", err)
	}
}

func TestPublishRefusesPointerFlippedSinceRevision(t *testing.T) {
	s3 := newFakeS3()
	first := build(t, "First")
	stale, err := ReadRevision(t.Context(), s3, bucket)
	if err != nil || stale != (Revision{}) {
		t.Fatalf("revision of missing pointer: %v %v", stale, err)
	}
	mustPublish(t, s3, first)

	// Both the zero revision and a revision read before the flip are stale.
	for _, base := range []Revision{stale, {etag: `"0"`}} {
		late := build(t, "Late")
		if _, err := Publish(t.Context(), s3, bucket, late, base); !errors.Is(err, ErrPointerChanged) {
			t.Fatalf("publish from stale revision %v: %v", base, err)
		}
	}
	store := newStore(s3)
	if _, err := store.Refresh(t.Context()); err != nil || store.Current().BuildID() != first.BuildID() {
		t.Fatalf("pointer moved: %v", err)
	}
}

func TestConcurrentConditionalWriteIsPointerChanged(t *testing.T) {
	s3 := newFakeS3()
	s3.fail[PointerKey] = statusError(409)
	if _, err := Publish(t.Context(), s3, bucket, build(t, "Home"), Revision{}); !errors.Is(err, ErrPointerChanged) {
		t.Fatalf("publish: %v", err)
	}
}

func TestReadRevisionFailsOnUnreadablePointer(t *testing.T) {
	s3 := newFakeS3()
	s3.fail[PointerKey] = statusError(403)
	if _, err := ReadRevision(t.Context(), s3, bucket); err == nil {
		t.Fatal("read revision of a forbidden pointer succeeded")
	}
}

// TestRandomHistoryServesOnlyCompleteGoodSnapshots drives random publishes,
// breakages and refreshes while readers run concurrently. Readers only ever
// see nil before the first load or a complete published snapshot, and the
// store serves the newest snapshot whose pointer and artifact were intact.
func TestRandomHistoryServesOnlyCompleteGoodSnapshots(t *testing.T) {
	pool := make([]*snapshot.Snapshot, 6)
	for i := range pool {
		pool[i] = build(t, fmt.Sprintf("Body %d", i))
	}
	complete := map[string]int{}
	for _, s := range pool {
		complete[s.BuildID()] = s.Envelopes()
	}

	for seed := range uint64(20) {
		rng := rand.New(rand.NewPCG(seed, 99))
		s3 := newFakeS3()
		store := newStore(s3)
		var want *snapshot.Snapshot
		published := map[string]bool{}

		stop := make(chan struct{})
		var readers sync.WaitGroup
		for range 4 {
			readers.Go(func() {
				for {
					select {
					case <-stop:
						return
					default:
					}
					if s := store.Current(); s != nil && complete[s.BuildID()] != s.Envelopes() {
						t.Errorf("reader saw incomplete snapshot %s", s.BuildID())
					}
				}
			})
		}
		for range 60 {
			switch rng.IntN(4) {
			case 0, 1:
				snap := pool[rng.IntN(len(pool))]
				if published[snap.BuildID()] {
					continue
				}
				mustPublish(t, s3, snap)
				published[snap.BuildID()] = true
				if _, err := store.Refresh(t.Context()); err != nil {
					t.Fatal(err)
				}
				want = snap
			case 2:
				s3.put(PointerKey, []byte(`{"format":1,"buildId":"X","snapshot":"snapshots/X.json.gz"}`))
				store.Refresh(t.Context())
			case 3:
				store.Refresh(t.Context())
			}
			if got := store.Current(); got != want && (got == nil || want == nil || got.BuildID() != want.BuildID()) {
				t.Fatalf("seed %d: serving %v, want %v", seed, got, want)
			}
		}
		close(stop)
		readers.Wait()
	}
}
