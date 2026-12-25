package dalgona

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/integrations/googlecalendar"
)

func TestDalgonaPolicyBoundaryLiteralInputAndRequestedInvolvement(t *testing.T) {
	ad := NewAdapter("sha256:pinned-dalgona-bin")
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)

	// DAL-A01: Stock daemon without agentPolicyV1 MUST fail closed without sending prompts
	err := ad.Negotiate(Capabilities{
		ExecutableDigest: "sha256:pinned-dalgona-bin",
		NativeProtocol:   "1",
		DeliveryMode:     "ordered-v1",
		Features:         map[string]bool{},
	})
	if domain.CodeOf(err) != domain.ErrDependencyUnavailable {
		t.Fatalf("expected missing agentPolicyV1 rejected, got %v", err)
	}
	if _, askErr := ad.AskBounded(context.Background(), "hello", domain.InvolvementHint, now); domain.CodeOf(askErr) != domain.ErrDependencyUnavailable {
		t.Fatalf("expected AskBounded blocked when unadmitted, got %v", askErr)
	}

	// DAL-A05: Forbidden routes denied by default
	if IsRouteAdmitted("command/exec") || IsRouteAdmitted("thread/start") || IsRouteAdmitted("thread/fork") {
		t.Fatal("forbidden coding or fork route was admitted")
	}
	if !IsRouteAdmitted("dalgona/thread/startWithPolicy") {
		t.Fatal("expected startWithPolicy admitted")
	}

	// DAL-A06: Path-based inputs and cwd overrides rejected before I/O
	if err := ValidateLiteralInputs([]TurnInput{{Kind: "local_image", Path: "/etc/passwd"}}, ""); domain.CodeOf(err) != domain.ErrAuthorityDenied {
		t.Fatalf("expected path-based input rejected, got %v", err)
	}
	if err := ValidateLiteralInputs([]TurnInput{{Kind: "literal_text", Text: "@secret.txt stays literal"}}, "/tmp"); domain.CodeOf(err) != domain.ErrAuthorityDenied {
		t.Fatalf("expected client cwd override rejected, got %v", err)
	}

	// Admit valid agentPolicyV1 daemon
	if err := ad.Negotiate(Capabilities{
		ExecutableDigest: "sha256:pinned-dalgona-bin",
		NativeProtocol:   "1",
		DeliveryMode:     "ordered-v1",
		Features:         map[string]bool{"agentPolicyV1": true},
	}); err != nil {
		t.Fatalf("expected valid negotiation, got %v", err)
	}

	// PROD-018 / PROD-A13: Requesting a hint returns a hint (no full draft), then requesting a draft returns a draft,
	// without granting execution authority!
	hintResp, err := ad.AskBounded(context.Background(), "quarterly accessibility migration memo", domain.InvolvementHint, now)
	if err != nil {
		t.Fatalf("hint ask failed: %v", err)
	}
	if !strings.HasPrefix(hintResp.OutputText, "Hint") || hintResp.ExecutionGranted {
		t.Fatalf("unexpected hint response: %+v", hintResp)
	}
	draftResp, err := ad.AskBounded(context.Background(), "quarterly accessibility migration memo", domain.InvolvementDraft, now.Add(10*time.Minute))
	if err != nil || !strings.HasPrefix(draftResp.OutputText, "Editable Draft") {
		t.Fatalf("unexpected draft response: %+v err=%v", draftResp, err)
	}

	// PRV-009 / PRV-018 / PRV-A15: Advancing past 24h rotates trace unit instead of extending old trace unit lifetime
	nextDayResp, err := ad.AskBounded(context.Background(), "new day note", domain.InvolvementHint, now.Add(25*time.Hour))
	if err != nil {
		t.Fatalf("next day ask: %v", err)
	}
	if nextDayResp.TraceUnitID == hintResp.TraceUnitID {
		t.Fatal("expected trace unit rotation after 24h lifetime expiry")
	}
}

func TestGoogleCalendarConditionalETagAndUnknownReconciliation(t *testing.T) {
	rec := googlecalendar.NewReconciler()
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)

	rec.MirrorConfirmed("acct-1", "primary", "ev-100", "etag-v1", "2026-12-25T14:00:00Z", "2026-12-25T15:00:00Z", now)
	if _, err := rec.QueueTimeMove("acct-1", "primary", "ev-100", "op-1", "2026-12-25T16:00:00Z", "2026-12-25T17:00:00Z"); err != nil {
		t.Fatalf("queue move: %v", err)
	}

	// CAL-A05: Remote organizer edit changed ETag to etag-v2 -> conditional write MUST conflict without overwriting!
	b, err := rec.AdmitAndApplyConditional("acct-1", "primary", "ev-100", "etag-v2", "etag-v3", false)
	if domain.CodeOf(err) != domain.ErrProviderConflict {
		t.Fatalf("expected provider_conflict, got %v", err)
	}
	if b.ConfirmedStartAt != "2026-12-25T14:00:00Z" || b.DesiredStartAt != "2026-12-25T16:00:00Z" {
		t.Fatalf("expected confirmed and desired preserved separately, got %+v", b)
	}

	// CAL-A09: Tombstoned deletion blocks stale page resurrection
	rec.RecordTombstone("acct-1", "primary", "ev-100")
	if _, ok := rec.MirrorConfirmed("acct-1", "primary", "ev-100", "etag-v1", "2026-12-25T14:00:00Z", "2026-12-25T15:00:00Z", now); ok {
		t.Fatal("stale provider page resurrected tombstoned event")
	}
}
