package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gosuda/dsquid-agent/internal/calendar"
	"github.com/gosuda/dsquid-agent/internal/plugins"
	"github.com/gosuda/dsquid-agent/internal/protocol"
	"github.com/gosuda/dsquid-agent/internal/store"
)

func TestAPIAuthenticationEnvelopeCapRemotePendingQ1WASIPluginAndErasureRoutes(t *testing.T) {
	st, err := store.Open(":memory:", nil, nil, "linux-host", nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	st.SeedSyntheticDemo()

	srv := NewServer(st, nil, "secret-local-owner-token", "")
	h := srv.Handler()
	authHdr := "Bearer secret-local-owner-token"

	// Unauthenticated request MUST return 401 (ARC-010)
	reqUnauth := httptest.NewRequest(http.MethodGet, "/api/v1/snapshot", nil)
	recUnauth := httptest.NewRecorder()
	h.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", recUnauth.Code)
	}

	// Authenticated snapshot & derived timeline succeed
	reqTl := httptest.NewRequest(http.MethodGet, "/api/v1/schedule/timeline?stale_source=google:work", nil)
	reqTl.Header.Set("Authorization", authHdr)
	recTl := httptest.NewRecorder()
	h.ServeHTTP(recTl, reqTl)
	if recTl.Code != http.StatusOK || !strings.Contains(recTl.Body.String(), "stale_coverage") {
		t.Fatalf("expected 200 timeline with stale coverage marker, got %d: %s", recTl.Code, recTl.Body.String())
	}

	// Oversized JSON body MUST return 413 Request Entity Too Large (API-014)
	hugeBundle := `{"device_id":"` + strings.Repeat("x", 9000) + `"}`
	reqHuge := httptest.NewRequest(http.MethodPost, "/api/v1/bundles/issue", bytes.NewBufferString(hugeBundle))
	reqHuge.Header.Set("Authorization", authHdr)
	recHuge := httptest.NewRecorder()
	h.ServeHTTP(recHuge, reqHuge)
	if recHuge.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized bundle body, got %d: %s", recHuge.Code, recHuge.Body.String())
	}

	// Trailing concatenated JSON MUST return 400 Bad Request
	trailingBody := `{"device_id":"android-companion"}{"device_id":"extra"}`
	reqTrail := httptest.NewRequest(http.MethodPost, "/api/v1/bundles/issue", bytes.NewBufferString(trailingBody))
	reqTrail.Header.Set("Authorization", authHdr)
	recTrail := httptest.NewRecorder()
	h.ServeHTTP(recTrail, reqTrail)
	if recTrail.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for trailing concatenated JSON, got %d: %s", recTrail.Code, recTrail.Body.String())
	}

	// Remote companion requesting focus stop returns pending_owner instead of claiming immediate silence (UX-009, API-011)
	stopCmd := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000701","idempotency_key":"00000000-0000-4000-8000-000000000702","operation":"focus.stop","target":{"kind":"focus_session","id":"00000000-0000-4000-8000-000000000703"},"precondition":{"kind":"revision","revision":0},"payload":{}}`
	reqRemote := httptest.NewRequest(http.MethodPost, "/api/v1/commands", bytes.NewBufferString(stopCmd))
	reqRemote.Header.Set("Authorization", authHdr)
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

	// Q1 iCalendar import preview & sanitized Busy export
	icsReqBody := `{"import_source_id":"web-upload-1","ics_content":"BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:api-ics-1@example.org\r\nSUMMARY:API Imported Session\r\nDTSTART:20261227T020000Z\r\nDTEND:20261227T030000Z\r\nEND:VEVENT\r\nEND:VCALENDAR"}`
	reqPrev := httptest.NewRequest(http.MethodPost, "/api/v1/schedule/import-preview", bytes.NewBufferString(icsReqBody))
	reqPrev.Header.Set("Authorization", authHdr)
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
	reqExp.Header.Set("Authorization", authHdr)
	recExp := httptest.NewRecorder()
	h.ServeHTTP(recExp, reqExp)
	if recExp.Code != http.StatusOK || strings.Contains(recExp.Body.String(), "Keep camera optional") {
		t.Fatalf("expected busy export with private prep stripped, got code=%d body=%s", recExp.Code, recExp.Body.String())
	}

	// Advance seeded task 1 revision (1 -> 2) via task.start, then verify WASI pacing plugin still succeeds cleanly!
	startTaskCmd := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000711","idempotency_key":"00000000-0000-4000-8000-000000000712","operation":"task.start","target":{"kind":"task","id":"30000000-0000-4000-8000-000000000001"},"precondition":{"kind":"revision","revision":1},"payload":{}}`
	reqStart := httptest.NewRequest(http.MethodPost, "/api/v1/commands", bytes.NewBufferString(startTaskCmd))
	reqStart.Header.Set("Authorization", authHdr)
	recStart := httptest.NewRecorder()
	h.ServeHTTP(recStart, reqStart)
	if recStart.Code != http.StatusOK {
		t.Fatalf("expected task.start 200, got %d: %s", recStart.Code, recStart.Body.String())
	}

	reqPlug := httptest.NewRequest(http.MethodPost, "/api/v1/plugins/invoke", bytes.NewBufferString(`{"package_id":"agenda.plugin.gentle-pacing","operation":"propose_pacing"}`))
	reqPlug.Header.Set("Authorization", authHdr)
	recPlug := httptest.NewRecorder()
	h.ServeHTTP(recPlug, reqPlug)
	if recPlug.Code != http.StatusOK {
		t.Fatalf("expected 200 WASI plugin proposal after task revision advance, got %d: %s", recPlug.Code, recPlug.Body.String())
	}
	var plugProp plugins.GuestProposalOutput
	_ = json.Unmarshal(recPlug.Body.Bytes(), &plugProp)
	if len(plugProp.Placements) != 1 || plugProp.Placements[0].BaseRevision != 2 {
		t.Fatalf("expected 1 WASI placement at revision 2, got %+v", plugProp)
	}

	// G1 Bounded Research-to-Brief route blocks SSRF while admitting HTTPS W3C source
	resBody := `{"topic":"Accessible Timers","involvement":"finished_artifact","save_to_store":true,"sources":[{"id":"s1","title":"W3C","url":"https://www.w3.org/TR/WCAG22/","excerpt":"Allow pausing timers.","fetched_at":"2026-12-25T10:00:00Z","available":true},{"id":"s2","title":"SSRF","url":"https://169.254.169.254/meta","available":true}]}`
	reqRes := httptest.NewRequest(http.MethodPost, "/api/v1/research", bytes.NewBufferString(resBody))
	reqRes.Header.Set("Authorization", authHdr)
	recRes := httptest.NewRecorder()
	h.ServeHTTP(recRes, reqRes)
	if recRes.Code != http.StatusOK || !strings.Contains(recRes.Body.String(), "Blocked unsafe source") {
		t.Fatalf("expected 200 research brief with SSRF source flagged, got %d: %s", recRes.Code, recRes.Body.String())
	}

	// M1 7-day Schedule Bundle route
	reqBnd := httptest.NewRequest(http.MethodPost, "/api/v1/bundles/issue", bytes.NewBufferString(`{"device_id":"android-companion","coverage_days":7}`))
	reqBnd.Header.Set("Authorization", authHdr)
	recBnd := httptest.NewRecorder()
	h.ServeHTTP(recBnd, reqBnd)
	if recBnd.Code != http.StatusOK || !strings.Contains(recBnd.Body.String(), "android-companion") {
		t.Fatalf("expected 200 bundle issue, got %d: %s", recBnd.Code, recBnd.Body.String())
	}

	// PRV Scoped Erasure route with offline paired phone reports pending_device_ack separately
	reqEr := httptest.NewRequest(http.MethodPost, "/api/v1/erasure", bytes.NewBufferString(`{"scope_id":"api-er-1","targets":[{"kind":"task","id":"30000000-0000-4000-8000-000000000003"}],"paired_device_online":false,"authorize_provider_delete":false}`))
	reqEr.Header.Set("Authorization", authHdr)
	recEr := httptest.NewRecorder()
	h.ServeHTTP(recEr, reqEr)
	if recEr.Code != http.StatusOK || !strings.Contains(recEr.Body.String(), "pending_device_ack") {
		t.Fatalf("expected 200 scoped erasure receipt with pending_device_ack, got %d: %s", recEr.Code, recEr.Body.String())
	}
}

func TestAPIRSVPBackupRestoreAndMonotonicBundles(t *testing.T) {
	st, err := store.Open(":memory:", nil, nil, "linux-host", nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	st.SeedSyntheticDemo()

	srv := NewServer(st, nil, "test-owner-secret", "")
	h := srv.Handler()

	// Capabilities must advertise event.rsvp
	reqCap := httptest.NewRequest("GET", "/api/v1/capabilities", nil)
	recCap := httptest.NewRecorder()
	h.ServeHTTP(recCap, reqCap)
	if recCap.Code != http.StatusOK || !strings.Contains(recCap.Body.String(), `"event.rsvp"`) {
		t.Fatalf("expected event.rsvp in capabilities, got %d: %s", recCap.Code, recCap.Body.String())
	}

	// Zero-reason attendee RSVP on seeded foreign-organized event
	rsvpBody := `{"schema_version":"1","command_id":"11111111-1111-4111-8111-111111111111","idempotency_key":"22222222-2222-4222-8222-222222222222","operation":"event.rsvp","target":{"kind":"event","id":"40000000-0000-4000-8000-000000000001"},"precondition":{"kind":"revision","revision":0},"payload":{"status":"tentative"}}`
	reqRSVP := httptest.NewRequest("POST", "/api/v1/commands", strings.NewReader(rsvpBody))
	reqRSVP.Header.Set("Authorization", "Bearer test-owner-secret")
	recRSVP := httptest.NewRecorder()
	h.ServeHTTP(recRSVP, reqRSVP)
	if recRSVP.Code != http.StatusOK || !strings.Contains(recRSVP.Body.String(), `"committed"`) {
		t.Fatalf("expected 200 committed on event.rsvp, got %d: %s", recRSVP.Code, recRSVP.Body.String())
	}

	// Export managed backup -> restore managed backup -> quarantine queued outbox effect
	reqExp := httptest.NewRequest("POST", "/api/v1/backups/export", nil)
	reqExp.Header.Set("Authorization", "Bearer test-owner-secret")
	recExp := httptest.NewRecorder()
	h.ServeHTTP(recExp, reqExp)
	if recExp.Code != http.StatusOK {
		t.Fatalf("expected 200 backup export, got %d: %s", recExp.Code, recExp.Body.String())
	}
	backupJSON := recExp.Body.String()

	// Non-destructive backup verification (/api/v1/backups/verify) must NOT cancel queued RSVP outbox write
	reqVer := httptest.NewRequest("POST", "/api/v1/backups/verify", strings.NewReader(backupJSON))
	reqVer.Header.Set("Authorization", "Bearer test-owner-secret")
	recVer := httptest.NewRecorder()
	h.ServeHTTP(recVer, reqVer)
	if recVer.Code != http.StatusOK || !strings.Contains(recVer.Body.String(), `"rehearsal_only":true`) || !strings.Contains(recVer.Body.String(), `"quarantined_outbox_count":1`) {
		t.Fatalf("expected 200 read-only backup verify reporting 1 active outbox effect, got %d: %s", recVer.Code, recVer.Body.String())
	}
	snapMid, sErr := st.Snapshot()
	if sErr != nil || len(snapMid.Outbox) == 0 || snapMid.Outbox[0].State != "queued" {
		t.Fatalf("expected queued RSVP outbox effect preserved after /api/v1/backups/verify, got %+v err=%v", snapMid.Outbox, sErr)
	}

	reqRes := httptest.NewRequest("POST", "/api/v1/backups/restore", strings.NewReader(backupJSON))
	reqRes.Header.Set("Authorization", "Bearer test-owner-secret")
	recRes := httptest.NewRecorder()
	h.ServeHTTP(recRes, reqRes)
	if recRes.Code != http.StatusOK || !strings.Contains(recRes.Body.String(), `"quarantined_outbox_count":1`) {
		t.Fatalf("expected 200 backup restore quarantining 1 queued RSVP outbox effect, got %d: %s", recRes.Code, recRes.Body.String())
	}

	// Monotonic bundle issuance
	for _, wantID := range []string{`"bundle_id":"bundle-1"`, `"bundle_id":"bundle-2"`} {
		reqB := httptest.NewRequest("POST", "/api/v1/bundles/issue", strings.NewReader(`{"device_id":"pixel-9","coverage_days":7}`))
		reqB.Header.Set("Authorization", "Bearer test-owner-secret")
		recB := httptest.NewRecorder()
		h.ServeHTTP(recB, reqB)
		if recB.Code != http.StatusOK || !strings.Contains(recB.Body.String(), wantID) {
			t.Fatalf("expected %s, got %d: %s", wantID, recB.Code, recB.Body.String())
		}
	}
}
