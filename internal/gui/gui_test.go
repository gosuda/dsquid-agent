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

func TestGioHeadlessFrameLayoutWASIAndBoundariesAcrossModes(t *testing.T) {
	st, err := store.Open(":memory:", nil, nil, "linux-host", nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	st.SeedSyntheticDemo()

	ui := NewUI(st, nil, theme.ModeLight)
	ui.runBusyExportPreview()
	if !strings.Contains(ui.exportSummary, "Live secrets included: false") {
		t.Fatalf("expected sanitized busy export summary, got %q", ui.exportSummary)
	}

	ui.runWASIPacingProposal()
	if !strings.Contains(ui.wasiSummary, "WASI preview1 gentle pacing proposal") {
		t.Fatalf("expected WASI pacing summary, got %q", ui.wasiSummary)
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
