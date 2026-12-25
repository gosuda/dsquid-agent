package domain

import (
	"strings"
	"testing"
	"time"
)

func TestValidateTitle(t *testing.T) {
	if err := ValidateTitle("Prepare outline"); err != nil {
		t.Fatalf("expected valid title, got %v", err)
	}
	if err := ValidateTitle("회의 준비"); err != nil {
		t.Fatalf("expected Korean title valid, got %v", err)
	}
	// Exact Unicode White_Space rejection (FIX-012, FIX-021)
	if err := ValidateTitle(" \t\r\n"); CodeOf(err) != ErrInvalidInput {
		t.Fatalf("expected whitespace title rejected, got %v", err)
	}
	if err := ValidateTitle("\u0085\u00A0\u3000"); CodeOf(err) != ErrInvalidInput {
		t.Fatalf("expected Unicode White_Space title rejected, got %v", err)
	}
	if err := ValidateTitle(strings.Repeat("가", 1001)); CodeOf(err) != ErrInvalidInput {
		t.Fatalf("expected >1000 rune title rejected, got %v", err)
	}
}

func TestTaskTransitionsAndRestoreHistory(t *testing.T) {
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	task := Task{
		ID:                "00000000-0000-4000-8000-000000000201",
		Revision:          0,
		Title:             "Draft sensory-safe schedule",
		State:             TaskInbox,
		CreationReceiptID: "rcpt-0",
		CreatedAt:         now,
		UpdatedAt:         now,
	}

	if err := task.ApplyTransition(OpTaskPause, "rcpt-bad", now); CodeOf(err) != ErrStateConflict {
		t.Fatalf("expected pause from inbox to conflict, got %v", err)
	}
	if err := task.ApplyTransition(OpTaskStart, "rcpt-1", now); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if task.State != TaskActive || task.Revision != 1 {
		t.Fatalf("unexpected active state: %+v", task)
	}
	if err := task.ApplyTransition(OpTaskComplete, "rcpt-2", now); err != nil {
		t.Fatalf("complete failed: %v", err)
	}
	if task.State != TaskDone || task.CompletionReceipt != "rcpt-2" {
		t.Fatalf("expected done with receipt, got %+v", task)
	}
	if err := task.ApplyTransition(OpTaskComplete, "rcpt-3", now); CodeOf(err) != ErrStateConflict {
		t.Fatalf("expected second complete to conflict, got %v", err)
	}
	if err := task.ApplyTransition(OpTaskRestore, "rcpt-4", now); err != nil {
		t.Fatalf("restore failed: %v", err)
	}
	if task.State != TaskReady || task.PriorTerminal != TaskDone || task.CompletionReceipt != "rcpt-2" {
		t.Fatalf("restore did not preserve history: %+v", task)
	}
}

func TestDependencyCycleRejection(t *testing.T) {
	graph := map[string][]string{
		"B": {"C"},
		"C": {"A"},
	}
	if err := ValidateDependencyAcyclic("A", []string{"A"}, graph); CodeOf(err) != ErrInvalidInput {
		t.Fatalf("expected self-edge rejected, got %v", err)
	}
	if err := ValidateDependencyAcyclic("A", []string{"B"}, graph); CodeOf(err) != ErrStateConflict {
		t.Fatalf("expected cycle A->B->C->A rejected, got %v", err)
	}
	if err := ValidateDependencyAcyclic("D", []string{"B"}, graph); err != nil {
		t.Fatalf("expected acyclic edge D->B valid, got %v", err)
	}
}

func TestPublicBusyShareStripsPrivateNotes(t *testing.T) {
	ev := CalendarEvent{
		ID:               "ev-1",
		Title:            "Occupational therapy consult",
		StartAt:          "2026-12-25T14:00:00+09:00",
		EndAt:            "2026-12-25T15:00:00+09:00",
		Zone:             "Asia/Seoul",
		Location:         "Clinic Room 3",
		PrivatePrepNotes: "Bring noise-canceling headphones and 20m recovery buffer",
		Availability:     "busy",
		Visibility:       "default",
	}
	busy := ev.PublicBusyShare(true)
	if busy["title"] != "Busy" {
		t.Fatalf("expected generic Busy title, got %q", busy["title"])
	}
	if _, leaked := busy["private_prep_notes"]; leaked {
		t.Fatal("private prep notes leaked into busy share")
	}
	if _, locLeaked := busy["location"]; locLeaked {
		t.Fatal("location leaked into generic busy share")
	}
}

func TestSeriesMaterializationSearchAndEventIntervals(t *testing.T) {
	if err := ValidateEventInterval(true, "2026-12-25", "2026-12-25"); CodeOf(err) != ErrInvalidInput {
		t.Fatalf("expected all-day exclusive end <= start rejected, got %v", err)
	}
	if err := ValidateEventInterval(true, "2026-12-25", "2026-12-27"); err != nil {
		t.Fatalf("expected multiday exclusive end valid, got %v", err)
	}

	series := TaskSeries{
		ID:           "ser-1",
		Title:        "Refill organizer tray",
		Cadence:      CadenceCalendar,
		IntervalDays: 2,
		AnchorDate:   "2026-12-20",
		MissedPolicy: MissedRollForward,
		Active:       true,
	}
	occs, err := MaterializeSeriesOccurrences(series, nil, "", "2026-12-25", "2026-12-27")
	if err != nil {
		t.Fatalf("materialize series: %v", err)
	}
	if len(occs) != 2 || occs[0].Deadline.Date != "2026-12-25" || occs[0].OccurrenceKey != "2026-12-20" {
		t.Fatalf("expected overdue instances coalesced once onto 2026-12-25 preserving original key, got %+v", occs)
	}

	afterComp := TaskSeries{
		ID:           "ser-2",
		Title:        "Wash weighted blanket cover",
		Cadence:      CadenceAfterCompletion,
		IntervalDays: 7,
		AnchorDate:   "2026-12-01",
		MissedPolicy: MissedRollForward,
		Active:       true,
	}
	occs2, err := MaterializeSeriesOccurrences(afterComp, nil, "2026-12-22", "2026-12-25", "2026-12-31")
	if err != nil || len(occs2) != 1 || occs2[0].Deadline.Date != "2026-12-29" {
		t.Fatalf("expected after-completion occurrence on 2026-12-29, got %+v err=%v", occs2, err)
	}

	found := FilterAndSearchTasks(occs2, "blanket", false, "")
	if len(found) != 1 {
		t.Fatalf("expected in-memory search hit, got %+v", found)
	}
}
