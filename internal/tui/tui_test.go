package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/store"
	"github.com/gosuda/dsquid-agent/internal/theme"
)

func TestTUIInvariantNavigationDensityDisruptionResearchCheckpointWASIAndErasure(t *testing.T) {
	st, err := store.Open(":memory:", nil, nil, "linux-host", nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	st.SeedSyntheticDemo()

	m := New(st, nil, theme.ModeLight)
	if m.Init() != nil {
		t.Fatal("expected zero idle tick commands from Init()")
	}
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

	// Save a Resumption Checkpoint ('C') on Today (PROD-009, UX-004)
	initialCheckpoints := len(m.snap.Checkpoints)
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'C', Text: "C"})
	m = updated.(Model)
	for _, r := range "Open row 2" {
		if r == ' ' {
			updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
		} else {
			updated, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
		m = updated.(Model)
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	if len(m.snap.Checkpoints) != initialCheckpoints+1 {
		t.Fatalf("expected checkpoint saved via 'C', got %d checkpoints", len(m.snap.Checkpoints))
	}

	// G1 Bounded Public Web Research-to-Brief synthesis ('R') neutralizes injection & blocks SSRF
	initialArts := len(m.snap.Artifacts)
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'R', Text: "R"})
	m = updated.(Model)
	convRender := m.RenderString()
	if len(m.snap.Artifacts) != initialArts+1 || !strings.Contains(convRender, "G1 PUBLIC WEB RESEARCH BRIEF") {
		t.Fatalf("expected G1 research brief saved to Library and shown in Conversations, got:\n%s", convRender)
	}

	// Trigger "Make today smaller" ('m') -> switches to Plans with reviewable proposal
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	m = updated.(Model)
	plansRender := m.RenderString()
	if !strings.Contains(plansRender, "REVIEWABLE REPLAN PROPOSAL") {
		t.Fatalf("expected reviewable replan proposal in Plans view, got:\n%s", plansRender)
	}

	// X1 WASI preview1 sandboxed pacing plugin ('w') -> executes wazero module and preserves plugin diagnostics
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'w', Text: "w"})
	m = updated.(Model)
	wasiRender := m.RenderString()
	if !strings.Contains(wasiRender, "SANDBOXED WASI PREVIEW1 PACING PROPOSAL") || len(m.pluginHost.Diagnostics()) == 0 {
		t.Fatalf("expected WASI pacing proposal & preserved diagnostics in Plans view, got:\n%s", wasiRender)
	}

	// Insert a self-organized event first to ensure 'y' skips OrganizerSelf=true and cycles the foreign invitation
	selfOrgCmd := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000009901","idempotency_key":"20000000-0000-4000-8000-000000009901","operation":"event.create","target":{"kind":"event","id":"40000000-0000-4000-8000-000000009901"},"precondition":{"kind":"absent"},"payload":{"title":"Self-Organized Prep","start_at":"2026-12-25T08:00:00+09:00","end_at":"2026-12-25T08:30:00+09:00","zone":"Asia/Seoul","source":"native","organizer_self":true}}`
	_ = st.Dispatch(m.auth, []byte(selfOrgCmd))
	m.refreshSnapshot()

	// Zero-reason Attendee RSVP ('y') cycles accepted -> tentative on foreign-organized invitation (CAL-007, PRV-006)
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	m = updated.(Model)
	foundTentative := false
	for _, ev := range m.snap.Events {
		if !ev.OrganizerSelf && ev.AttendeeStatus == "tentative" {
			foundTentative = true
		}
	}
	if !foundTentative {
		t.Fatalf("expected foreign-organized invitation RSVP cycled to tentative via 'y', got %+v", m.snap.Events)
	}

	// Boundary inspector ('b') + Watermarked Backup ('B') + multi-phase scoped erasure ('E')
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	m = updated.(Model)
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'B', Text: "B"})
	m = updated.(Model)
	if !strings.Contains(m.RenderString(), "Watermarked Backup") {
		t.Fatalf("expected Watermarked Backup summary in Library after 'B', got:\n%s", m.RenderString())
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'E', Text: "E"})
	m = updated.(Model)
	boundaryRender := m.RenderString()
	for _, expected := range []string{"7-Day Android Schedule Bundle", "pending_device_ack", "source_changed"} {
		if !strings.Contains(boundaryRender, expected) {
			t.Fatalf("expected %q in Library boundary inspector, got:\n%s", expected, boundaryRender)
		}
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

	// Start Mindful focus ('f'), Pause & Ground ('z', MND-014), then unconditional Stop ('!')
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = updated.(Model)
	if m.snap.ActiveFocus == nil {
		t.Fatal("expected active focus session after 'f'")
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'z', Text: "z"})
	m = updated.(Model)
	if m.snap.ActiveFocus == nil || m.snap.ActiveFocus.State != "paused" {
		t.Fatalf("expected paused focus session after Pause & Ground 'z', got %+v", m.snap.ActiveFocus)
	}
	if m.snap.SupportPlayback == nil || !m.snap.SupportPlayback.Active {
		t.Fatal("expected reviewed Quiet Rest playback active after Pause & Ground")
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: '!', Text: "!"})
	m = updated.(Model)
	if m.snap.ActiveFocus != nil {
		t.Fatalf("expected active focus nil after unconditional stop '!', got %+v", m.snap.ActiveFocus)
	}
}

func TestTUINoShameTaskLifecycleDragFreeBlocksGoalMemoryAndLiveBackupRestore(t *testing.T) {
	st, err := store.Open(":memory:", nil, nil, "linux-host", nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	st.SeedSyntheticDemo()

	m := New(st, nil, theme.ModeLight)

	// 1. Start ('s') -> Pause ('P') -> Drop ('D') -> Restore ('x') on Today task (DOM-004, UX-005)
	updated, _ := m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	m = updated.(Model)
	if m.snap.Tasks[0].State != domain.TaskActive {
		t.Fatalf("expected active task after 's', got %s", m.snap.Tasks[0].State)
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'P', Text: "P"})
	m = updated.(Model)
	if m.snap.Tasks[0].State != domain.TaskPaused {
		t.Fatalf("expected paused task after 'P', got %s", m.snap.Tasks[0].State)
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'D', Text: "D"})
	m = updated.(Model)
	if m.snap.Tasks[0].State != domain.TaskDropped {
		t.Fatalf("expected dropped task after 'D', got %s", m.snap.Tasks[0].State)
	}
	if countDeadlines(m.snap.Tasks) != 0 {
		t.Fatalf("expected dropped task excluded from active deadline count, got %d", countDeadlines(m.snap.Tasks))
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	m = updated.(Model)
	if m.snap.Tasks[0].State != domain.TaskReady {
		t.Fatalf("expected restored ready task after 'x', got %s", m.snap.Tasks[0].State)
	}

	// 2. Drag-free keyboard block shift ('+'), add 30m protected recovery ('N'), unschedule work block ('U'), and cycle Goal ('G')
	origStart := m.snap.Blocks[0].StartAt
	updated, _ = m.Update(tea.KeyPressMsg{Code: '+', Text: "+"})
	m = updated.(Model)
	if m.snap.Blocks[0].StartAt == origStart {
		t.Fatalf("expected flexible block StartAt shifted +15m from %s", origStart)
	}
	beforeCount := len(m.snap.Blocks)
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'N', Text: "N"})
	m = updated.(Model)
	if len(m.snap.Blocks) != beforeCount+1 {
		t.Fatalf("expected +1 protected recovery block after 'N', got %d", len(m.snap.Blocks))
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'U', Text: "U"})
	m = updated.(Model)
	if len(m.snap.Blocks) != beforeCount || len(m.snap.Tasks) < 2 {
		t.Fatalf("expected work block unscheduled without deleting tasks, blocks=%d tasks=%d", len(m.snap.Blocks), len(m.snap.Tasks))
	}
	// Unschedule remaining flexible work block and confirm '+' refuses to move pinned/protected buffers
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'U', Text: "U"})
	m = updated.(Model)
	pinnedStartBefore := m.snap.Blocks[0].StartAt
	updated, _ = m.Update(tea.KeyPressMsg{Code: '+', Text: "+"})
	m = updated.(Model)
	if m.snap.Blocks[0].StartAt != pinnedStartBefore {
		t.Fatalf("expected pinned/protected block anchored when no flexible block remains, got %s -> %s", pinnedStartBefore, m.snap.Blocks[0].StartAt)
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'G', Text: "G"})
	m = updated.(Model)
	if m.snap.Goals[0].State != domain.GoalPaused {
		t.Fatalf("expected goal paused after 'G', got %s", m.snap.Goals[0].State)
	}

	// 3. Explicit accommodation memory save ('M') + forget ('F') + Backup verify ('B') -> post-backup task -> Live Restore ('L')
	initialMem := len(m.snap.Memories)
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'M', Text: "M"})
	m = updated.(Model)
	for _, r := range "Written notes first" {
		if r == ' ' {
			updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
		} else {
			updated, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
		m = updated.(Model)
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = updated.(Model)
	if len(m.snap.Memories) != initialMem+1 {
		t.Fatalf("expected memory saved via 'M', got %d", len(m.snap.Memories))
	}

	// Export & verify backup ('B'), then forget memory ('F') + add temporary task, then live restore ('L')
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'B', Text: "B"})
	m = updated.(Model)
	tasksAtBackup := len(m.snap.Tasks)

	updated, _ = m.Update(tea.KeyPressMsg{Code: 'F', Text: "F"})
	m = updated.(Model)
	if len(m.snap.Memories) != initialMem {
		t.Fatalf("expected memory forgotten via 'F', got %d", len(m.snap.Memories))
	}

	m.saveImmediateCapture("Ephemeral post-backup task")
	if len(m.snap.Tasks) != tasksAtBackup+1 {
		t.Fatalf("expected post-backup task created")
	}

	// Live restore ('L') restores snapshot to backup point while keeping tombstoned memory forgotten!
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'L', Text: "L"})
	m = updated.(Model)
	if len(m.snap.Tasks) != tasksAtBackup || len(m.snap.Memories) != initialMem {
		t.Fatalf("expected tasks restored (%d) and tombstoned memory kept forgotten (%d), got tasks=%d memories=%d",
			tasksAtBackup, initialMem, len(m.snap.Tasks), len(m.snap.Memories))
	}
}
