package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gosuda/dsquid-agent/internal/protocol"
	"github.com/gosuda/dsquid-agent/internal/store"
)

func TestAPIAuthenticationEnvelopeCapAndRemotePendingOwner(t *testing.T) {
	st, err := store.Open(":memory:", nil, nil, "linux-host", nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	st.SeedSyntheticDemo()

	srv := NewServer(st, nil, "secret-local-owner-token", "")
	h := srv.Handler()

	// Unauthenticated request MUST return 401 (ARC-010)
	reqUnauth := httptest.NewRequest(http.MethodGet, "/api/v1/snapshot", nil)
	recUnauth := httptest.NewRecorder()
	h.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", recUnauth.Code)
	}

	// Authenticated snapshot succeeds
	reqSnap := httptest.NewRequest(http.MethodGet, "/api/v1/snapshot", nil)
	reqSnap.Header.Set("Authorization", "Bearer secret-local-owner-token")
	recSnap := httptest.NewRecorder()
	h.ServeHTTP(recSnap, reqSnap)
	if recSnap.Code != http.StatusOK {
		t.Fatalf("expected 200 snapshot, got %d", recSnap.Code)
	}

	// Remote companion requesting focus stop returns pending_owner instead of claiming immediate silence (UX-009, API-011)
	stopCmd := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000701","idempotency_key":"00000000-0000-4000-8000-000000000702","operation":"focus.stop","target":{"kind":"focus_session","id":"00000000-0000-4000-8000-000000000703"},"precondition":{"kind":"revision","revision":0},"payload":{}}`
	reqRemote := httptest.NewRequest(http.MethodPost, "/api/v1/commands", bytes.NewBufferString(stopCmd))
	reqRemote.Header.Set("Authorization", "Bearer secret-local-owner-token")
	reqRemote.Header.Set("X-Agenda-Device-Role", "remote-companion")
	recRemote := httptest.NewRecorder()
	h.ServeHTTP(recRemote, reqRemote)
	var rep protocol.CommandReply
	if err := json.Unmarshal(recRemote.Body.Bytes(), &rep); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if rep.Outcome != protocol.OutcomePendingOwner {
		t.Fatalf("expected pending_owner for remote device command, got %+v", rep)
	}
}
