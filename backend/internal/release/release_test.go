package release

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"

	"github.com/reingma/Unframed/backend/internal/content"
	"github.com/reingma/Unframed/backend/internal/content/contenttest"
	"github.com/reingma/Unframed/backend/internal/content/s3source"
	"github.com/reingma/Unframed/backend/internal/event"
	"github.com/reingma/Unframed/backend/internal/s3snapshot"
	"github.com/reingma/Unframed/backend/internal/snapshot"
)

const siteConfig = "title = \"Unframed\"\n[theme]\naccent = \"#336699\"\nbackground = \"#FFFFFF\"\ntext = \"#111111\"\n"

// journal records the order of side effects across fakes.
type journal struct {
	mu      sync.Mutex
	entries []string
}

func (j *journal) add(entry string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.entries = append(j.entries, entry)
}

func (j *journal) list() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.entries)
}

// fakeEdge records invalidations and the build the pointer named when each
// started, so tests can check it never runs before the flip.
type fakeEdge struct {
	journal  *journal
	bucket   *contenttest.Bucket
	err      error
	mu       sync.Mutex
	pointers []string
}

func (f *fakeEdge) Invalidate(ctx context.Context, buildID string) (string, error) {
	f.journal.add("invalidate " + buildID)
	if f.err != nil {
		return "", f.err
	}
	pointer := serving(ctx, f.bucket).BuildID()
	f.mu.Lock()
	f.pointers = append(f.pointers, pointer)
	f.mu.Unlock()
	return "I-" + buildID, nil
}

type fakeEvents struct {
	journal *journal
	err     error
	mu      sync.Mutex
	builds  [][]event.Event
}

func (f *fakeEvents) Publish(_ context.Context, events []event.Event) error {
	f.journal.add("fanout " + events[0].BuildID)
	f.mu.Lock()
	f.builds = append(f.builds, events)
	f.mu.Unlock()
	return f.err
}

type env struct {
	content   *contenttest.Bucket
	snapshots *contenttest.Bucket
	journal   *journal
	edge      *fakeEdge
	events    *fakeEvents
}

func newEnv(home string) *env {
	e := &env{content: contenttest.NewBucket("content"), snapshots: contenttest.NewBucket("snapshots"), journal: &journal{}}
	e.content.Put(".configuration", siteConfig)
	e.content.Put("index.md", home+"\n")
	e.content.Put("Essays/One.md", "One.\n")
	e.edge = &fakeEdge{journal: e.journal, bucket: e.snapshots}
	e.events = &fakeEvents{journal: e.journal}
	return e
}

func (e *env) pipeline(source content.Source, attempts int) Pipeline {
	if source == nil {
		source = s3source.New(e.content, e.content.Name, slog.New(slog.DiscardHandler))
	}
	return Pipeline{
		Source: source, Snapshots: e.snapshots, Bucket: e.snapshots.Name,
		Edge: e.edge, Events: e.events, Attempts: attempts, Logger: slog.New(slog.DiscardHandler),
	}
}

func serving(ctx context.Context, bucket *contenttest.Bucket) *snapshot.Snapshot {
	store := s3snapshot.NewStore(bucket, bucket.Name, slog.New(slog.DiscardHandler))
	store.Refresh(ctx)
	return store.Current()
}

func homeHas(t *testing.T, snap *snapshot.Snapshot, text string) bool {
	t.Helper()
	if snap == nil {
		return false
	}
	doc, ok := snap.Envelope("/", false)
	if !ok {
		t.Fatal("no home envelope")
	}
	return bytes.Contains(doc.JSON, []byte(text))
}

// pausedSource holds its first build after listing until resume closes.
type pausedSource struct {
	content.Source
	listed, resume chan struct{}
	once           sync.Once
}

func pause(source content.Source) *pausedSource {
	return &pausedSource{Source: source, listed: make(chan struct{}), resume: make(chan struct{})}
}

func (s *pausedSource) Files(ctx context.Context) ([]content.File, error) {
	files, err := s.Source.Files(ctx)
	s.once.Do(func() {
		close(s.listed)
		<-s.resume
	})
	return files, err
}

func TestRunFlipsThenInvalidatesThenFansOut(t *testing.T) {
	e := newEnv("Home")
	result, err := e.pipeline(nil, 1).Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	id := result.BuildID
	if got := serving(t.Context(), e.snapshots); got == nil || got.BuildID() != id {
		t.Fatalf("serving %v, want %s", got, id)
	}
	if want := []string{"invalidate " + id, "fanout " + id}; !slices.Equal(e.journal.list(), want) {
		t.Fatalf("side effects %v, want %v", e.journal.list(), want)
	}
	if !slices.Equal(e.edge.pointers, []string{id}) {
		t.Fatalf("invalidated while the pointer named %v", e.edge.pointers)
	}
	if result.Invalidation != "I-"+id || result.Attempts != 1 || result.Events != 2 || result.Published.BuildID != id {
		t.Fatalf("result %+v", result)
	}
	for _, ev := range e.events.builds[0] {
		if ev.BuildID != id || ev.Kind != event.KindArticlePublished {
			t.Fatalf("event %+v", ev)
		}
	}
}

func TestOverlappingRunEndsOnNewerListing(t *testing.T) {
	e := newEnv("First")
	slow := pause(s3source.New(e.content, e.content.Name, slog.New(slog.DiscardHandler)))
	done := make(chan Result)
	go func() {
		result, err := e.pipeline(slow, 3).Run(context.Background())
		if err != nil {
			t.Error(err)
		}
		done <- result
	}()
	<-slow.listed
	e.content.Put("index.md", "Second\n")
	fast, err := e.pipeline(nil, 3).Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	close(slow.resume)
	late := <-done

	if late.Attempts != 2 {
		t.Fatalf("slow run took %d attempts, want 2", late.Attempts)
	}
	got := serving(t.Context(), e.snapshots)
	if got.BuildID() != late.BuildID || !homeHas(t, got, "Second") {
		t.Fatalf("serving %s, want the slow run's rebuild %s of the second upload", got.BuildID(), late.BuildID)
	}
	// The refused build announced nothing.
	want := []string{"invalidate " + fast.BuildID, "fanout " + fast.BuildID, "invalidate " + late.BuildID, "fanout " + late.BuildID}
	if !slices.Equal(e.journal.list(), want) {
		t.Fatalf("side effects %v, want %v", e.journal.list(), want)
	}
}

func TestRefusedFlipWithoutAttemptsLeftKeepsNewerPointer(t *testing.T) {
	e := newEnv("First")
	slow := pause(s3source.New(e.content, e.content.Name, slog.New(slog.DiscardHandler)))
	errs := make(chan error)
	go func() {
		_, err := e.pipeline(slow, 1).Run(context.Background())
		errs <- err
	}()
	<-slow.listed
	fast, err := e.pipeline(nil, 1).Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	close(slow.resume)
	if err := <-errs; !errors.Is(err, s3snapshot.ErrPointerChanged) {
		t.Fatalf("slow run: %v", err)
	}
	if got := serving(t.Context(), e.snapshots); got.BuildID() != fast.BuildID {
		t.Fatalf("serving %s, want %s", got.BuildID(), fast.BuildID)
	}
	if len(e.journal.list()) != 2 {
		t.Fatalf("refused run had side effects: %v", e.journal.list())
	}
}

func TestFailedBuildLeavesPointer(t *testing.T) {
	e := newEnv("Home")
	good, err := e.pipeline(nil, 1).Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	broken := s3source.New(e.content, "missing", slog.New(slog.DiscardHandler))
	if _, err := e.pipeline(broken, 3).Run(t.Context()); err == nil {
		t.Fatal("run succeeded without a readable source")
	}
	e.snapshots.FailPut[s3snapshot.PointerKey] = contenttest.StatusError(500)
	if _, err := e.pipeline(nil, 3).Run(t.Context()); err == nil || errors.Is(err, s3snapshot.ErrPointerChanged) {
		t.Fatalf("run with a failing flip: %v", err)
	}
	if got := serving(t.Context(), e.snapshots); got.BuildID() != good.BuildID {
		t.Fatalf("serving %s, want %s", got.BuildID(), good.BuildID)
	}
	if len(e.journal.list()) != 2 {
		t.Fatalf("failed runs had side effects: %v", e.journal.list())
	}
}

func TestFanoutFailureDoesNotFailRun(t *testing.T) {
	e := newEnv("Home")
	e.events.err = errors.New("sns down")
	result, err := e.pipeline(nil, 1).Run(t.Context())
	if err != nil || result.FanoutErr == nil {
		t.Fatalf("run err %v, fanout err %v", err, result.FanoutErr)
	}
	if got := serving(t.Context(), e.snapshots); got.BuildID() != result.BuildID {
		t.Fatal("snapshot not live")
	}
}

func TestInvalidationFailureFailsRunAfterFlip(t *testing.T) {
	e := newEnv("Home")
	e.edge.err = errors.New("throttled")
	result, err := e.pipeline(nil, 3).Run(t.Context())
	if !errors.Is(err, ErrInvalidate) || result.Attempts != 1 {
		t.Fatalf("run: %v after %d attempts", err, result.Attempts)
	}
	if got := serving(t.Context(), e.snapshots); got.BuildID() != result.BuildID {
		t.Fatal("pointer did not flip")
	}
	if e.events.builds != nil {
		t.Fatal("fanned out despite the failed invalidation")
	}
}

func TestRepeatedRunsAreHarmless(t *testing.T) {
	e := newEnv("Home")
	for range 3 {
		result, err := e.pipeline(nil, 1).Run(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if got := serving(t.Context(), e.snapshots); got.BuildID() != result.BuildID || !homeHas(t, got, "Home") {
			t.Fatalf("serving %s, want %s", got.BuildID(), result.BuildID)
		}
	}
}

// TestConcurrentRunsServeLastUpload overlaps runs with uploads. Every run
// that starts after the last upload has to leave that upload live, however
// the flips interleave.
func TestConcurrentRunsServeLastUpload(t *testing.T) {
	for seed := range uint64(10) {
		rng := rand.New(rand.NewPCG(seed, 39))
		e := newEnv("Upload 0")
		e.edge, e.events = &fakeEdge{journal: e.journal, bucket: e.snapshots}, &fakeEvents{journal: e.journal}
		var runs sync.WaitGroup
		start := func() {
			runs.Go(func() {
				if _, err := e.pipeline(nil, 100).Run(context.Background()); err != nil {
					t.Error(err)
				}
			})
		}
		uploads := 1 + rng.IntN(5)
		for i := 1; i <= uploads; i++ {
			for range rng.IntN(3) {
				start()
			}
			e.content.Put("index.md", fmt.Sprintf("Upload %d\n", i))
		}
		start()
		runs.Wait()
		if got := serving(t.Context(), e.snapshots); !homeHas(t, got, fmt.Sprintf("Upload %d", uploads)) {
			t.Fatalf("seed %d: serving %s, which lacks upload %d", seed, got.BuildID(), uploads)
		}
	}
}
