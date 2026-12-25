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

func TestDSTGapFoldDisambiguationSeriesSplitBiweeklyByWeekdayAndMalformedOverride(t *testing.T) {
	gap := TimeValue{Kind: KindZoned, Value: "2026-03-08T02:30", Zone: "America/New_York"}
	if _, err := gap.ResolveInstant(); domain.CodeOf(err) != domain.ErrInvalidLocalTime {
		t.Fatalf("expected nonexistent DST gap rejected, got %v", err)
	}

	foldMissing := TimeValue{Kind: KindZoned, Value: "2026-11-01T01:30", Zone: "America/New_York"}
	if _, err := foldMissing.ResolveInstant(); domain.CodeOf(err) != domain.ErrInvalidLocalTime {
		t.Fatalf("expected ambiguous DST fold without choice rejected, got %v", err)
	}

	foldEarlier := TimeValue{Kind: KindZoned, Value: "2026-11-01T01:30", Zone: "America/New_York", AmbiguityChoice: "earlier"}
	foldLater := TimeValue{Kind: KindZoned, Value: "2026-11-01T01:30", Zone: "America/New_York", AmbiguityChoice: "later"}
	tEarly, err1 := foldEarlier.ResolveInstant()
	tLate, err2 := foldLater.ResolveInstant()
	if err1 != nil || err2 != nil || tLate.Sub(tEarly) != time.Hour {
		t.Fatalf("expected 1h separation between earlier and later DST fold choices, got early=%v late=%v err1=%v err2=%v", tEarly, tLate, err1, err2)
	}

	orig := RecurrenceRule{
		Freq:       FreqWeekly,
		Interval:   1,
		Exclusions: map[string]bool{"2026-12-11": true, "2026-12-25": true},
		Overrides:  map[string]string{"2026-12-18": "2026-12-19"},
	}
	before, splitAnchor, after, err := SplitSeriesFollowing("2026-12-04", orig, "2026-12-25", RecurrenceRule{Freq: FreqWeekly, Interval: 2})
	if err != nil {
		t.Fatalf("split following: %v", err)
	}
	if before.UntilDate != "2026-12-24" || !before.Exclusions["2026-12-11"] || before.Overrides["2026-12-18"] != "2026-12-19" {
		t.Fatalf("preceding series history altered: %+v", before)
	}
	if splitAnchor != "2026-12-25" || !after.Exclusions["2026-12-25"] || after.Interval != 2 {
		t.Fatalf("following series unexpected: anchor=%s after=%+v", splitAnchor, after)
	}

	// Malformed short override string returns typed error without panicking
	badOverride := RecurrenceRule{
		Freq:      FreqDaily,
		Interval:  1,
		Overrides: map[string]string{"2026-12-01": "short"},
	}
	if _, err := ExpandSeries("ser-bad", "2026-12-01", badOverride, "2026-12-01", "2026-12-05"); domain.CodeOf(err) != domain.ErrInvalidLocalTime {
		t.Fatalf("expected malformed short override rejected with ErrInvalidLocalTime, got %v", err)
	}

	// Biweekly (Interval=2) with ByWeekday=[Monday, Wednesday] skips intermediate week!
	biweekly := RecurrenceRule{
		Freq:      FreqWeekly,
		Interval:  2,
		ByWeekday: []time.Weekday{time.Monday, time.Wednesday},
	}
	occs, err := ExpandSeries("ser-biweekly", "2026-12-07", biweekly, "2026-12-07", "2026-12-24")
	if err != nil {
		t.Fatalf("expand biweekly: %v", err)
	}
	// Week of Dec 7 (Dec 7 Mon, Dec 9 Wed), skip Week of Dec 14, include Week of Dec 21 (Dec 21 Mon, Dec 23 Wed) -> 4 occurrences
	if len(occs) != 4 || occs[2].StartDate != "2026-12-21" || occs[3].StartDate != "2026-12-23" {
		t.Fatalf("expected 4 biweekly Mon/Wed occurrences skipping week 2, got %+v", occs)
	}

	if len(PublishedCompatibilityMatrix()) < 5 {
		t.Fatal("expected complete published compatibility matrix")
	}
}
