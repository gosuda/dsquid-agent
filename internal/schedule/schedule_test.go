package schedule

import (
	"testing"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

func TestBuildTimelineSeparatesDeadlinesPendingMovesAndStaleCoverage(t *testing.T) {
	events := []domain.CalendarEvent{
		{
			ID:             "ev-1",
			Title:          "Design Studio Sync",
			StartAt:        "2026-12-25T14:00:00+09:00",
			EndAt:          "2026-12-25T15:00:00+09:00",
			DesiredStartAt: "2026-12-25T16:00:00+09:00",
			DesiredEndAt:   "2026-12-25T17:00:00+09:00",
			Zone:           "Asia/Seoul",
			Source:         "google_calendar",
			SourceState:    domain.EventProviderPending,
			OrganizerSelf:  true,
		},
	}
	blocks := []domain.TimeBlock{
		{
			ID:            "blk-prep",
			Title:         "Quiet sensory prep",
			Role:          domain.BlockRolePreparation,
			StartAt:       "2026-12-25T13:45:00+09:00",
			EndAt:         "2026-12-25T14:00:00+09:00",
			LinkedEventID: "ev-1",
		},
	}
	tasks := []domain.Task{
		{
			ID:       "tk-1",
			Title:    "File quarterly review",
			State:    domain.TaskReady,
			Deadline: &domain.DeadlineValue{Kind: "date", Date: "2026-12-25"},
		},
	}
	stale := []StaleWindow{
		{
			SourceID: "google:secondary",
			StartAt:  "2026-12-25T18:00:00+09:00",
			EndAt:    "2026-12-25T20:00:00+09:00",
			Reason:   "Offline for 6h; interval is not assumed free",
		},
	}

	tl := BuildTimeline(events, blocks, tasks, stale)
	if len(tl) != 5 {
		t.Fatalf("expected 5 distinct timeline entries (including dual-slot pending hold and stale window), got %d: %+v", len(tl), tl)
	}

	// PROD-007 / PROD-A06: Moving appointment proposes coherent linked buffer shift and flags fixed conflict
	otherFixed := []domain.CalendarEvent{
		{
			ID:           "ev-fixed",
			Title:        "External Clinic Appointment",
			StartAt:      "2026-12-25T15:40:00+09:00",
			EndAt:        "2026-12-25T16:10:00+09:00",
			Availability: "busy",
		},
	}
	shifts, err := ProposeLinkedBlockShifts("ev-1", "2026-12-25T14:00:00+09:00", "2026-12-25T16:00:00+09:00", blocks, otherFixed)
	if err != nil || len(shifts) != 1 {
		t.Fatalf("expected 1 linked block shift, got %+v err=%v", shifts, err)
	}
	if shifts[0].ConflictWith != "External Clinic Appointment" {
		t.Fatalf("expected fixed conflict exposed on linked block shift, got %+v", shifts[0])
	}
}
