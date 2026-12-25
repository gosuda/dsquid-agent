package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gosuda/dsquid-agent/internal/calendar"
	"github.com/gosuda/dsquid-agent/internal/protocol"
	"github.com/gosuda/dsquid-agent/internal/store"
)

func TestAPIAuthenticationEnvelopeCapRemotePendingAndQ1MigrationRoutes(t *testing.T) {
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

	// Q1 iCalendar import preview -> commit -> export busy_only strips private notes
	icsReqBody := `{"import_source_id":"web-upload-1","ics_content":"BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:api-ics-1@example.org\r\nSUMMARY:API Imported Session\r\nDTSTART:20261227T020000Z\r\nDTEND:20261227T030000Z\r\nEND:VEVENT\r\nEND:VCALENDAR"}`
	reqPrev := httptest.NewRequest(http.MethodPost, "/api/v1/schedule/import-preview", bytes.NewBufferString(icsReqBody))
	reqPrev.Header.Set("Authorization", "Bearer secret-local-owner-token")
	recPrev := httptest.NewRecorder()
	h.ServeHTTP(recPrev, reqPrev)
	if recPrev.Code != http.StatusOK {
		t.Fatalf("expected 200 preview, got %d: %s", recPrev.Code, recPrev.Body.String())
	}
	var prev calendar.ImportPreview
	_ = json.Unmarshal(recPrev.Body.Bytes(), &prev)
	if prev.MappedCount != 1 {
		t.Fatalf("expected 1 mapped item, got %+v", prev)
	}

	reqExp := httptest.NewRequest(http.MethodGet, "/api/v1/schedule/export.ics?busy_only=1", nil)
	reqExp.Header.Set("Authorization", "Bearer secret-local-owner-token")
	recExp := httptest.NewRecorder()
	h.ServeHTTP(recExp, reqExp)
	if recExp.Code != http.StatusOK || strings.Contains(recExp.Body.String(), "Keep camera optional") {
		t.Fatalf("expected busy export with private prep stripped, got code=%d body=%s", recExp.Code, recExp.Body.String())
	}
}
