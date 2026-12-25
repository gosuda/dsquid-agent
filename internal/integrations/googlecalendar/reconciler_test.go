package googlecalendar

import (
	"testing"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

func TestGenerationStagedSyncAmbiguous404AttendeeRSVPAndPartialPlan(t *testing.T) {
	rec := NewReconciler()
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)

	rec.MirrorConfirmed("acct-1", "primary", "ev-keep", "e1", "2026-12-25T10:00:00Z", "2026-12-25T11:00:00Z", now)
	rec.MirrorConfirmed("acct-1", "primary", "ev-gone", "e2", "2026-12-25T12:00:00Z", "2026-12-25T13:00:00Z", now)
	rec.MirrorConfirmed("acct-1", "primary", "ev-pending", "e3", "2026-12-25T14:00:00Z", "2026-12-25T15:00:00Z", now)
	_, _ = rec.QueueTimeMove("acct-1", "primary", "ev-pending", "op-move", "2026-12-25T16:00:00Z", "2026-12-25T17:00:00Z")

	// CAL-014 / CAL-A08: Interrupted generation does NOT prune ev-gone; completing generation prunes ev-gone while preserving ev-pending!
	gen := rec.BeginFullRefresh("gen-1", "acct-1", "primary")
	n1 := rec.ApplyRefreshPage(gen, "page-1", []InboundEventFact{{ObjectID: "ev-keep", ETag: "e1b", StartAt: "2026-12-25T10:00:00Z", EndAt: "2026-12-25T11:00:00Z"}}, now)
	nDup := rec.ApplyRefreshPage(gen, "page-1", []InboundEventFact{{ObjectID: "ev-keep", ETag: "e1b", StartAt: "2026-12-25T10:00:00Z", EndAt: "2026-12-25T11:00:00Z"}}, now)
	if n1 != 1 || nDup != 0 {
		t.Fatalf("expected idempotent page replay, got n1=%d nDup=%d", n1, nDup)
	}
	pruned, tok, err := rec.CompleteFullRefresh(gen, "sync-tok-2")
	if err != nil || pruned != 1 || tok != "sync-tok-2" {
		t.Fatalf("expected 1 pruned (ev-gone) and ev-pending preserved, got pruned=%d tok=%s err=%v", pruned, tok, err)
	}

	// CAL-015 / CAL-A09: Ambiguous 404 without verified permissions MUST NOT delete record
	if deleted, _ := rec.HandleAmbiguousReadFailure("acct-1", "primary", "ev-keep", 404, false); deleted {
		t.Fatal("ambiguous 404 falsely deleted provider event")
	}

	// CAL-007 / PRV-006: Foreign organizer time move refused; decline RSVP succeeds with empty personal justification
	if _, err := ValidateAttendeeRSVP("accepted", false, true); domain.CodeOf(err) != domain.ErrAuthorityDenied {
		t.Fatalf("expected foreign-organizer time edit rejected, got %v", err)
	}
	rsvp, err := ValidateAttendeeRSVP("declined", false, false)
	if err != nil || rsvp.Comment != "" {
		t.Fatalf("expected clean decline RSVP with zero personal reason required, got %+v err=%v", rsvp, err)
	}

	// CAL-013 / CAL-A07: Partial multi-operation plan summary retry-scopes only failed operation
	rep := SummarizeMultiOpOutcomes([]PlanOperationOutcome{
		{OperationID: "op-1", ObjectID: "ev-1", State: EffectConfirmed},
		{OperationID: "op-2", ObjectID: "ev-2", State: EffectConflict},
		{OperationID: "op-3", ObjectID: "ev-3", State: EffectFailed},
	})
	if !rep.PartialApplication || len(rep.RetryableOpIDs) != 1 || rep.RetryableOpIDs[0] != "op-3" {
		t.Fatalf("unexpected multi-op report: %+v", rep)
	}
}
