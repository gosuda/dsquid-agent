package gui

import (
	"image"
	"strings"
	"testing"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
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

	// G1 Bounded Public Web Research-to-Brief synthesis
	ui.runBoundedResearchPreview()
	if !strings.Contains(ui.researchSummary, "Verified citations: 1") {
		t.Fatalf("expected G1 research summary with 1 verified citation, got %q", ui.researchSummary)
	}

	ui.runBusyExportPreview()
	if !strings.Contains(ui.exportSummary, "Live secrets included: false") {
		t.Fatalf("expected sanitized busy export summary, got %q", ui.exportSummary)
	}

	// WASI pacing proposal works even after task[0] revision advanced (1 -> 2) and preserves plugin diagnostics!
	ui.runWASIPacingProposal()
	if !strings.Contains(ui.wasiSummary, "WASI preview1 gentle pacing proposal") || len(ui.pluginHost.Diagnostics()) == 0 {
		t.Fatalf("expected WASI pacing summary & diagnostics after task revision advance, got %q", ui.wasiSummary)
	}

	// Zero-reason Attendee RSVP cycling + Watermarked Encrypted Backup verification
	ui.cycleEventRSVP(ui.snap.Events[0])
	if ui.snap.Events[0].AttendeeStatus != "tentative" {
		t.Fatalf("expected event attendee_status=tentative after cycleEventRSVP, got %q", ui.snap.Events[0].AttendeeStatus)
	}
	ui.runWatermarkedBackupPreview()
	if !strings.Contains(ui.backupSummary, "Watermarked Backup") {
		t.Fatalf("expected Watermarked Backup summary, got %q", ui.backupSummary)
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
				t.Fatalf("mode %s surface %d unexpected frame dimensions: %+v", mode, idx, dims)
			}
		}
	}
}
