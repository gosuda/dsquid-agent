package focus

import (
	"testing"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/support"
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
	if _, err := mgr.Extend(sess.ID, 0, 300); err != nil {
		t.Fatalf("extend: %v", err)
	}

	snap, fenced, stopErr := mgr.LocalStop(sess.ID, 0)
	if !fenced || snap == nil || !snap.SuppressionFenced {
		t.Fatalf("expected immediate suppression fence despite stale revision, got fenced=%v snap=%+v", fenced, snap)
	}
	if domain.CodeOf(stopErr) != domain.ErrRevisionConflict {
		t.Fatalf("expected revision_conflict on stale aggregate stop, got %v", stopErr)
	}

	clk.monoNs += int64(650 * time.Second)
	due, _, err := mgr.EvaluateDueCues(sess.ID, 300)
	if err != nil {
		t.Fatalf("eval cues: %v", err)
	}
	if len(due) != 0 {
		t.Fatalf("expected 0 cues admitted after local stop fence, got %+v", due)
	}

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

	clk.boot = "boot-2"
	due2, afterReboot, err := mgr.EvaluateDueCues(sess.ID, 120)
	if err != nil || len(due2) != 0 || afterReboot.State != StateInterrupted {
		t.Fatalf("expected Interrupted after reboot, got state=%v due=%v err=%v", afterReboot.State, due2, err)
	}
}

func TestPauseAndGroundKeepsFocusPausedOnSupportFailureAndRemoteHistorySync(t *testing.T) {
	clk := &fakeClock{
		wall:   time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC),
		monoNs: 0,
		boot:   "boot-1",
	}
	mgr := NewManager("dev-linux", clk)
	cat := support.NewDefaultCatalog()
	cat.SetExclusion(support.ModalityTouch, true)

	sess, err := mgr.Start("00000000-0000-4000-8000-000000000310", 1500, []int{1500}, 2*time.Hour, "")
	if err != nil {
		t.Fatalf("start: %v", err)
	}

	// MND-014 / MND-A06: PauseAndGround with excluded pack MUST keep focus paused and surface playback error
	paused, pb, pgErr := mgr.PauseAndGround(sess.ID, 0, cat, "sup-1", "pack.hand-warmth.v1")
	if domain.CodeOf(pgErr) != domain.ErrStateConflict || pb != nil {
		t.Fatalf("expected excluded pack failure, got pb=%+v err=%v", pb, pgErr)
	}
	if paused == nil || paused.State != StatePaused || mgr.Active().State != StatePaused {
		t.Fatalf("expected focus to remain paused when support pack cannot start, got %+v", paused)
	}

	// NOT-014 / NOT-A10: Uploading stopped Focus receipt from Android updates history only without starting local timer
	_, _, _ = mgr.LocalStop(sess.ID, 1)
	if err := mgr.RecordRemoteHistory(Session{
		ID:            "00000000-0000-4000-8000-000000000311",
		OwnerDeviceID: "android-companion",
		State:         StateStopped,
		Cues:          []Cue{{ID: "c-1", OffsetSeconds: 600, Status: CuePending}},
	}); err != nil {
		t.Fatalf("record remote history: %v", err)
	}
	if mgr.Active() != nil {
		t.Fatalf("expected no active local timer after remote history upload, got %+v", mgr.Active())
	}
}
