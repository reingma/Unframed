// Package api serves the current build snapshot as JSON: the manifest,
// published article envelopes, token-gated previews and diagnostics, and a
// token-gated reload. Requests read only the snapshot, never the
// content source.
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/julienschmidt/httprouter"
	"github.com/reingma/Unframed/backend/internal/content"
	"github.com/reingma/Unframed/backend/internal/rebuild"
	"github.com/reingma/Unframed/backend/internal/snapshot"
)

// ReloadTimeout bounds how long a reload request waits for its build. It is
// below the server's write timeout so the response can still be written.
const ReloadTimeout = 8 * time.Second

// Snapshots is the server-owned read side of the build output. A shared
// snapshot store can replace the in-process one behind it.
type Snapshots interface {
	Current() *snapshot.Snapshot
}

// BuildIDHeader names the build of the snapshot that answered. Next.js keys
// its cached manifest on it, so every response that reads a snapshot sets it.
const BuildIDHeader = "X-Build-ID"

// SnapshotStaleHeader marks an answer from the snapshot in memory after the
// pointer check failed, so it may be older than the published one. Next.js
// keeps such pages out of the CloudFront cache.
const SnapshotStaleHeader = "X-Snapshot-Stale"

// StatusClientClosedRequest is logged when the client disconnects before a
// response, following the nginx convention.
const StatusClientClosedRequest = 499

// ErrReloadUnavailable reports that this deployment cannot run or queue a
// reload now.
var ErrReloadUnavailable = errors.New("reload not available")

// Reloader runs reloads and reports the latest build outcome.
type Reloader interface {
	Reload(ctx context.Context) (rebuild.Outcome, error)
	Last() rebuild.Outcome
}

// Token is a server-only shared secret. The zero Token disables what it
// gates. Its String and LogValue never reveal the value.
type Token struct{ value string }

// Token lengths bound a token's entropy and size: 32 characters of the
// base64url alphabet carry 192 bits.
const (
	MinTokenLength = 32
	MaxTokenLength = 256
)

// ParseToken returns the Token for value; an empty value is the zero Token.
// A token must be MinTokenLength to MaxTokenLength characters of the URL-safe
// base64url alphabet [A-Za-z0-9_-], so it travels unescaped in a preview path.
func ParseToken(value string) (Token, error) {
	if value == "" {
		return Token{}, nil
	}
	if len(value) < MinTokenLength || len(value) > MaxTokenLength {
		return Token{}, fmt.Errorf("token must be %d to %d characters, got %d", MinTokenLength, MaxTokenLength, len(value))
	}
	for _, c := range []byte(value) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return Token{}, errors.New("token may contain only A-Z, a-z, 0-9, '_' and '-'")
		}
	}
	return Token{value: value}, nil
}

func (t Token) enabled() bool        { return t.value != "" }
func (t Token) String() string       { return "<redacted>" }
func (t Token) LogValue() slog.Value { return slog.StringValue("<redacted>") }
func (t Token) matches(got string) bool {
	return t.enabled() && subtle.ConstantTimeCompare([]byte(t.value), []byte(got)) == 1
}

// Handler serves the API routes.
type Handler struct {
	snapshots Snapshots
	rebuilds  Reloader
	preview   Token
	admin     Token
	logger    *slog.Logger
}

// New returns the API handlers. A zero preview token disables preview and
// diagnostics; a zero admin token disables reload.
func New(snapshots Snapshots, rebuilds Reloader, preview, admin Token, logger *slog.Logger) *Handler {
	return &Handler{snapshots: snapshots, rebuilds: rebuilds, preview: preview, admin: admin, logger: logger}
}

// Manifest serves the public manifest.
func (h *Handler) Manifest(w http.ResponseWriter, r *http.Request) {
	writeDocument(w, h.current(w, r).Manifest())
}

// Article serves the published envelope at the request's slug path.
func (h *Handler) Article(w http.ResponseWriter, r *http.Request) {
	s := h.current(w, r)
	urlPath, ok := articlePath(r)
	if !ok {
		h.notFound(w, r)
		return
	}
	doc, ok := s.Envelope(urlPath, false)
	if !ok {
		h.notFound(w, r)
		return
	}
	writeDocument(w, doc)
}

// PreviewArticle serves the draft at the slug path, or else the published
// envelope. A miss lists the validation errors that explain it.
func (h *Handler) PreviewArticle(w http.ResponseWriter, r *http.Request) {
	if !h.previewAllowed(r) {
		h.notFound(w, r)
		return
	}
	urlPath, ok := articlePath(r)
	if !ok {
		h.notFound(w, r)
		return
	}
	s := h.current(w, r)
	if doc, ok := s.Envelope(urlPath, true); ok {
		writeDocument(w, doc)
		return
	}
	if doc, ok := s.Envelope(urlPath, false); ok {
		writeDocument(w, doc)
		return
	}
	h.writeJSON(w, r, http.StatusNotFound, previewMiss{
		Error:       "not found",
		URLPath:     urlPath,
		BuildID:     s.BuildID(),
		Diagnostics: nonNil(s.DiagnosticsFor(urlPath)),
	})
}

type previewMiss struct {
	Error       string                `json:"error"`
	URLPath     string                `json:"urlPath"`
	BuildID     string                `json:"buildId"`
	Diagnostics []snapshot.Diagnostic `json:"diagnostics"`
}

// Diagnostics reports the serving snapshot, its validation errors and the
// latest build outcome, which may be a failure still served by an older
// snapshot.
func (h *Handler) Diagnostics(w http.ResponseWriter, r *http.Request) {
	if !h.previewAllowed(r) {
		h.notFound(w, r)
		return
	}
	s := h.current(w, r)
	diagnostics := s.Diagnostics()
	h.writeJSON(w, r, http.StatusOK, diagnosticsResponse{
		Serving: buildSummary{
			BuildID:          s.BuildID(),
			BuiltAt:          s.BuiltAt().UTC(),
			Envelopes:        s.Envelopes(),
			ValidationErrors: len(diagnostics),
		},
		Diagnostics: nonNil(diagnostics),
		LastBuild:   newLastBuild(h.rebuilds.Last()),
	})
}

type diagnosticsResponse struct {
	Serving     buildSummary          `json:"serving"`
	Diagnostics []snapshot.Diagnostic `json:"diagnostics"`
	LastBuild   lastBuild             `json:"lastBuild"`
}

type buildSummary struct {
	BuildID          string    `json:"buildId"`
	BuiltAt          time.Time `json:"builtAt,omitzero"`
	Envelopes        int       `json:"envelopes"`
	ValidationErrors int       `json:"validationErrors"`
}

type lastBuild struct {
	Trigger          rebuild.Trigger `json:"trigger"`
	Signals          int             `json:"signals"`
	Started          time.Time       `json:"started"`
	DurationMS       float64         `json:"durationMs"`
	Outcome          string          `json:"outcome"`
	BuildID          string          `json:"buildId,omitempty"`
	Envelopes        int             `json:"envelopes"`
	ValidationErrors int             `json:"validationErrors"`
	Error            string          `json:"error,omitempty"`
}

func newLastBuild(o rebuild.Outcome) lastBuild {
	last := lastBuild{
		Trigger:          o.Trigger,
		Signals:          o.Signals,
		Started:          o.Started.UTC(),
		DurationMS:       float64(o.Duration.Microseconds()) / 1000,
		Outcome:          "succeeded",
		BuildID:          o.BuildID,
		Envelopes:        o.Envelopes,
		ValidationErrors: o.ValidationErrors,
	}
	if o.Err != nil {
		last.Outcome, last.Error = "failed", o.Err.Error()
	}
	return last
}

// Reload runs a build that starts after the request and reports it, or
// answers 202 when the Reloader queued the build to run elsewhere. Only
// "Authorization: Bearer <admin token>" authorizes it.
func (h *Handler) Reload(w http.ResponseWriter, r *http.Request) {
	if !h.admin.enabled() {
		h.notFound(w, r)
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !h.admin.matches(token) {
		h.writeJSON(w, r, http.StatusUnauthorized, errorBody{Error: "unauthorized"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), ReloadTimeout)
	defer cancel()
	outcome, err := h.rebuilds.Reload(ctx)
	switch {
	case errors.Is(err, ErrReloadUnavailable):
		h.writeJSON(w, r, http.StatusServiceUnavailable, errorBody{Error: "reload not available"})
	case errors.Is(err, rebuild.ErrStopped):
		h.writeJSON(w, r, http.StatusServiceUnavailable, errorBody{Error: "server shutting down"})
	case errors.Is(err, rebuild.ErrBuildFailed):
		h.writeJSON(w, r, http.StatusInternalServerError, errorBody{Error: "build failed; see diagnostics"})
	case errors.Is(err, context.DeadlineExceeded):
		h.writeJSON(w, r, http.StatusGatewayTimeout, errorBody{Error: "reload timed out"})
	case err != nil:
		// The client went away; nobody reads the response, but the request
		// log records it as closed by the client.
		w.WriteHeader(StatusClientClosedRequest)
	case outcome.Queued:
		h.writeJSON(w, r, http.StatusAccepted, queuedResponse{Queued: true})
	default:
		setBuildID(r.Context(), outcome.BuildID)
		h.writeJSON(w, r, http.StatusOK, reloadResponse{
			BuildID:          outcome.BuildID,
			Envelopes:        outcome.Envelopes,
			ValidationErrors: outcome.ValidationErrors,
		})
	}
}

type reloadResponse struct {
	BuildID          string `json:"buildId"`
	Envelopes        int    `json:"envelopes"`
	ValidationErrors int    `json:"validationErrors"`
}

type queuedResponse struct {
	Queued bool `json:"queued"`
}

type errorBody struct {
	Error string `json:"error"`
}

func (h *Handler) previewAllowed(r *http.Request) bool {
	return h.preview.matches(httprouter.ParamsFromContext(r.Context()).ByName("token"))
}

// current reads the serving snapshot once per request, records its build ID
// for the request log and sets it as the X-Build-ID response header.
func (h *Handler) current(w http.ResponseWriter, r *http.Request) *snapshot.Snapshot {
	s := h.snapshots.Current()
	setBuildID(r.Context(), s.BuildID())
	w.Header().Set(BuildIDHeader, s.BuildID())
	return s
}

// notFound is the one public miss response, so it reveals nothing about why.
func (h *Handler) notFound(w http.ResponseWriter, r *http.Request) {
	h.writeJSON(w, r, http.StatusNotFound, errorBody{Error: "not found"})
}

// NotFound serves the generic miss for unregistered routes.
func (h *Handler) NotFound() http.Handler { return http.HandlerFunc(h.notFound) }

func (h *Handler) writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.MarshalWrite(w, v); err != nil {
		h.logger.WarnContext(r.Context(), "failed to write JSON response", "error", err, requestIDAttr(r.Context()))
	}
}

func writeDocument(w http.ResponseWriter, doc snapshot.Document) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(doc.JSON)
}

// articlePath parses the catch-all slug path of an article route into a URL
// path: "" is the root ("/"), otherwise each segment must be a lowercase slug.
// Encoded separators, dot segments, empty segments and trailing slashes fail.
func articlePath(r *http.Request) (string, bool) {
	escaped := strings.ToLower(r.URL.EscapedPath())
	if strings.Contains(escaped, "%2f") || strings.Contains(escaped, "%5c") {
		return "", false
	}
	raw := strings.TrimPrefix(httprouter.ParamsFromContext(r.Context()).ByName("path"), "/")
	if raw == "" {
		return "/", true
	}
	for segment := range strings.SplitSeq(raw, "/") {
		if _, err := content.ParseSlug(segment); err != nil {
			return "", false
		}
	}
	return "/" + raw, true
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
