package snapshot

import (
	"bytes"
	"compress/gzip"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/reingma/Unframed/backend/internal/build"
)

// ArtifactFormat versions the serialized snapshot. A loader rejects any
// other version instead of guessing at its layout.
const ArtifactFormat = 1

type artifact struct {
	Format      int                `json:"format"`
	BuildID     string             `json:"buildId"`
	BuiltAt     time.Time          `json:"builtAt"`
	Manifest    jsontext.Value     `json:"manifest"`
	Envelopes   []artifactEnvelope `json:"envelopes"`
	Diagnostics []Diagnostic       `json:"diagnostics"`
}

type artifactEnvelope struct {
	URLPath  string         `json:"urlPath"`
	Draft    bool           `json:"draft"`
	Document jsontext.Value `json:"document"`
}

// MarshalArtifact encodes s as gzip-compressed JSON that UnmarshalArtifact
// restores.
func (s *Snapshot) MarshalArtifact() ([]byte, error) {
	a := artifact{
		Format:      ArtifactFormat,
		BuildID:     s.buildID,
		BuiltAt:     s.builtAt,
		Manifest:    s.manifest.JSON,
		Envelopes:   make([]artifactEnvelope, 0, len(s.envelopes)),
		Diagnostics: s.diagnostics,
	}
	for key, doc := range s.envelopes {
		a.Envelopes = append(a.Envelopes, artifactEnvelope{URLPath: key.URLPath, Draft: key.Draft, Document: doc.JSON})
	}
	// Map order is random; sorting makes equal snapshots encode to equal bytes.
	slices.SortFunc(a.Envelopes, func(x, y artifactEnvelope) int {
		if c := strings.Compare(x.URLPath, y.URLPath); c != 0 {
			return c
		}
		switch {
		case x.Draft == y.Draft:
			return 0
		case y.Draft:
			return -1
		}
		return 1
	})
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := json.MarshalWrite(zw, a); err != nil {
		return nil, fmt.Errorf("encode snapshot artifact: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("compress snapshot artifact: %w", err)
	}
	return buf.Bytes(), nil
}

// UnmarshalArtifact decodes an artifact written by MarshalArtifact.
func UnmarshalArtifact(data []byte) (*Snapshot, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decompress snapshot artifact: %w", err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return nil, fmt.Errorf("decompress snapshot artifact: %w", err)
	}
	var a artifact
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, fmt.Errorf("decode snapshot artifact: %w", err)
	}
	if a.Format != ArtifactFormat {
		return nil, fmt.Errorf("unsupported snapshot artifact format %d", a.Format)
	}
	if a.BuildID == "" {
		return nil, fmt.Errorf("snapshot artifact has no build ID")
	}
	if len(a.Manifest) == 0 {
		return nil, fmt.Errorf("snapshot artifact has no manifest")
	}
	s := &Snapshot{
		buildID:     a.BuildID,
		builtAt:     a.BuiltAt,
		manifest:    newDocument(a.Manifest),
		envelopes:   make(map[build.Key]Document, len(a.Envelopes)),
		diagnostics: a.Diagnostics,
	}
	for _, e := range a.Envelopes {
		key := build.Key{URLPath: e.URLPath, Draft: e.Draft}
		if _, dup := s.envelopes[key]; dup || len(e.Document) == 0 {
			return nil, fmt.Errorf("snapshot artifact has a duplicate or empty envelope for %q", e.URLPath)
		}
		s.envelopes[build.Key{URLPath: e.URLPath, Draft: e.Draft}] = newDocument(e.Document)
	}
	return s, nil
}
