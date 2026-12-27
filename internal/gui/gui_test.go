package gui

import (
	"image"
	"strings"
	"testing"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/protocol"
	"github.com/gosuda/dsquid-agent/internal/store"
	"github.com/gosuda/dsquid-agent/internal/theme"
)

func TestGioHeadlessFrameLayoutSearchStartCheckpointResearchWASIAndBoundaries(t *testing.T) {
	st, err := store.Open(":memory:", nil, nil, "linux-host", nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	st.SeedSyntheticDemo()

	ui := NewUI(st, nil, theme.ModeLight)

	// DOM-004: Starting a task updates task state to active WITHOUT starting any Mindful focus timer!
	ui.startTaskWithoutTimer(ui.snap.Tasks[0])
	if ui.snap.Tasks[0].State != "active" || ui.snap.ActiveFocus != nil {
		t.Fatalf("expected task active with nil ActiveFocus, got task=%s focus=%+v", ui.snap.Tasks[0].State, ui.snap.ActiveFocus)
	}

	// No-shame task Pause -> Resume -> Drop (UX-005, DOM-004)
	ui.pauseOrDropTask(ui.snap.Tasks[0], protocol.OpTaskPause)
	if ui.snap.Tasks[0].State != domain.TaskPaused {
		t.Fatalf("expected paused task state, got %s", ui.snap.Tasks[0].State)
	}
	ui.startTaskWithoutTimer(ui.snap.Tasks[0])
	ui.pauseOrDropTask(ui.snap.Tasks[1], protocol.OpTaskDrop)
	if ui.snap.Tasks[1].State != domain.TaskDropped {
		t.Fatalf("expected dropped task state on Tasks[1], got %s", ui.snap.Tasks[1].State)
	}
	if guiCountDeadlines([]domain.Task{{State: domain.TaskDropped, Deadline: &domain.DeadlineValue{Kind: "date", Date: "2026-12-25"}}}) != 0 {
		t.Fatal("expected dropped/completed tasks excluded from guiCountDeadlines")
	}

	// PROD-004 / PRV-007 & PROD-009: Unlocked in-memory task filter + filter-aware checkpoint
	ui.searchEditor.SetText("iCalendar")
	matched := ui.visibleTasks()
	if len(matched) != 1 {
		t.Fatalf("expected 1 task matching 'iCalendar', got %d", len(matched))
	}

	initialCP := len(ui.snap.Checkpoints)
	ui.checkpointEditor.SetText("   ")
	ui.submitCheckpoint()
	if len(ui.snap.Checkpoints) != initialCP {
		t.Fatalf("expected blank checkpoint rejected without mutating store, got %d", len(ui.snap.Checkpoints))
	}

	ui.checkpointEditor.SetText("Verify keyboard tab ring on List table")
	ui.submitCheckpoint()
	if len(ui.snap.Checkpoints) != initialCP+1 {
		t.Fatalf("expected checkpoint saved, got %d", len(ui.snap.Checkpoints))
	}
	latestCP := ui.snap.Checkpoints[len(ui.snap.Checkpoints)-1]
	if latestCP.TargetID != matched[0].ID {
		t.Fatalf("expected checkpoint bound to filtered visible task %s, got %s", matched[0].ID, latestCP.TargetID)
	}
	ui.searchEditor.SetText("")

	// Drag-free block shifting (+15m), +30m Protected Recovery, Unschedule work block, and Goal retire/reactivate
	origStart := ui.snap.Blocks[0].StartAt
	ui.shiftBlockByMinutes(ui.snap.Blocks[0], 15)
	if ui.snap.Blocks[0].StartAt == origStart {
		t.Fatalf("expected Blocks[0] shifted +15m from %s", origStart)
	}
	beforeBlocks := len(ui.snap.Blocks)
	ui.addProtectedRecoveryBlock()
	if len(ui.snap.Blocks) != beforeBlocks+1 {
		t.Fatalf("expected +1 protected recovery block, got %d", len(ui.snap.Blocks))
	}
	ui.unscheduleWorkBlock(ui.snap.Blocks[0])
	if len(ui.snap.Blocks) != beforeBlocks {
		t.Fatalf("expected work block unscheduled without deleting tasks, got %d blocks", len(ui.snap.Blocks))
	}
	ui.toggleGoalState(ui.snap.Goals[0])
	if ui.snap.Goals[0].State != domain.GoalRetired {
		t.Fatalf("expected goal retired without penalty, got %s", ui.snap.Goals[0].State)
	}
	ui.toggleGoalState(ui.snap.Goals[0])
	if ui.snap.Goals[0].State != domain.GoalActive {
		t.Fatalf("expected goal reactivated, got %s", ui.snap.Goals[0].State)
	}

	// Explicit memory authoring + read-only backup verify + live backup restore
	beforeMem := len(ui.snap.Memories)
	ui.memoryEditor.SetText("Prefer async written summaries before pairing")
	ui.submitMemoryFact()
	if len(ui.snap.Memories) != beforeMem+1 {
		t.Fatalf("expected explicit memory fact saved, got %d", len(ui.snap.Memories))
	}

	// G1 Bounded Public Web Research-to-Brief synthesis
	ui.runBoundedResearchPreview()
	if !strings.Contains(ui.researchSummary, "Verified citations: 1") {
		t.Fatalf("expected G1 research summary with 1 verified citation, got %q", ui.researchSummary)
	}

	ui.runBusyExportPreview()
	if !strings.Contains(ui.exportSummary, "Live secrets included: false") {
		t.Fatalf("expected sanitized busy export summary, got %q", ui.exportSummary)
	}

	// WASI pacing proposal works even after task[0] revision advanced and preserves plugin diagnostics!
	ui.runWASIPacingProposal()
	if !strings.Contains(ui.wasiSummary, "WASI preview1 gentle pacing proposal") || len(ui.pluginHost.Diagnostics()) == 0 {
		t.Fatalf("expected WASI pacing summary & diagnostics after task revision advance, got %q", ui.wasiSummary)
	}

	// Zero-reason Attendee RSVP cycling + Watermarked Encrypted Backup verification + Live Restore
	ui.cycleEventRSVP(ui.snap.Events[0])
	if ui.snap.Events[0].AttendeeStatus != "tentative" {
		t.Fatalf("expected event attendee_status=tentative after cycleEventRSVP, got %q", ui.snap.Events[0].AttendeeStatus)
	}
	ui.runWatermarkedBackupPreview()
	if !strings.Contains(ui.backupSummary, "Watermarked Backup") {
		t.Fatalf("expected Watermarked Backup summary, got %q", ui.backupSummary)
	}
	tasksAtBackup := len(ui.snap.Tasks)
	ui.captureEditor.SetText("Temporary post-backup capture")
	ui.submitCapture()
	if len(ui.snap.Tasks) != tasksAtBackup+1 {
		t.Fatalf("expected post-backup task captured")
	}
	ui.restoreLastVerifiedBackup()
	if len(ui.snap.Tasks) != tasksAtBackup || !strings.Contains(ui.backupSummary, "Restored Watermarked Backup") {
		t.Fatalf("expected live backup restore to roll back post-backup task, got tasks=%d summary=%q", len(ui.snap.Tasks), ui.backupSummary)
	}

	ui.runBundleIssuePreview()
	if !strings.Contains(ui.bundleSummary, "7-Day Android Schedule Bundle") {
		t.Fatalf("expected 7-day Android bundle summary, got %q", ui.bundleSummary)
	}

	ui.runScopedErasurePreview()
	if !strings.Contains(ui.erasureStatus, "pending_device_ack") {
		t.Fatalf("expected honest offline pending_device_ack erasure status, got %q", ui.erasureStatus)
	}
	ui.showMatrix = true

	var ops op.Ops
	var router input.Router

	for _, mode := range []theme.Mode{theme.ModeLight, theme.ModeDark} {
		ui.mode = mode
		ui.applyPalette()
		for idx := 0; idx < 4; idx++ {
			ui.surfaceIdx = idx
			for pIdx := 0; pIdx < 4; pIdx++ {
				ui.plansIdx = pIdx
				ops.Reset()
				gtx := layout.Context{
					Ops:    &ops,
					Source: router.Source(),
					Metric: struct {
						PxPerDp float32
						PxPerSp float32
					}{PxPerDp: 1, PxPerSp: 1},
					Constraints: layout.Exact(image.Pt(1280, 800)),
				}
				dims := ui.Layout(gtx)
				if dims.Size.X != 1280 || dims.Size.Y != 800 {
					t.Fatalf("mode %s surface %d planView %d unexpected frame dimensions: %+v", mode, idx, pIdx, dims)
				}
			}
		}
	}
}
