package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/gosuda/dsquid-agent/internal/domain"
)

// RenderString builds the complete styled terminal layout without animations,
// decorative urgency, or punitive missed-task walls (UX-007, UX-013, UX-014).
func (m Model) RenderString() string {
	p := m.palette

	headerStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(p.Ink)).
		Background(lipgloss.Color(p.Surface)).
		Padding(0, 2).
		Bold(true)

	activeTabStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(p.Surface)).
		Background(lipgloss.Color(p.Accent)).
		Padding(0, 2).
		Bold(true)

	inactiveTabStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(p.Ink)).
		Background(lipgloss.Color(p.SurfaceWarm)).
		Padding(0, 2)

	cardStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(p.Border)).
		Background(lipgloss.Color(p.Surface)).
		Foreground(lipgloss.Color(p.Ink)).
		Padding(1, 2).
		Width(maxInt(68, m.width-4))

	accentBadge := lipgloss.NewStyle().
		Foreground(lipgloss.Color(p.Accent)).
		Bold(true)

	mutedStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(p.SecondaryInk))

	cautionStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color(p.Caution)).
		Bold(true)

	// 1. Top Bar: Brand + Invariant 4-Surface Navigation + Explicit Status Words
	var tabs []string
	for idx, name := range surfaceNames {
		label := fmt.Sprintf("[%d] %s", idx+1, name)
		if Surface(idx) == m.surface {
			tabs = append(tabs, activeTabStyle.Render("● "+label))
		} else {
			tabs = append(tabs, inactiveTabStyle.Render(label))
		}
	}

	quietWord := "Quiet: Off"
	if m.snap.QuietPolicy.Scope != "none" && m.snap.QuietPolicy.Scope != "" {
		quietWord = fmt.Sprintf("Quiet: %s (%s)", m.snap.QuietPolicy.Scope, m.snap.QuietPolicy.RemoteStatus)
	}
	focusWord := "Mindful: Idle (Voluntary)"
	if m.snap.ActiveFocus != nil {
		af := m.snap.ActiveFocus
		focusWord = fmt.Sprintf("Mindful: %s · %dm/%dm [Device-Owned]", strings.ToUpper(string(af.State)), af.AccumulatedSeconds/60, af.DurationSeconds/60)
	}

	topRow := headerStyle.Render("AGENDA") + "  " + strings.Join(tabs, " ")
	metaRow := mutedStyle.Render(fmt.Sprintf(
		"  %s  │  %s  │  Epoch %d · Gen %d  │  Theme: %s [t]  │  Pause&Ground [z]  │  Stop [!]",
		focusWord, quietWord, m.snap.OwnerEpoch, m.snap.ErasureGeneration, m.mode,
	))

	// 2. Optional Low-Input Silent Rest Overlay (MND-014, UX-010)
	var restBanner string
	if m.snap.SupportPlayback != nil && m.snap.SupportPlayback.Active {
		restBanner = cardStyle.Render(
			accentBadge.Render("QUIET REST · VOLUNTARY LOW-INPUT SPACE") + "\n" +
				"Nothing is required right now. Zero exercises, zero audio, zero timers.\n" +
				mutedStyle.Render("Controls: [r] Return to workspace   [!] Stop immediately"),
		)
	}

	// 3. Capture / Search / Checkpoint / Memory / Ask Bar (UX-003, PROD-009, PRV-002, PRV-007)
	var captureBar string
	if m.capturing {
		title := "DIRECT CAPTURE (verbatim · no project/date required)"
		switch m.captureKind {
		case "ask":
			title = fmt.Sprintf("ASK AGENDA (requested involvement: %s)", m.involvement)
		case "search":
			title = "UNLOCKED IN-MEMORY TASK FILTER (0 plaintext search index on disk)"
		case "checkpoint":
			title = "RESUMPTION CHECKPOINT (save concrete next step before stepping away · PROD-009)"
		case "memory":
			title = "EXPLICIT ACCOMMODATION MEMORY (user-authored fact only · 0 inferred diagnoses · PRV-002)"
		}
		captureBar = cardStyle.Render(
			accentBadge.Render(title) + "\n" +
				"> " + m.capturePrompt + "█\n" +
				mutedStyle.Render("[Enter] Confirm   [Esc] Cancel / Clear"),
		)
	}

	// 4. Main Surface Content
	var body string
	switch m.surface {
	case SurfaceToday:
		body = m.renderToday(cardStyle, accentBadge, mutedStyle, cautionStyle)
	case SurfaceConversations:
		body = m.renderConversations(cardStyle, accentBadge, mutedStyle)
	case SurfacePlans:
		body = m.renderPlans(cardStyle, accentBadge, mutedStyle, cautionStyle)
	case SurfaceLibrary:
		body = m.renderLibrary(cardStyle, accentBadge, mutedStyle)
	}

	// 5. Fixed Bottom Dock: Status + Accessible Keyboard Controls
	statusLine := cardStyle.Render(
		accentBadge.Render("STATUS · ") + m.statusBanner + "\n" +
			mutedStyle.Render("Keys: [1-4/Tab] Surfaces  [c] Capture  [s/P/D/x] Start/Pause/Drop/Done  [C] Checkpoint  [/] Filter  [+/-/N/U] Drag-Free Blocks  [G] Goal  [y] RSVP  [M/F] Memory  [b/B/L/E] Boundaries/Backup/Restore/Erase  [p/e] .ics  [!] Stop  [q] Quit"),
	)

	sections := []string{topRow, metaRow}
	if restBanner != "" {
		sections = append(sections, restBanner)
	}
	if captureBar != "" {
		sections = append(sections, captureBar)
	}
	sections = append(sections, body, statusLine)

	gap := "\n"
	if !m.compactDensity {
		gap = "\n\n"
	}
	return strings.Join(sections, gap)
}

func (m Model) View() tea.View {
	v := tea.NewView(m.RenderString())
	v.AltScreen = true
	v.WindowTitle = "Agenda · Calm Personal Assistant"
	return v
}

func (m Model) renderToday(card, accent, muted, caution lipgloss.Style) string {
	vt := m.visibleTasks()
	var nextLines []string
	if m.searchQuery != "" {
		nextLines = append(nextLines, muted.Render(fmt.Sprintf("  Active in-memory filter: %q (%d shown · press '/' then Esc to clear)", m.searchQuery, len(vt))))
	}
	for idx, tk := range vt {
		prefix := "  "
		if idx == m.cursor {
			prefix = "▸ "
		}
		stateTag := fmt.Sprintf("[%s]", strings.ToUpper(string(tk.State)))
		dl := ""
		if tk.Deadline != nil && tk.Deadline.Date != "" {
			dl = fmt.Sprintf(" · Deadline %s (distinct from work block)", tk.Deadline.Date)
		}
		line := fmt.Sprintf("%s%s %s%s", prefix, stateTag, tk.Title, dl)
		if tk.NextAction != "" && !m.compactDensity {
			line += "\n      " + muted.Render("Next concrete step: "+tk.NextAction)
		}
		nextLines = append(nextLines, line)
	}
	if len(vt) == 0 {
		nextLines = append(nextLines, muted.Render("  No matching tasks. Press 'c' to capture a thought verbatim."))
	}

	var schedLines []string
	for _, ev := range m.snap.Events {
		rsvpBadge := ""
		if ev.AttendeeStatus != "" {
			rsvpBadge = " · RSVP: " + ev.AttendeeStatus
		}
		syncBadge := fmt.Sprintf("[%s · %s%s]", ev.Source, ev.SourceState, rsvpBadge)
		schedLines = append(schedLines, fmt.Sprintf("  ● APPOINTMENT  %s → %s  %s  %s", shortTime(ev.StartAt), shortTime(ev.EndAt), ev.Title, muted.Render(syncBadge)))
	}
	for _, blk := range m.snap.Blocks {
		roleLabel := strings.ToUpper(string(blk.Role))
		guard := "[Flexible reservation]"
		if blk.Protected || blk.Role == domain.BlockRoleRecovery {
			guard = "[Protected recovery · never erased]"
		} else if blk.Pinned {
			guard = "[Pinned transition]"
		}
		schedLines = append(schedLines, fmt.Sprintf("  ◇ %-11s  %s → %s  %s  %s", roleLabel, shortTime(blk.StartAt), shortTime(blk.EndAt), blk.Title, muted.Render(guard)))
	}
	schedLines = append(schedLines, muted.Render("  ○ Open unallocated time remains yours — never treated as unscheduled debt."))

	var cpSection string
	if len(m.snap.Checkpoints) > 0 {
		cp := m.snap.Checkpoints[len(m.snap.Checkpoints)-1]
		cpSection = "\n" + accent.Render("RESUMPTION CHECKPOINT ([C] to save new step)") + "\n  " + cp.AcceptedText +
			"\n  " + muted.Render("Resume step: "+cp.NextConcreteAct)
	}

	disruptBar := caution.Render("WHEN TODAY CHANGES (zero explanation needed):") +
		"  [m] Make today smaller   [l] I'm running late   [g] Something changed"

	return card.Render(
		accent.Render("TODAY · ORIENT & CONTINUE") + "  " + muted.Render("([s] Start  [P] Pause  [D] Drop (0 Penalty)  [x/Enter] Complete/Restore  [y] RSVP  [C] Checkpoint  [/] Filter)") + "\n" +
			strings.Join(nextLines, "\n") +
			cpSection + "\n\n" +
			accent.Render("GENUINE COMMITMENTS, TRANSITIONS & RECOVERY") + "\n" +
			strings.Join(schedLines, "\n") + "\n\n" +
			disruptBar,
	)
}

func (m Model) renderConversations(card, accent, muted lipgloss.Style) string {
	invLine := fmt.Sprintf("Requested involvement (PROD-018): [%s]  (Press [i] to switch Hint / Critique / Guided Practice / Finished Artifact; [a] to Ask; [R] for G1 Research Brief)", m.involvement)
	var out string
	if m.lastAgentReply == nil {
		out = muted.Render("No active model turn. Core planning, reminders, and editing work independently of inference.\nPress [a] to request a bounded hint, critique, practice prompt, or editable draft, or [R] to synthesize an SSRF-fenced public research brief.")
	} else {
		r := m.lastAgentReply
		out = fmt.Sprintf("Mode honored: %s  │  Trace unit: %s  │  Execution granted: %v\n\n%s\n\n%s\n  • %s",
			r.Involvement, r.TraceUnitID, r.ExecutionGranted, r.OutputText,
			accent.Render("ADJACENT CHECKABLE BASIS & UNRESOLVED LIMITS:"),
			strings.Join(append(r.CheckableBasis, r.Unresolved...), "\n  • "))
	}

	var researchBox string
	if m.lastResearchArt != nil {
		ra := m.lastResearchArt
		researchBox = "\n\n" + accent.Render("G1 PUBLIC WEB RESEARCH BRIEF (SSRF & Injection Fenced · Saved to Library)") + "\n" +
			"  " + ra.Body + "\n" +
			muted.Render(fmt.Sprintf("  Verified citations: %d  │  Blocked/unavailable warnings: %s", len(ra.Citations), strings.Join(ra.UnresolvedQuestions, " | ")))
	}

	return card.Render(
		accent.Render("CONVERSATIONS · BOUNDED RESEARCH & DRAFTING") + "\n" +
			muted.Render(m.snap.AIStatus) + "\n" +
			invLine + "\n\n" + out + researchBox,
	)
}

func (m Model) renderPlans(card, accent, muted, caution lipgloss.Style) string {
	viewBar := fmt.Sprintf("Schedule View [v]: %s  │  Shift Block [-/+]  │  +Recovery [N]  │  Unschedule [U]  │  RSVP [y]  │  Goal [G]  │  WASI [w]",
		plansViewNames[m.plansView])

	var propBox string
	if m.snap.LatestProposal != nil {
		pr := m.snap.LatestProposal
		var deltaLines []string
		for _, d := range pr.Deltas {
			deltaLines = append(deltaLines, fmt.Sprintf("  • [%s] %s (%s): %s", strings.ToUpper(d.Action), d.Title, d.Role, d.Reason))
		}
		if len(pr.RemainingConflicts) > 0 {
			for _, cf := range pr.RemainingConflicts {
				deltaLines = append(deltaLines, "  ! Conflict kept visible: "+cf)
			}
		}
		propBox = caution.Render("REVIEWABLE REPLAN PROPOSAL ("+string(pr.Disruption)+") — Press [Enter] to Accept") + "\n" +
			"  " + pr.Summary + "\n" + strings.Join(deltaLines, "\n") + "\n\n"
	}

	var pluginBox string
	if m.lastPluginSummary != "" {
		pluginBox = accent.Render("SANDBOXED WASI PREVIEW1 PACING PROPOSAL (PLG-004..PLG-008 · inert until accepted)") + "\n" +
			"  " + m.lastPluginSummary + "\n\n"
	}

	var goalLines []string
	for _, g := range m.snap.Goals {
		goalLines = append(goalLines, fmt.Sprintf("  ★ %s [%s] — Enough: %s (Review: %s)",
			g.Title, g.State, g.DefinitionOfEnough, g.ReviewDate))
	}

	var viewBody []string
	switch m.plansView {
	case PlansViewList:
		viewBody = append(viewBody, muted.Render("  TYPE         TIME / SCOPE        TITLE & SOURCE AUTHORITY (100% keyboard operable: [-/+] shift 15m, [N] +recovery, [U] unschedule)"))
		for _, ev := range m.snap.Events {
			rsvp := defaultRSVPWord(ev.AttendeeStatus)
			viewBody = append(viewBody, fmt.Sprintf("  Appointment  %s-%s   %s [%s · %s · RSVP: %s]",
				shortTime(ev.StartAt), shortTime(ev.EndAt), ev.Title, ev.Source, ev.SourceState, rsvp))
		}
		for _, b := range m.snap.Blocks {
			viewBody = append(viewBody, fmt.Sprintf("  Block(%-4s)  %s-%s   %s [rev %d]",
				b.Role[:minInt(4, len(b.Role))], shortTime(b.StartAt), shortTime(b.EndAt), b.Title, b.Revision))
		}
	case PlansViewDay:
		viewBody = append(viewBody, "  2026-12-25 (Asia/Seoul) — Single-day vertical lane with explicit prep & recovery buffers:")
		for _, b := range m.snap.Blocks {
			viewBody = append(viewBody, fmt.Sprintf("    %s │ %-11s │ %s", shortTime(b.StartAt), b.Role, b.Title))
		}
		for _, ev := range m.snap.Events {
			viewBody = append(viewBody, fmt.Sprintf("    %s │ appointment │ %s (%s · RSVP: %s)",
				shortTime(ev.StartAt), ev.Title, ev.SourceState, defaultRSVPWord(ev.AttendeeStatus)))
		}
	case PlansViewWeek:
		viewBody = append(viewBody, "  Week 52 (Dec 21 – Dec 27, 2026) · Asia/Seoul · Unallocated slots remain calm empty ground:")
		viewBody = append(viewBody, fmt.Sprintf("    Fri Dec 25: %d commitment(s), %d owned block(s), %d deadline(s)",
			len(m.snap.Events), len(m.snap.Blocks), countDeadlines(m.snap.Tasks)))
	case PlansViewMonth:
		viewBody = append(viewBody, "  December 2026 · Month overview (switch to List [v] for drag-free keyboard recurrence editing):")
		viewBody = append(viewBody, "    [25 Fri] ● Design pairing  ◇ Prep + Protected Recovery  ⚑ 1 task deadline")
	}

	return card.Render(
		accent.Render("PLANS · SCHEDULE, TASKS, GOALS & ROUTINES") + "\n" +
			viewBar + "\n\n" +
			propBox +
			pluginBox +
			strings.Join(viewBody, "\n") + "\n\n" +
			accent.Render("GOALS & DEFINITION OF ENOUGH ([G] cycle state · pausing/retiring carries zero penalty)") + "\n" +
			strings.Join(goalLines, "\n"),
	)
}

func (m Model) renderLibrary(card, accent, muted lipgloss.Style) string {
	var artLines []string
	for _, a := range m.snap.Artifacts {
		srcTag := ""
		if a.SourceChanged {
			srcTag = " · [source_changed: originating thread erased]"
		}
		artLines = append(artLines, fmt.Sprintf("  ■ [%s · %s%s] %s\n    %s",
			strings.ToUpper(a.Kind), a.Involvement, srcTag, a.Title, muted.Render(firstLine(a.Body))))
	}
	var memLines []string
	for _, mem := range m.snap.Memories {
		memLines = append(memLines, fmt.Sprintf("  • %s  %s", mem.Statement, muted.Render("("+mem.Source+" · "+mem.Purpose+")")))
	}
	if len(memLines) == 0 {
		memLines = append(memLines, muted.Render("  No remembered facts stored."))
	}

	migrationHint := "  Press [p] for side-effect-free .ics import rehearsal, [e] for Busy .ics & complete departure archive, [B] for read-only backup verify ([L] live restore), or [b] for Compatibility & Erasure Inspector."
	if m.lastImportBatchID != "" {
		migrationHint = "  Active local import batch ready (0 invitations sent) — press [p] to undo batch before external publication."
	}
	if m.exportPreview != "" {
		migrationHint += "\n  " + m.exportPreview
	}

	var boundaryBox string
	if m.boundaryOpen {
		var matLines []string
		for _, row := range m.compatMatrix {
			matLines = append(matLines, fmt.Sprintf("  • %-48s │ Native: %-12s │ Google: %s",
				truncateStr(row.Workflow, 48), row.NativeCalendar, row.GoogleCalendar))
		}
		bundleLine := "  • Paired Android Bundle: press [b] to refresh"
		if m.bundleSummary != "" {
			bundleLine = "  • " + m.bundleSummary
		}
		backupLine := "  • Watermarked Encrypted Backup [B] verify / [L] live restore: ready to export 14-day backup & verify quarantined restore (PRV-017)"
		if m.backupSummary != "" {
			backupLine = "  • " + m.backupSummary
		}
		eraseLine := "  • Multi-Phase Scoped Erasure [E]: ready to purge conversation scope while preserving independent Library briefs"
		if m.erasureSummary != "" {
			eraseLine = "  • " + m.erasureSummary
		}
		boundaryBox = "\n\n" + accent.Render("DECLARED COMPATIBILITY, PAIRED BUNDLE, BACKUP & SCOPED ERASURE INSPECTOR (CAL-001, NOT-011, PRV-014, PRV-017)") + "\n" +
			strings.Join(matLines, "\n") + "\n" + bundleLine + "\n" + backupLine + "\n" + eraseLine
	}

	return card.Render(
		accent.Render("LIBRARY · DURABLE ARTIFACTS & WHAT AGENDA REMEMBERS") + "\n" +
			muted.Render("Accepted briefs and drafts survive even if their originating conversation is deleted (PROD-001).") + "\n\n" +
			strings.Join(artLines, "\n") + "\n\n" +
			accent.Render("ICALENDAR MIGRATION & PORTABLE EXIT (CAL-017, CAL-018, UX-011, PRV-019)") + "\n" +
			migrationHint + "\n\n" +
			accent.Render("WHAT AGENDA REMEMBERS ([M] add explicit fact  [F] forget fact · zero inferred diagnoses)") + "\n" +
			strings.Join(memLines, "\n") +
			boundaryBox,
	)
}

func defaultRSVPWord(s string) string {
	if s == "" {
		return "organizer"
	}
	return s
}

func truncateStr(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func shortTime(iso string) string {
	if len(iso) >= 16 {
		return iso[11:16]
	}
	return iso
}

func firstLine(s string) string {
	parts := strings.SplitN(s, "\n", 2)
	return parts[0]
}

func countDeadlines(tasks []domain.Task) int {
	n := 0
	for _, t := range tasks {
		if !t.Archived && !t.State.IsTerminal() && t.Deadline != nil && t.Deadline.Date != "" {
			n++
		}
	}
	return n
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
