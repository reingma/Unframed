package api

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/reingma/Unframed/backend/internal/rebuild"
	"github.com/reingma/Unframed/backend/internal/snapshot"
)

const adminToken = "admin-0123456789abcdefghijklmnopqrstuv"

type fakeReloader struct {
	err    error
	queued bool
}

func (f fakeReloader) Reload(context.Context) (rebuild.Outcome, error) {
	return rebuild.Outcome{Queued: f.queued}, f.err
}
func (f fakeReloader) Last() rebuild.Outcome { return rebuild.Outcome{} }

func TestReloadStatusIsLogged(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{
		{ErrReloadUnavailable, http.StatusServiceUnavailable},
		{fmt.Errorf("%w: %w", rebuild.ErrStopped, context.Canceled), http.StatusServiceUnavailable},
		{context.Canceled, StatusClientClosedRequest},
		{context.DeadlineExceeded, http.StatusGatewayTimeout},
		{fmt.Errorf("%w: boom", rebuild.ErrBuildFailed), http.StatusInternalServerError},
	} {
		var logs bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logs, nil))
		h := New(&snapshot.Store{}, fakeReloader{err: tc.err}, Token{}, Token{value: adminToken}, logger)
		req := httptest.NewRequest(http.MethodPost, "/admin/reload", nil)
		req.Header.Set("Authorization", "Bearer "+adminToken)
		rec := httptest.NewRecorder()
		Observe(http.HandlerFunc(h.Reload), logger).ServeHTTP(rec, req)
		if rec.Code != tc.status || !strings.Contains(logs.String(), fmt.Sprintf(`"status":%d`, tc.status)) {
			t.Errorf("reload error %v: responded %d, logged\n%s\nwant %d", tc.err, rec.Code, logs.String(), tc.status)
		}
	}
}

func TestQueuedReloadIsAccepted(t *testing.T) {
	h := New(&snapshot.Store{}, fakeReloader{queued: true}, Token{}, Token{value: adminToken}, slog.New(slog.DiscardHandler))
	req := httptest.NewRequest(http.MethodPost, "/admin/reload", nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	rec := httptest.NewRecorder()
	h.Reload(rec, req)
	if rec.Code != http.StatusAccepted || strings.TrimSpace(rec.Body.String()) != `{"queued":true}` || rec.Header().Get(BuildIDHeader) != "" {
		t.Fatalf("responded %d %q, build %q", rec.Code, rec.Body.String(), rec.Header().Get(BuildIDHeader))
	}
}
