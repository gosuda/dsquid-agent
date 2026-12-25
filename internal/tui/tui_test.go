package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/gosuda/dsquid-agent/internal/store"
	"github.com/gosuda/dsquid-agent/internal/theme"
)

func TestTUIInvariantNavigationDensityDisruptionAndLocalStop(t *testing.T) {
	st, err := store.Open(":memory:", nil, nil, "linux-host", nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	st.SeedSyntheticDemo()

	m := New(st, nil, theme.ModeLight)
	out := m.RenderString()
	for _, required := range []string{"[1] Today", "[2] Conversations", "[3] Plans", "[4] Library", "Protected post-meeting recovery"} {
		if !strings.Contains(out, required) {
			t.Fatalf("initial TUI output missing %q", required)
		}
	}

	// UX-A01: Toggle density and switch views -> 4 main destinations remain invariant
	updated, _ := m.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	m = updated.(Model)
	if !m.compactDensity {
		t.Fatal("expected compact density active")
	}

	// Trigger "Make today smaller" ('m') -> switches to Plans with reviewable proposal
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	m = updated.(Model)
	plansRender := m.RenderString()
	if !strings.Contains(plansRender, "REVIEWABLE REPLAN PROPOSAL") {
		t.Fatalf("expected reviewable replan proposal in Plans view, got:\n%s", plansRender)
	}

	// Q1 Migration in TUI: 'p' commits side-effect-free .ics rehearsal, second 'p' undoes batch, 'e' previews Busy export
	initialEvents := len(m.snap.Events)
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'p', Text: "p"})
	m = updated.(Model)
	if len(m.snap.Events) != initialEvents+1 || m.lastImportBatchID == "" {
		t.Fatalf("expected 1 imported event and batch receipt after 'p', got events=%d batch=%q", len(m.snap.Events), m.lastImportBatchID)
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'p', Text: "p"})
	m = updated.(Model)
	if len(m.snap.Events) != initialEvents || m.lastImportBatchID != "" {
		t.Fatalf("expected undo after second 'p', got events=%d batch=%q", len(m.snap.Events), m.lastImportBatchID)
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	m = updated.(Model)
	libRender := m.RenderString()
	if !strings.Contains(libRender, "Archive agenda-archive-v1") || !strings.Contains(libRender, "Live secrets included: false") {
		t.Fatalf("expected portable archive summary in Library after 'e', got:\n%s", libRender)
	}

	// Start Mindful focus ('f'), then unconditional Stop ('!')
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = updated.(Model)
	if m.snap.ActiveFocus == nil {
		t.Fatal("expected active focus session after 'f'")
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: '!', Text: "!"})
	m = updated.(Model)
	if m.snap.ActiveFocus != nil {
		t.Fatalf("expected active focus nil after unconditional stop '!', got %+v", m.snap.ActiveFocus)
	}
}
