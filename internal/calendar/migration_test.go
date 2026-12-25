package calendar

import (
	"strings"
	"testing"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

func TestICSImportPreviewSuppressesSideEffectsDeduplicatesAndHonorsCeilings(t *testing.T) {
	sampleICS := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:ev-alpha-01@external.org",
		"SUMMARY:Neurodivergent Co-Design Workshop",
		"DTSTART;TZID=Asia/Seoul:20261226T100000",
		"DTEND;TZID=Asia/Seoul:20261226T110000",
		"ATTENDEE;CN=Facilitator:mailto:facilitator@example.org",
		"ATTACH:https://malicious.example.org/tracker.png",
		"X-CUSTOM-COLOR:terracotta",
		"BEGIN:VALARM",
		"ACTION:AUDIO",
		"TRIGGER:-PT15M",
		"END:VALARM",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:ev-floating-02@external.org",
		"SUMMARY:Floating Reminder Without Zone",
		"DTSTART:20261227T090000",
		"RRULE:FREQ=DAILY;COUNT=3;UNTIL=20261231T000000Z",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	prev, err := PreviewICS("prev-1", "src-laptop-ics", []byte(sampleICS), nil)
	if err != nil {
		t.Fatalf("PreviewICS failed: %v", err)
	}
	if prev.TotalRecords != 2 || prev.MappedCount != 1 || prev.UnsupportedCount != 1 {
		t.Fatalf("unexpected counts: %+v", prev)
	}

	ev1 := prev.Entries[0]
	if ev1.StartKind != KindZoned || ev1.Zone != "Asia/Seoul" {
		t.Fatalf("expected Asia/Seoul zoned event, got %+v", ev1)
	}
	if len(ev1.SuppressedEffects) != 3 {
		t.Fatalf("expected VALARM, ATTENDEE, and ATTACH suppressed, got %+v", ev1.SuppressedEffects)
	}
	if ev1.RawPreservedProps["X-CUSTOM-COLOR"] != "terracotta" {
		t.Fatalf("expected custom source property preserved (CAL-018), got %+v", ev1.RawPreservedProps)
	}

	// Repeat import with identical record MUST classify as duplicate rather than re-inserting (PROD-A05, CAL-017).
	existing := map[string]string{
		ev1.StableSourceKey: ev1.Title + "|" + ev1.StartValue + "|" + ev1.EndValue,
	}
	prevRepeat, err := PreviewICS("prev-2", "src-laptop-ics", []byte(sampleICS), existing)
	if err != nil {
		t.Fatalf("repeat PreviewICS: %v", err)
	}
	if prevRepeat.DuplicateCount != 1 {
		t.Fatalf("expected repeat import detected as duplicate, got %+v", prevRepeat)
	}
}

func TestICSExportStripsPrivatePrepAndReportsFidelity(t *testing.T) {
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	events := []domain.CalendarEvent{
		{
			ID:               "ev-1",
			Title:            "Therapy Check-in",
			StartAt:          "2026-12-25T14:00:00+09:00",
			EndAt:            "2026-12-25T15:00:00+09:00",
			Zone:             "Asia/Seoul",
			PrivatePrepNotes: "SECRET_SENSORY_RECOVERY_NOTE",
			Availability:     "busy",
			Visibility:       "default",
		},
	}
	tasks := []domain.Task{
		{
			ID:       "tk-1",
			Title:    "Prepare departure archive",
			State:    domain.TaskReady,
			Deadline: &domain.DeadlineValue{Kind: "date", Date: "2026-12-28"},
		},
	}
	blocks := []domain.TimeBlock{
		{
			ID:        "blk-rec",
			Title:     "Post-session decompression",
			Role:      domain.BlockRoleRecovery,
			Protected: true,
		},
	}

	res := ExportICS(events, tasks, blocks, false, now)
	if strings.Contains(res.ICSContent, "SECRET_SENSORY_RECOVERY_NOTE") {
		t.Fatal("SECURITY FAILURE: private preparation note leaked into exported .ics")
	}
	if res.FidelityReport.ExcludedPrivatePrepCount != 1 || res.FidelityReport.ExcludedRecoveryBlockCount != 1 {
		t.Fatalf("expected fidelity report to count excluded private items, got %+v", res.FidelityReport)
	}
	if !strings.Contains(res.ICSContent, "BEGIN:VTODO") || !strings.Contains(res.ICSContent, "DUE;VALUE=DATE:20261228") {
		t.Fatalf("expected VTODO with date-only DUE (no 23:59 invention), got:\n%s", res.ICSContent)
	}
}
