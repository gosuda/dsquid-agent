package focus

import (
	"testing"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

type fakeClock struct {
	wall   time.Time
	monoNs int64
	boot   string
}

func (f *fakeClock) NowWall() time.Time { return f.wall }
func (f *fakeClock) NowMonoNano() int64 { return f.monoNs }
func (f *fakeClock) BootID() string     { return f.boot }

func TestImmediateLocalStopFenceSurvivesStaleRevisionConflict(t *testing.T) {
	clk := &fakeClock{
		wall:   time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC),
		monoNs: 0,
		boot:   "boot-1",
	}
	mgr := NewManager("dev-linux", clk)

	sess, err := mgr.Start("00000000-0000-4000-8000-000000000204", 1800, []int{600, 1200}, 2*time.Hour, "")
	if err != nil {
		t.Fatalf("start focus: %v", err)
	}
	// Advance revision via Extend so revision becomes 1
	if _, err := mgr.Extend(sess.ID, 0, 300); err != nil {
		t.Fatalf("extend: %v", err)
	}

	// Send LocalStop with stale revision 0: aggregate transition MUST conflict,
	// AND suppression fence MUST already be committed immediately (API-011, API-015, NOT-008).
	snap, fenced, stopErr := mgr.LocalStop(sess.ID, 0)
	if !fenced || snap == nil || !snap.SuppressionFenced {
		t.Fatalf("expected immediate suppression fence despite stale revision, got fenced=%v snap=%+v", fenced, snap)
	}
	if domain.CodeOf(stopErr) != domain.ErrRevisionConflict {
		t.Fatalf("expected revision_conflict on stale aggregate stop, got %v", stopErr)
	}

	// Advance clock past 600s cue: cue MUST NOT fire because fence is active!
	clk.monoNs += int64(650 * time.Second)
	due, _, err := mgr.EvaluateDueCues(sess.ID, 300)
	if err != nil {
		t.Fatalf("eval cues: %v", err)
	}
	if len(due) != 0 {
		t.Fatalf("expected 0 cues admitted after local stop fence, got %+v", due)
	}

	// Reconcile stop with fresh current revision 1
	stopped, _, err := mgr.LocalStop(sess.ID, 1)
	if err != nil || stopped.State != StateStopped {
		t.Fatalf("expected reconciled stop, got err=%v state=%v", err, stopped)
	}
}

func TestMonotonicClockWallJumpSleepCoalescingAndRebootInterruption(t *testing.T) {
	clk := &fakeClock{
		wall:   time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC),
		monoNs: 0,
		boot:   "boot-1",
	}
	mgr := NewManager("dev-linux", clk)
	sess, err := mgr.Start("00000000-0000-4000-8000-000000000299", 3600, []int{600, 1200, 1800}, 4*time.Hour, "")
	if err != nil {
		t.Fatalf("start: %v", err)
	}

	// Jump wall clock backward by 2 hours while monotonic advances 1850s across 3 boundaries:
	// MUST coalesce to at most ONE still-relevant cue (1800s), expiring 600s and 1200s (MND-005, MND-008).
	clk.wall = clk.wall.Add(-2 * time.Hour)
	clk.monoNs = int64(1850 * time.Second)
	due, afterWake, err := mgr.EvaluateDueCues(sess.ID, 120)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	if len(due) != 1 || due[0].OffsetSeconds != 1800 {
		t.Fatalf("expected single coalesced 1800s cue (no burst), got %+v", due)
	}
	if afterWake.Cues[0].Status != CueExpired || afterWake.Cues[1].Status != CueExpired {
		t.Fatalf("expected earlier missed cues expired, got %+v", afterWake.Cues)
	}

	// Simulate reboot (new boot ID): session MUST become Interrupted, not count gap (MND-005, MND-A04).
	clk.boot = "boot-2"
	due2, afterReboot, err := mgr.EvaluateDueCues(sess.ID, 120)
	if err != nil || len(due2) != 0 || afterReboot.State != StateInterrupted {
		t.Fatalf("expected Interrupted after reboot, got state=%v due=%v err=%v", afterReboot.State, due2, err)
	}
}
