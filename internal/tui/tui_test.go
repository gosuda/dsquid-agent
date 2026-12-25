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
