package snapshot

import (
	"bytes"
	"github.com/reingma/Unframed/backend/internal/build"
	"testing"
	"time"
)

func TestArtifactRoundTrip(t *testing.T) {
	s := &Snapshot{
		buildID:     "b1",
		builtAt:     time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC),
		manifest:    newDocument([]byte(`{"schemaVersion":1}`)),
		envelopes:   map[build.Key]Document{{URLPath: "/a", Draft: false}: newDocument([]byte(`{"x":1}`)), {URLPath: "/a", Draft: true}: newDocument([]byte(`{"x":2}`))},
		diagnostics: []Diagnostic{{Path: "p", URLPath: "/p", Message: "m"}},
	}
	data, err := s.MarshalArtifact()
	if err != nil {
		t.Fatal(err)
	}
	got, err := UnmarshalArtifact(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.BuildID() != s.BuildID() || !got.BuiltAt().Equal(s.BuiltAt()) || got.Manifest().Hash != s.Manifest().Hash {
		t.Fatalf("header mismatch: %+v", got)
	}
	for key, want := range s.envelopes {
		doc, ok := got.Envelope(key.URLPath, key.Draft)
		if !ok || !bytes.Equal(doc.JSON, want.JSON) || doc.Hash != want.Hash {
			t.Fatalf("envelope %v mismatch", key)
		}
	}
	if len(got.Diagnostics()) != 1 {
		t.Fatalf("diagnostics: %v", got.Diagnostics())
	}
	if _, err := UnmarshalArtifact(data[:len(data)/2]); err == nil {
		t.Fatal("truncated artifact decoded")
	}
}
