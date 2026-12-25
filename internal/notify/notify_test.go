package notify

import (
	"sync"
	"testing"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

func TestReminderAdmissionCoalescingBundlePartialInstallAndRebootSuspension(t *testing.T) {
	eng := NewEngine()
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)

	// NOT-002: Provider-managed rule refuses parallel local alert
	if _, err := eng.PlanSlot("occ-0", "r-prov", "2026-12-25T10:00", ClassAppointment, "provider_managed", "Meeting", now, now.Add(time.Hour)); domain.CodeOf(err) != domain.ErrAuthorityDenied {
		t.Fatalf("expected provider_managed rule blocked from parallel local alert, got %v", err)
	}

	// Plan explicit appointment transition and overlapping optional focus cue
	_, err := eng.PlanSlot("occ-appt", "r-appt", "2026-12-25T14:00", ClassAppointment, "agenda_managed", "Design pairing in 15m", now.Add(10*time.Minute), now.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("plan appt: %v", err)
	}
	_, err = eng.PlanSlot("occ-focus", "r-focus", "cue-1", ClassFocusCue, "agenda_managed", "25m focus check-in", now.Add(10*time.Minute), now.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("plan focus cue: %v", err)
	}

	// NOT-010 / NOT-A07: Appointment can never be masked by optional cue, while focus cue coalesces into appointment
	if err := eng.CoalesceFocusCueIntoTransition("r-appt", "2026-12-25T14:00", "r-focus", "cue-1"); domain.CodeOf(err) != domain.ErrStateConflict {
		t.Fatalf("expected appointment masking forbidden, got %v", err)
	}
	if err := eng.CoalesceFocusCueIntoTransition("r-focus", "cue-1", "r-appt", "2026-12-25T14:00"); err != nil {
		t.Fatalf("coalesce focus into appointment failed: %v", err)
	}

	// NOT-004: Snooze changes occurrence NotBefore without altering deadlines
	snoozed, err := eng.SnoozeSlot("r-appt", "2026-12-25T14:00", now.Add(20*time.Minute))
	if err != nil || !snoozed.NotBefore.Equal(now.Add(20*time.Minute)) {
		t.Fatalf("snooze failed: %+v err=%v", snoozed, err)
	}

	// NOT-011..NOT-015: Issue 7-day bundle (>7 days rejected), test tampering rejection, partial install, local tombstone survival, and reboot suspension
	hmacKey := []byte("0123456789abcdef0123456789abcdef")
	if _, err := eng.IssueScheduleBundle("b-bad", "android-pixel", 1, 1, 1, 8, hmacKey, now); domain.CodeOf(err) != domain.ErrInvalidInput {
		t.Fatalf("expected >7 day bundle rejected, got %v", err)
	}
	bundle1, err := eng.IssueScheduleBundle("b-1", "android-pixel", 1, 1, 1, 7, hmacKey, now)
	if err != nil || len(bundle1.Occurrences) != 1 {
		t.Fatalf("expected 1 active occurrence in bundle (coalesced excluded), got %+v err=%v", bundle1, err)
	}

	bridge := NewPairedDeviceBridge("android-pixel", hmacKey, "boot-a")

	// Tampering with an occurrence's NotBefore or Summary inside a signed bundle MUST fail HMAC check!
	tampered := *bundle1
	tampered.Occurrences = append([]Occurrence(nil), bundle1.Occurrences...)
	tampered.Occurrences[0].NotBefore = tampered.Occurrences[0].NotBefore.Add(5 * time.Minute)
	if _, err := bridge.AcceptBundle(&tampered, 90, nil); domain.CodeOf(err) != domain.ErrUnauthenticated {
		t.Fatalf("expected tampered occurrence in bundle rejected with ErrUnauthenticated, got %v", err)
	}

	st, err := bridge.AcceptBundle(bundle1, 100, map[string]bool{})
	if err != nil || st != InstallComplete {
		t.Fatalf("expected installed_complete, got %s err=%v", st, err)
	}

	// Exercise concurrent callbacks and local suppression under -race
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = bridge.CheckCallbackAdmission("r-appt", "2026-12-25T14:00", 110)
			_ = bridge.CapabilityReport("healthy")
		}()
	}
	bridge.SuppressLocally("r-appt", "2026-12-25T14:00")
	wg.Wait()

	// Local offline suppression survives newer bundle refresh (NOT-013, NOT-A09)
	bundle2, _ := eng.IssueScheduleBundle("b-2", "android-pixel", 1, 2, 1, 7, hmacKey, now)
	if _, err := bridge.AcceptBundle(bundle2, 120, nil); err != nil {
		t.Fatalf("accept bundle 2: %v", err)
	}
	if _, err := bridge.CheckCallbackAdmission("r-appt", "2026-12-25T14:00", 130); domain.CodeOf(err) != domain.ErrStateConflict {
		t.Fatalf("expected local suppression tombstone to survive bundle refresh, got %v", err)
	}

	// Reboot suspends bundle validity until renewal (NOT-012, NOT-A08)
	bridge.NotifyRebootOrClockDiscontinuity("boot-b")
	if rep := bridge.CapabilityReport("ordinary_restart"); rep.InstallState != InstallSuspended || rep.MedicalReliability {
		t.Fatalf("unexpected capability report after reboot: %+v", rep)
	}
}
