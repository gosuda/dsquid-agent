package planning

import (
	"testing"

	"github.com/gosuda/dsquid-agent/internal/calendar"
	"github.com/gosuda/dsquid-agent/internal/domain"
)

func TestCalendarTimeKindsAndExpansionBounds(t *testing.T) {
	// Floating time refuses automatic placement (CAL-002)
	fl := calendar.TimeValue{Kind: calendar.KindFloating, Value: "2026-12-25T10:00"}
	if _, err := fl.ResolveInstant(); domain.CodeOf(err) != domain.ErrInvalidLocalTime {
		t.Fatalf("expected floating time refusal, got %v", err)
	}

	// Zoned valid time resolves cleanly
	zn := calendar.TimeValue{Kind: calendar.KindZoned, Value: "2026-12-25T10:00", Zone: "Asia/Seoul"}
	if _, err := zn.ResolveInstant(); err != nil {
		t.Fatalf("expected Asia/Seoul time valid, got %v", err)
	}

	// Count + Until both present fails CAL-004
	badRule := calendar.RecurrenceRule{Freq: calendar.FreqDaily, Interval: 1, Count: 5, UntilDate: "2026-12-30"}
	if _, err := calendar.ExpandSeries("s-1", "2026-12-25", badRule, "2026-12-25", "2026-12-31"); err == nil {
		t.Fatal("expected count+until rejection")
	}

	// >366 day window fails CAL-006
	okRule := calendar.RecurrenceRule{
		Freq:       calendar.FreqWeekly,
		Interval:   1,
		Exclusions: map[string]bool{"2027-01-01": true},
		Overrides:  map[string]string{"2027-01-08": "2027-01-09"},
	}
	if _, err := calendar.ExpandSeries("s-1", "2026-12-25", okRule, "2026-12-25", "2028-01-10"); domain.CodeOf(err) != domain.ErrCoverageIncomplete {
		t.Fatalf("expected >366 day ceiling rejection, got %v", err)
	}

	occ, err := calendar.ExpandSeries("s-1", "2026-12-25", okRule, "2026-12-25", "2027-01-15")
	if err != nil {
		t.Fatalf("expand failed: %v", err)
	}
	if len(occ) != 3 {
		t.Fatalf("expected 3 occurrences (1 excluded), got %d: %+v", len(occ), occ)
	}
	// Verify stable original recurrence key survived the date override (CAL-004)
	if occ[1].OccurrenceKey != "2027-01-08" || occ[1].StartDate != "2027-01-09" || !occ[1].Overridden {
		t.Fatalf("override did not preserve original occurrence key: %+v", occ[1])
	}
}

func TestMakeTodaySmallerProtectsRecoveryAndRespectsRejectedPriorities(t *testing.T) {
	req := ReplanRequest{
		HorizonDate: "2026-12-25",
		Zone:        "Asia/Seoul",
		Disruption:  DisruptionMakeTodaySmaller,
		Tasks: []domain.Task{
			{
				ID:       "tk-1",
				Title:    "Submit accessibility report",
				State:    domain.TaskReady,
				Deadline: &domain.DeadlineValue{Kind: "date", Date: "2026-12-25"},
			},
			{
				ID:    "tk-2",
				Title: "Refactor archive tags",
				State: domain.TaskReady,
			},
		},
		Blocks: []domain.TimeBlock{
			{
				ID:       "blk-work-1",
				Revision: 1,
				Title:    "Draft accessibility report",
				Role:     domain.BlockRoleWork,
				StartAt:  "2026-12-25T10:00:00+09:00",
				EndAt:    "2026-12-25T11:00:00+09:00",
				Flexible: true,
				TaskID:   "tk-1",
			},
			{
				ID:        "blk-rec-1",
				Revision:  1,
				Title:     "Quiet sensory decompression",
				Role:      domain.BlockRoleRecovery,
				StartAt:   "2026-12-25T11:00:00+09:00",
				EndAt:     "2026-12-25T11:30:00+09:00",
				Flexible:  false,
				Protected: true,
			},
			{
				ID:       "blk-work-2",
				Revision: 2,
				Title:    "Refactor archive tags",
				Role:     domain.BlockRoleWork,
				StartAt:  "2026-12-25T13:00:00+09:00",
				EndAt:    "2026-12-25T14:00:00+09:00",
				Flexible: true,
				TaskID:   "tk-2",
			},
		},
	}

	prop, err := ProposeDisruption("prop-1", req)
	if err != nil {
		t.Fatalf("propose disruption: %v", err)
	}
	if len(prop.ProtectedUnchanged) != 1 || prop.ProtectedUnchanged[0] != "Quiet sensory decompression" {
		t.Fatalf("expected protected recovery block preserved, got %+v", prop.ProtectedUnchanged)
	}
	if len(prop.UnplacedTaskTitles) != 1 || prop.UnplacedTaskTitles[0] != "Refactor archive tags" {
		t.Fatalf("expected secondary flexible work block unscheduled, got %+v", prop.UnplacedTaskTitles)
	}
}
