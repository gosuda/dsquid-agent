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

func TestGioHeadlessFrameLayoutAcrossAllFourSurfaces(t *testing.T) {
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

	var ops op.Ops
	var router input.Router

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
			t.Fatalf("surface %d unexpected frame dimensions: %+v", idx, dims)
		}
	}
}
