// Package tui implements Agenda's zero-idle-FPS, neurodivergent-friendly Terminal
// User Interface using Bubble Tea v2 and Lipgloss v2 (UX-001..UX-015).
// Navigation stays strictly fixed to Today, Conversations, Plans, and Library
// regardless of missed tasks or session state.
package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/google/uuid"
	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/integrations/dalgona"
	"github.com/gosuda/dsquid-agent/internal/notify"
	"github.com/gosuda/dsquid-agent/internal/planning"
	"github.com/gosuda/dsquid-agent/internal/protocol"
	"github.com/gosuda/dsquid-agent/internal/store"
	"github.com/gosuda/dsquid-agent/internal/theme"
)

// Surface enumerates the 4 invariant main navigation destinations (UX-001).
type Surface int

const (
	SurfaceToday Surface = iota
	SurfaceConversations
	SurfacePlans
	SurfaceLibrary
)

var surfaceNames = [4]string{"Today", "Conversations", "Plans", "Library"}

// PlansSubView enumerates Day, Week, Month, and keyboard-complete List views (UX-002).
type PlansSubView int

const (
	PlansViewList PlansSubView = iota
	PlansViewDay
	PlansViewWeek
	PlansViewMonth
)

var plansViewNames = [4]string{"List (Keyboard-Complete)", "Day", "Week", "Month"}

const sampleRehearsalICS = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:tui-rehearsal-1@agenda.local\r\nSUMMARY:Quiet Co-Design Sync\r\nDTSTART;TZID=Asia/Seoul:20261226T100000\r\nDTEND;TZID=Asia/Seoul:20261226T110000\r\nATTENDEE:mailto:guest@example.org\r\nATTACH:https://tracker.example.org/pixel.png\r\nBEGIN:VALARM\r\nACTION:AUDIO\r\nTRIGGER:-PT10M\r\nEND:VALARM\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

// Model holds deterministic TUI presentation state backed by Agenda's authoritative Store.
// Zero background ticker goroutines spin at idle (0 idle FPS).
type Model struct {
	store          *store.Store
	dalgona        *dalgona.Adapter
	auth           protocol.AuthContext
	snap           store.Snapshot
	mode           theme.Mode
	palette        theme.Palette
	surface        Surface
	plansView      PlansSubView
	compactDensity bool
	width          int
	height         int
	cursor         int

	capturing         bool
	capturePrompt     string
	captureKind       string // "task" | "ask"
	involvement       domain.InvolvementMode
	lastAgentReply    *dalgona.TurnResponse
	lastImportBatchID string
	exportPreview     string
	statusBanner      string
}

// New constructs a TUI Model connected to the local owner Store and optional Dalgona adapter.
func New(st *store.Store, dal *dalgona.Adapter, mode theme.Mode) Model {
	if mode == "" {
		mode = theme.ModeLight
	}
	snap, _ := st.Snapshot()
	return Model{
		store:        st,
		dalgona:      dal,
		auth:         protocol.AuthContext{PrincipalScope: "owner:local", DeviceID: "linux-host", OwnerEpoch: st.ActiveEpoch(), LocalOwner: true},
		snap:         snap,
		mode:         mode,
		palette:      theme.ForMode(mode),
		surface:      SurfaceToday,
		plansView:    PlansViewList,
		width:        110,
		height:       34,
		involvement:  domain.InvolvementHint,
		statusBanner: "Ready · Manual core works offline without a model. Press 'c' to capture, 'f' for voluntary Mindful focus.",
	}
}

func (m Model) Init() tea.Cmd {
	// Zero idle timers: never spin a background tick loop when nothing is moving.
	return nil
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 40 {
			m.width = msg.Width
		}
		if msg.Height > 16 {
			m.height = msg.Height
		}
		return m, nil

	case tea.KeyPressMsg:
		if m.capturing {
			return m.handleCaptureKey(msg)
		}
		return m.handleNormalKey(msg)
	}
	return m, nil
}

func (m Model) handleCaptureKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "esc":
		m.capturing = false
		m.capturePrompt = ""
		m.statusBanner = "Capture canceled; existing records untouched."
		return m, nil
	case "enter":
		text := m.capturePrompt
		m.capturing = false
		m.capturePrompt = ""
		if m.captureKind == "ask" {
			m.runBoundedAsk(text)
		} else {
			m.saveImmediateCapture(text)
		}
		return m, nil
	case "backspace":
		runes := []rune(m.capturePrompt)
		if len(runes) > 0 {
			m.capturePrompt = string(runes[:len(runes)-1])
		}
		return m, nil
	case "space":
		m.capturePrompt += " "
		return m, nil
	default:
		if len([]rune(key)) == 1 {
			m.capturePrompt += key
		}
		return m, nil
	}
}

func (m Model) handleNormalKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q":
		return m, tea.Quit

	// Invariant 4-surface navigation (UX-001)
	case "1":
		m.surface = SurfaceToday
		m.cursor = 0
	case "2":
		m.surface = SurfaceConversations
		m.cursor = 0
	case "3":
		m.surface = SurfacePlans
		m.cursor = 0
	case "4":
		m.surface = SurfaceLibrary
		m.cursor = 0
	case "tab":
		m.surface = Surface((int(m.surface) + 1) % 4)
		m.cursor = 0

	// Cursor navigation without fine pointer control (UX-002, UX-014)
	case "j", "down":
		if m.cursor < m.maxCursor()-1 {
			m.cursor++
		}
	case "k", "up":
		if m.cursor > 0 {
			m.cursor--
		}

	// Plans view switcher: List / Day / Week / Month (UX-002)
	case "v":
		m.plansView = PlansSubView((int(m.plansView) + 1) % 4)
		m.statusBanner = "Plans view switched to " + plansViewNames[m.plansView]

	// Density toggle (UX-002, UX-A01: never alters data, consent, or destinations)
	case "d":
		m.compactDensity = !m.compactDensity
		if m.compactDensity {
			m.statusBanner = "Density: Compact · Data, consent, and navigation unchanged."
		} else {
			m.statusBanner = "Density: Spacious · Calm breathing room active."
		}

	// Theme toggle: Warm Daylight <-> Evening Low-Sensory Dark (UX-013)
	case "t":
		if m.mode == theme.ModeLight {
			m.mode = theme.ModeDark
		} else {
			m.mode = theme.ModeLight
		}
		m.palette = theme.ForMode(m.mode)
		m.statusBanner = "Theme switched to " + string(m.mode) + " mode (identical semantic tokens)."

	// Direct zero-classification capture (UX-003)
	case "c":
		m.capturing = true
		m.captureKind = "task"
		m.capturePrompt = ""
		m.statusBanner = "Direct Capture: Type your task verbatim and press Enter (Esc cancels; no category or date required)."

	// Ask Agenda with PROD-018 requested involvement selector
	case "a":
		m.surface = SurfaceConversations
		m.capturing = true
		m.captureKind = "ask"
		m.capturePrompt = ""
		m.statusBanner = fmt.Sprintf("Ask Agenda (%s mode): Type request and press Enter.", m.involvement)

	// Cycle PROD-018 involvement role without quiz or penalty
	case "i":
		modes := []domain.InvolvementMode{
			domain.InvolvementHint,
			domain.InvolvementCritique,
			domain.InvolvementGuidedPractice,
			domain.InvolvementDraft,
		}
		for idx, cur := range modes {
			if cur == m.involvement {
				m.involvement = modes[(idx+1)%len(modes)]
				break
			}
		}
		m.statusBanner = fmt.Sprintf("Requested involvement set to %s (changeable anytime without quiz or lock).", m.involvement)

	// Task start / complete / restore on selected item (DOM-004: start NEVER starts a timer!)
	case "s":
		m.transitionSelectedTask(protocol.OpTaskStart)
	case "x", "enter":
		if m.surface == SurfacePlans && m.snap.LatestProposal != nil {
			m.acceptLatestProposal()
		} else {
			m.toggleCompleteOrRestoreSelectedTask()
		}

	// Zero-guilt disruption controls (PROD-010, UX-006)
	case "m":
		m.triggerDisruption(planning.DisruptionMakeTodaySmaller)
	case "l":
		m.triggerDisruption(planning.DisruptionRunningLate)
	case "g":
		m.triggerDisruption(planning.DisruptionSomethingChanged)

	// Voluntary Mindful focus start (25m, 1 gentle check-in) & unconditional local Stop (MND-002, MND-012)
	case "f":
		m.startOrPauseMindfulFocus()
	case "!":
		m.unconditionalLocalStop()

	// Quiet controls: separate Focus-only quiet vs All-reminders quiet (UX-009, NOT-010)
	case "u":
		m.cycleQuietScope()

	// Low-input Silent Rest route without exercise or questionnaire (MND-014, UX-010)
	case "r":
		m.toggleSilentRest()

	// Q1 Migration: side-effect-free .ics import rehearsal / batch undo (CAL-017, DOM-013)
	case "p":
		m.toggleICSImportRehearsal()

	// Q1 Migration & Portable Exit: sanitized Busy .ics + PRV-019 departure archive preview (CAL-018, UX-011)
	case "e":
		m.previewSanitizedExport()
	}
	return m, nil
}

func (m *Model) refreshSnapshot() {
	if snap, err := m.store.Snapshot(); err == nil {
		m.snap = snap
	}
}

func (m *Model) maxCursor() int {
	switch m.surface {
	case SurfaceToday, SurfacePlans:
		if len(m.snap.Tasks) == 0 {
			return 1
		}
		return len(m.snap.Tasks)
	case SurfaceLibrary:
		n := len(m.snap.Artifacts) + len(m.snap.Memories)
		if n == 0 {
			return 1
		}
		return n
	default:
		return 1
	}
}

func (m *Model) saveImmediateCapture(title string) {
	id := uuid.NewString()
	payload, _ := json.Marshal(map[string]any{"title": title})
	cmd := fmt.Sprintf(`{"schema_version":"1","command_id":%q,"idempotency_key":%q,"operation":"task.create","target":{"kind":"task","id":%q},"precondition":{"kind":"absent"},"payload":%s}`,
		uuid.NewString(), uuid.NewString(), id, string(payload))
	rep := m.store.Dispatch(m.auth, []byte(cmd))
	if rep.Outcome == protocol.OutcomeCommitted {
		m.refreshSnapshot()
		m.statusBanner = fmt.Sprintf("Saved [accepted_by_owner · rev 0]: %q (no classification or model required).", title)
	} else if rep.Error != nil {
		// UX-015: Preserve recoverable input on error!
		m.capturing = true
		m.captureKind = "task"
		m.capturePrompt = title
		m.statusBanner = fmt.Sprintf("Not saved (%s): %s — your text is preserved.", rep.Error.Code, rep.Error.Message)
	}
}

func (m *Model) transitionSelectedTask(op string) {
	if len(m.snap.Tasks) == 0 || m.cursor >= len(m.snap.Tasks) {
		return
	}
	tk := m.snap.Tasks[m.cursor]
	cmd := fmt.Sprintf(`{"schema_version":"1","command_id":%q,"idempotency_key":%q,"operation":%q,"target":{"kind":"task","id":%q},"precondition":{"kind":"revision","revision":%d},"payload":{}}`,
		uuid.NewString(), uuid.NewString(), op, tk.ID, tk.Revision)
	rep := m.store.Dispatch(m.auth, []byte(cmd))
	m.refreshSnapshot()
	if rep.Outcome == protocol.OutcomeCommitted {
		m.statusBanner = fmt.Sprintf("Task %q -> active [accepted_by_owner · no automatic timer started].", tk.Title)
	} else if rep.Error != nil {
		m.statusBanner = fmt.Sprintf("Could not update task (%s): %s", rep.Error.Code, rep.Error.Message)
	}
}

func (m *Model) toggleCompleteOrRestoreSelectedTask() {
	if len(m.snap.Tasks) == 0 || m.cursor >= len(m.snap.Tasks) {
		return
	}
	tk := m.snap.Tasks[m.cursor]
	op := protocol.OpTaskComplete
	if tk.State.IsTerminal() {
		op = protocol.OpTaskRestore
	}
	cmd := fmt.Sprintf(`{"schema_version":"1","command_id":%q,"idempotency_key":%q,"operation":%q,"target":{"kind":"task","id":%q},"precondition":{"kind":"revision","revision":%d},"payload":{}}`,
		uuid.NewString(), uuid.NewString(), op, tk.ID, tk.Revision)
	rep := m.store.Dispatch(m.auth, []byte(cmd))
	m.refreshSnapshot()
	if rep.Outcome == protocol.OutcomeCommitted {
		m.statusBanner = fmt.Sprintf("Updated %q via %s [accepted_by_owner · rev %d].", tk.Title, op, *rep.CommittedRevision)
	} else if rep.Error != nil {
		m.statusBanner = fmt.Sprintf("Refused (%s): %s", rep.Error.Code, rep.Error.Message)
	}
}

func (m *Model) triggerDisruption(kind planning.DisruptionKind) {
	propID := uuid.NewString()
	cmd := fmt.Sprintf(`{"schema_version":"1","command_id":%q,"idempotency_key":%q,"operation":"plan.disrupt","target":{"kind":"proposal","id":%q},"precondition":{"kind":"absent"},"payload":{"disruption":%q,"horizon_date":"2026-12-25","zone":"Asia/Seoul","late_minutes":20}}`,
		uuid.NewString(), uuid.NewString(), propID, string(kind))
	rep := m.store.Dispatch(m.auth, []byte(cmd))
	m.refreshSnapshot()
	if rep.Outcome == protocol.OutcomeCommitted {
		m.surface = SurfacePlans
		m.statusBanner = fmt.Sprintf("Reviewable proposal ready (%s) · Protected recovery untouched. Press Enter on Plans to accept.", kind)
	}
}

func (m *Model) acceptLatestProposal() {
	if m.snap.LatestProposal == nil {
		return
	}
	cmd := fmt.Sprintf(`{"schema_version":"1","command_id":%q,"idempotency_key":%q,"operation":"plan.accept","target":{"kind":"plan","id":%q},"precondition":{"kind":"revision","revision":0},"payload":{"proposal_id":%q}}`,
		uuid.NewString(), uuid.NewString(), uuid.NewString(), m.snap.LatestProposal.ID)
	rep := m.store.Dispatch(m.auth, []byte(cmd))
	m.refreshSnapshot()
	if rep.Outcome == protocol.OutcomeCommitted {
		m.statusBanner = "Accepted smaller/adjusted schedule [accepted_by_owner]. Tasks and deadlines remain intact."
	} else if rep.Error != nil {
		m.statusBanner = fmt.Sprintf("Proposal stale (%s): %s", rep.Error.Code, rep.Error.Message)
	}
}

func (m *Model) startOrPauseMindfulFocus() {
	if m.snap.ActiveFocus == nil {
		id := uuid.NewString()
		cmd := fmt.Sprintf(`{"schema_version":"1","command_id":%q,"idempotency_key":%q,"operation":"focus.start","target":{"kind":"focus_session","id":%q},"precondition":{"kind":"absent"},"payload":{"duration_seconds":1500,"cue_offsets_seconds":[1500]}}`,
			uuid.NewString(), uuid.NewString(), id)
		rep := m.store.Dispatch(m.auth, []byte(cmd))
		m.refreshSnapshot()
		if rep.Outcome == protocol.OutcomeCommitted {
			m.statusBanner = "Mindful focus started [device-owned · 25m boundary · 0 surveillance · press '!' anytime to stop]."
		}
		return
	}
	af := m.snap.ActiveFocus
	op := protocol.OpFocusPause
	if af.State == "paused" {
		op = protocol.OpFocusResume
	}
	cmd := fmt.Sprintf(`{"schema_version":"1","command_id":%q,"idempotency_key":%q,"operation":%q,"target":{"kind":"focus_session","id":%q},"precondition":{"kind":"revision","revision":%d},"payload":{}}`,
		uuid.NewString(), uuid.NewString(), op, af.ID, af.Revision)
	_ = m.store.Dispatch(m.auth, []byte(cmd))
	m.refreshSnapshot()
	m.statusBanner = fmt.Sprintf("Mindful session updated (%s).", op)
}

func (m *Model) unconditionalLocalStop() {
	m.store.Support().Stop()
	if m.snap.ActiveFocus != nil {
		af := m.snap.ActiveFocus
		cmd := fmt.Sprintf(`{"schema_version":"1","command_id":%q,"idempotency_key":%q,"operation":"focus.stop","target":{"kind":"focus_session","id":%q},"precondition":{"kind":"revision","revision":%d},"payload":{}}`,
			uuid.NewString(), uuid.NewString(), af.ID, af.Revision)
		_ = m.store.Dispatch(m.auth, []byte(cmd))
	}
	m.refreshSnapshot()
	m.statusBanner = "Stopped locally immediately [suppression fence active · zero task or calendar mutations]."
}

func (m *Model) cycleQuietScope() {
	next := notify.QuietFocus
	switch m.snap.QuietPolicy.Scope {
	case notify.QuietNone:
		next = notify.QuietFocus
	case notify.QuietFocus:
		next = notify.QuietOptional
	case notify.QuietOptional:
		next = notify.QuietAll
	default:
		next = notify.QuietNone
	}
	cmd := fmt.Sprintf(`{"schema_version":"1","command_id":%q,"idempotency_key":%q,"operation":"quiet.set","target":{"kind":"quiet_policy","id":%q},"precondition":{"kind":"absent"},"payload":{"scope":%q,"duration_minutes":45}}`,
		uuid.NewString(), uuid.NewString(), uuid.NewString(), string(next))
	_ = m.store.Dispatch(m.auth, []byte(cmd))
	m.refreshSnapshot()
	m.statusBanner = fmt.Sprintf("Quiet policy: scope=%s for 45m (Focus prompts and All reminders remain distinct).", next)
}

func (m *Model) toggleSilentRest() {
	if m.snap.SupportPlayback != nil && m.snap.SupportPlayback.Active {
		m.store.Support().Stop()
		m.refreshSnapshot()
		m.statusBanner = "Returned from Quiet Rest without penalty or questionnaire."
		return
	}
	_, err := m.store.Support().Start(uuid.NewString(), "pack.silent-rest.v1")
	m.refreshSnapshot()
	if err == nil {
		m.statusBanner = "Quiet Rest active (0 exercises, 0 audio, 0 timers). Press 'r' or '!' to Return anytime."
	}
}

func (m *Model) toggleICSImportRehearsal() {
	m.surface = SurfaceLibrary
	if m.lastImportBatchID != "" {
		if err := m.store.UndoICSImportBatch(m.lastImportBatchID); err != nil {
			m.statusBanner = fmt.Sprintf("Import batch undo refused (%s): %s", domain.CodeOf(err), err.Error())
			return
		}
		m.lastImportBatchID = ""
		m.refreshSnapshot()
		m.statusBanner = "Undid local .ics import batch cleanly before external publication (DOM-013, CAL-017)."
		return
	}
	srcID := "tui-rehearsal-" + uuid.NewString()[:8]
	prev, err := m.store.PreviewICSImport(srcID, []byte(sampleRehearsalICS))
	if err != nil {
		m.statusBanner = fmt.Sprintf("Import preview failed (%s): %s", domain.CodeOf(err), err.Error())
		return
	}
	batch, err := m.store.CommitICSImport(m.auth, prev.PreviewID, prev.SourceDigest)
	if err != nil {
		m.statusBanner = fmt.Sprintf("Import commit failed (%s): %s", domain.CodeOf(err), err.Error())
		return
	}
	m.lastImportBatchID = batch.BatchID
	m.refreshSnapshot()
	suppressed := 0
	if len(prev.Entries) > 0 {
		suppressed = len(prev.Entries[0].SuppressedEffects)
	}
	m.statusBanner = fmt.Sprintf("Committed local .ics import (%d mapped · %d external side effects suppressed · press 'p' to undo).", prev.MappedCount, suppressed)
}

func (m *Model) previewSanitizedExport() {
	m.surface = SurfaceLibrary
	arch, err := m.store.BuildPortableArchive(true)
	if err != nil {
		m.statusBanner = fmt.Sprintf("Archive export failed (%s): %s", domain.CodeOf(err), err.Error())
		return
	}
	rep := arch.ICSExport.FidelityReport
	m.exportPreview = fmt.Sprintf(
		"Archive %s · Events exported as Busy: %d · Private prep stripped: %d · Protected recovery kept private: %d · Live secrets included: %v · Quarantined outbox effects: %d",
		arch.ArchiveFormatVersion,
		rep.ExportedEvents,
		rep.ExcludedPrivatePrepCount,
		rep.ExcludedRecoveryBlockCount,
		arch.LiveSecretsIncluded,
		arch.QuarantinedEffects,
	)
	m.statusBanner = "Previewed sanitized Busy .ics & portable departure archive (zero private notes disclosed)."
}

func (m *Model) runBoundedAsk(prompt string) {
	if m.dalgona == nil {
		m.statusBanner = "AI unavailable (manual core unaffected). Direct task/calendar editing remains active."
		return
	}
	resp, err := m.dalgona.AskBounded(context.Background(), prompt, m.involvement, time.Now().UTC())
	if err != nil {
		m.statusBanner = fmt.Sprintf("AI unavailable (%s): %s · Manual core unaffected.", domain.CodeOf(err), err.Error())
		return
	}
	m.lastAgentReply = resp
	m.statusBanner = fmt.Sprintf("Assistant replied under %s involvement [0 execution authority granted].", resp.Involvement)
}
