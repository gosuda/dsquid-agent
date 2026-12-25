import React, { useState } from 'react';
import { Tabs, Dialog, Switch } from '@ark-ui/react';
import {
  validateCaptureTitle,
  type TaskRecord,
  type TimeBlockRecord,
  type CalendarEventRecord,
  type GoalRecord,
  type ReplanProposalRecord,
  type InvolvementMode,
} from './lib/wire';

const INITIAL_TASKS: TaskRecord[] = [
  {
    id: '30000000-0000-4000-8000-000000000001',
    revision: 1,
    title: 'Review cognitive accessibility checklist for Plans list view',
    state: 'ready',
    next_action: 'Open keyboard tab-order notes and check 3 table rows',
    context: 'Deep craft',
    min_minutes: 25,
    max_minutes: 45,
    deadline: { kind: 'date', date: '2026-12-25' },
    archived: false,
  },
  {
    id: '30000000-0000-4000-8000-000000000002',
    revision: 0,
    title: 'Export iCalendar compatibility archive rehearsal',
    state: 'inbox',
    next_action: 'Run dry-run export preview and inspect fidelity report',
    context: 'Low friction',
    min_minutes: 15,
    max_minutes: 30,
    archived: false,
  },
];

const INITIAL_EVENTS: CalendarEventRecord[] = [
  {
    id: '40000000-0000-4000-8000-000000000001',
    revision: 0,
    calendar_id: 'cal-primary',
    title: 'Design pairing with Seongsu studio',
    start_at: '2026-12-25T14:00:00+09:00',
    end_at: '2026-12-25T15:00:00+09:00',
    zone: 'Asia/Seoul',
    location: 'Online · Audio-only option agreed',
    private_prep_notes: 'Camera optional; 15m quiet transition before and 30m decompression after',
    availability: 'busy',
    visibility: 'default',
    organizer_self: false,
    source: 'google_calendar',
    source_state: 'confirmed_by_provider',
    recurrence_scope: 'instance',
  },
];

const INITIAL_BLOCKS: TimeBlockRecord[] = [
  {
    id: '50000000-0000-4000-8000-000000000001',
    revision: 0,
    title: 'Accessibility checklist work block',
    role: 'work',
    start_at: '2026-12-25T10:00:00+09:00',
    end_at: '2026-12-25T11:00:00+09:00',
    zone: 'Asia/Seoul',
    flexible: true,
    pinned: false,
    protected: false,
    task_id: '30000000-0000-4000-8000-000000000001',
  },
  {
    id: '50000000-0000-4000-8000-000000000002',
    revision: 0,
    title: 'Prep & sensory transition before pairing',
    role: 'preparation',
    start_at: '2026-12-25T13:45:00+09:00',
    end_at: '2026-12-25T14:00:00+09:00',
    zone: 'Asia/Seoul',
    flexible: false,
    pinned: true,
    protected: false,
    linked_event_id: '40000000-0000-4000-8000-000000000001',
  },
  {
    id: '50000000-0000-4000-8000-000000000003',
    revision: 0,
    title: 'Protected post-meeting recovery & tea',
    role: 'recovery',
    start_at: '2026-12-25T15:00:00+09:00',
    end_at: '2026-12-25T15:30:00+09:00',
    zone: 'Asia/Seoul',
    flexible: false,
    pinned: false,
    protected: true,
    linked_event_id: '40000000-0000-4000-8000-000000000001',
  },
  {
    id: '50000000-0000-4000-8000-000000000004',
    revision: 0,
    title: 'iCalendar export rehearsal reservation',
    role: 'work',
    start_at: '2026-12-25T16:00:00+09:00',
    end_at: '2026-12-25T16:45:00+09:00',
    zone: 'Asia/Seoul',
    flexible: true,
    pinned: false,
    protected: false,
    task_id: '30000000-0000-4000-8000-000000000002',
  },
];

const INITIAL_GOALS: GoalRecord[] = [
  {
    id: '60000000-0000-4000-8000-000000000001',
    revision: 0,
    title: 'Replace daily calendar & task friction with calm local ownership',
    direction: 'Sustainable personal tooling',
    definition_of_enough: 'Everyday capture, transitions, and exits work smoothly without model dependence',
    state: 'active',
    review_date: '2027-01-15',
  },
];

const SAMPLE_ICS_INPUT = [
  'BEGIN:VCALENDAR',
  'VERSION:2.0',
  'BEGIN:VEVENT',
  'UID:co-design-2026@example.org',
  'SUMMARY:Quiet Sensory Co-Design Review',
  'DTSTART;TZID=Asia/Seoul:20261226T100000',
  'DTEND;TZID=Asia/Seoul:20261226T110000',
  'ATTENDEE:mailto:guest@example.org',
  'ATTACH:https://tracker.example.org/pixel.png',
  'BEGIN:VALARM',
  'ACTION:AUDIO',
  'TRIGGER:-PT10M',
  'END:VALARM',
  'END:VEVENT',
  'END:VCALENDAR',
].join('\n');

interface LocalImportPreview {
  title: string;
  uid: string;
  suppressed: string[];
  alreadyImported: boolean;
}

export function App(): React.JSX.Element {
  const [surface, setSurface] = useState<string>('today');
  const [themeMode, setThemeMode] = useState<'light' | 'dark'>('light');
  const [compactDensity, setCompactDensity] = useState<boolean>(false);
  const [plansView, setPlansView] = useState<'list' | 'day' | 'week' | 'month'>('list');

  const [tasks, setTasks] = useState<TaskRecord[]>(INITIAL_TASKS);
  const [events, setEvents] = useState<CalendarEventRecord[]>(INITIAL_EVENTS);
  const [blocks, setBlocks] = useState<TimeBlockRecord[]>(INITIAL_BLOCKS);
  const [goals, setGoals] = useState<GoalRecord[]>(INITIAL_GOALS);

  const [captureInput, setCaptureInput] = useState<string>('');
  const [captureError, setCaptureError] = useState<string>('');

  const [focusSession, setFocusSession] = useState<{
    active: boolean;
    paused: boolean;
    durationMin: number;
    fenced: boolean;
  }>({ active: false, paused: false, durationMin: 25, fenced: false });

  const [quietRestOpen, setQuietRestOpen] = useState<boolean>(false);
  const [quietScope, setQuietScope] = useState<'none' | 'focus' | 'all'>('none');
  const [phoneOfflinePending, setPhoneOfflinePending] = useState<boolean>(false);

  const [proposal, setProposal] = useState<ReplanProposalRecord | null>(null);

  const [involvement, setInvolvement] = useState<InvolvementMode>('hint');
  const [askInput, setAskInput] = useState<string>('');
  const [agentOutput, setAgentOutput] = useState<{
    mode: InvolvementMode;
    text: string;
    basis: string[];
  } | null>(null);

  // Q1 Migration: iCalendar (.ics) side-effect-free import preview, undoable batch, and sanitized Busy export (PROD-006, CAL-017, CAL-018, UX-011)
  const [icsRawText, setIcsRawText] = useState<string>(SAMPLE_ICS_INPUT);
  const [icsPreview, setIcsPreview] = useState<LocalImportPreview | null>(null);
  const [importedUIDs, setImportedUIDs] = useState<string[]>([]);
  const [lastImportEventId, setLastImportEventId] = useState<string | null>(null);
  const [exportPreviewText, setExportPreviewText] = useState<string>('');

  const [memories, setMemories] = useState<Array<{ id: string; statement: string; source: string }>>([
    {
      id: 'mem-1',
      statement: 'Keep 25–30m protected quiet decompression after external meetings',
      source: 'Explicit preference set by you',
    },
  ]);

  const [statusMessage, setStatusMessage] = useState<string>(
    'Accepted by owner · Manual core works offline without a model.',
  );

  function handleCaptureSubmit(e: React.FormEvent): void {
    e.preventDefault();
    const check = validateCaptureTitle(captureInput);
    if (!check.ok) {
      setCaptureError(check.reason);
      return;
    }
    setCaptureError('');
    const created: TaskRecord = {
      id: crypto.randomUUID(),
      revision: 0,
      title: captureInput,
      state: 'inbox',
      archived: false,
    };
    setTasks((prev) => [created, ...prev]);
    setCaptureInput('');
    setStatusMessage(`Saved verbatim [accepted_by_owner · rev 0]: "${created.title}"`);
  }

  function handleTaskStart(id: string): void {
    setTasks((prev) =>
      prev.map((t) => (t.id === id ? { ...t, state: 'active', revision: t.revision + 1 } : t)),
    );
    setStatusMessage('Task marked Active [accepted_by_owner · zero automatic timer or monitoring started].');
  }

  function handleTaskToggleDone(id: string): void {
    setTasks((prev) =>
      prev.map((t) => {
        if (t.id !== id) return t;
        const nextState = t.state === 'done' ? 'ready' : 'done';
        return { ...t, state: nextState, revision: t.revision + 1 };
      }),
    );
    setStatusMessage('Task state updated [accepted_by_owner].');
  }

  function handleRemoveWorkBlock(blockId: string): void {
    setBlocks((prev) => prev.filter((b) => b.id !== blockId));
    setStatusMessage('Removed work reservation block; the underlying task and its deadline remain intact.');
  }

  function handleDisruption(kind: 'make_today_smaller' | 'running_late' | 'something_changed'): void {
    const protectedTitles = blocks.filter((b) => b.protected || b.pinned).map((b) => b.title);
    const deltas: ReplanProposalRecord['deltas'] = [];
    const unplaced: string[] = [];
    let flexCount = 0;

    for (const b of blocks) {
      if (b.protected || b.role === 'recovery') {
        deltas.push({
          block_id: b.id,
          title: b.title,
          role: b.role,
          action: 'keep_protected',
          old_start_at: b.start_at,
          old_end_at: b.end_at,
          new_start_at: b.start_at,
          new_end_at: b.end_at,
          reason: 'Protected recovery break kept untouched',
          base_revision: b.revision,
        });
        continue;
      }
      if (b.pinned || !b.flexible) {
        deltas.push({
          block_id: b.id,
          title: b.title,
          role: b.role,
          action: 'keep_pinned',
          old_start_at: b.start_at,
          old_end_at: b.end_at,
          new_start_at: b.start_at,
          new_end_at: b.end_at,
          reason: 'Pinned preparation transition preserved',
          base_revision: b.revision,
        });
        continue;
      }
      flexCount += 1;
      if (kind === 'make_today_smaller' && flexCount > 1) {
        unplaced.push(b.title);
        deltas.push({
          block_id: b.id,
          title: b.title,
          role: b.role,
          action: 'defer_to_inbox',
          old_start_at: b.start_at,
          old_end_at: b.end_at,
          reason: 'Unscheduled to make today smaller; task stays safe in your list',
          base_revision: b.revision,
        });
      } else {
        deltas.push({
          block_id: b.id,
          title: b.title,
          role: b.role,
          action: 'shift',
          old_start_at: b.start_at,
          old_end_at: b.end_at,
          new_start_at: kind === 'running_late' ? '2026-12-25T10:20:00+09:00' : b.start_at,
          new_end_at: kind === 'make_today_smaller' ? '2026-12-25T10:30:00+09:00' : '2026-12-25T11:20:00+09:00',
          reason:
            kind === 'make_today_smaller'
              ? 'Trimmed to one calm 30m reservation'
              : 'Shifted +20m around fixed commitments',
          base_revision: b.revision,
        });
      }
    }

    setProposal({
      id: crypto.randomUUID(),
      disruption: kind,
      summary:
        kind === 'make_today_smaller'
          ? 'Reduced flexible load to one 30m block while keeping protected recovery and real deadlines visible.'
          : 'Adjusted flexible blocks without moving organizer-owned appointments or erasing recovery.',
      explanation_basis: [
        'External organizer commitments held fixed',
        `${protectedTitles.length} protected/pinned transition & recovery blocks preserved`,
        'Unallocated hours left calm and empty (never auto-filled)',
      ],
      deltas,
      protected_unchanged: protectedTitles,
      unplaced_tasks: unplaced,
      remaining_conflicts: [],
    });
    setSurface('plans');
    setStatusMessage(`Reviewable proposal ready (${kind}) — inspect scope in Plans before accepting.`);
  }

  function handleAcceptProposal(): void {
    if (!proposal) return;
    setBlocks((prev) => {
      const next: TimeBlockRecord[] = [];
      for (const b of prev) {
        const d = proposal.deltas.find((item) => item.block_id === b.id);
        if (!d) {
          next.push(b);
        } else if (d.action === 'shift') {
          next.push({
            ...b,
            start_at: d.new_start_at ?? b.start_at,
            end_at: d.new_end_at ?? b.end_at,
            revision: b.revision + 1,
          });
        } else if (d.action !== 'defer_to_inbox') {
          next.push(b);
        }
      }
      return next;
    });
    setProposal(null);
    setStatusMessage('Accepted schedule delta [accepted_by_owner · tasks and recovery blocks intact].');
  }

  function handleUnconditionalStop(): void {
    setQuietRestOpen(false);
    setFocusSession({ active: false, paused: false, durationMin: 25, fenced: true });
    setStatusMessage(
      'Stopped locally immediately [suppression fence committed · zero task or calendar mutations].',
    );
  }

  function handleAskSubmit(e: React.FormEvent): void {
    e.preventDefault();
    const q = askInput.trim();
    if (!q) return;
    let text = '';
    if (involvement === 'hint') {
      text = `Hint for "${q}": Focus only on the smallest concrete starting edge—write a single bullet naming what "enough" looks like before drafting prose.`;
    } else if (involvement === 'critique') {
      text = `Critique for "${q}": Clear intent. Check that deadlines stay separate from work blocks and that recovery time remains protected.`;
    } else if (involvement === 'guided_practice') {
      text = `Optional Guided Step for "${q}" (switch to Finished Draft anytime without penalty): Try stating the first 10-minute action in your own words.`;
    } else {
      text = `Editable Draft — ${q}\n\n1. Context & Goal: Complete with low sensory friction.\n2. Concrete Next Action: Open the workspace section and review the first 3 items.\n3. Exit & Continuity: Accepted drafts stay in Library even if you delete this conversation.`;
    }
    setAgentOutput({
      mode: involvement,
      text,
      basis: [
        'Literal prompt only (no hidden @file or screen capture)',
        'Restricted Dalgona agentPolicyV1 (0 executable tools)',
        'Private support & reflection notes excluded by default (PRV-005)',
      ],
    });
    setStatusMessage(`Generated ${involvement} response [0 execution authority enlarged].`);
  }

  function handlePreviewICS(): void {
    const uidMatch = /^UID:(.+)$/im.exec(icsRawText);
    const sumMatch = /^SUMMARY:(.+)$/im.exec(icsRawText);
    const uid = uidMatch?.[1]?.trim() ?? 'missing-uid';
    const title = sumMatch?.[1]?.trim() ?? 'Untitled Imported Event';
    const suppressed: string[] = [];
    if (/BEGIN:VALARM/i.test(icsRawText)) {
      suppressed.push('Inherited VALARM suppressed (not activated)');
    }
    if (/^(ATTENDEE|ORGANIZER)/im.test(icsRawText)) {
      suppressed.push('Outgoing attendee invitations suppressed');
    }
    if (/^ATTACH:/im.test(icsRawText)) {
      suppressed.push('Remote ATTACH fetch blocked');
    }
    setIcsPreview({
      uid,
      title,
      suppressed,
      alreadyImported: importedUIDs.includes(uid),
    });
    setStatusMessage('Generated side-effect-free iCalendar import preview (CAL-017).');
  }

  function handleCommitICSImport(): void {
    if (!icsPreview || icsPreview.alreadyImported) return;
    const newId = crypto.randomUUID();
    setEvents((prev) => [
      ...prev,
      {
        id: newId,
        revision: 0,
        calendar_id: 'cal-imported',
        title: icsPreview.title,
        start_at: '2026-12-26T10:00:00+09:00',
        end_at: '2026-12-26T11:00:00+09:00',
        zone: 'Asia/Seoul',
        availability: 'busy',
        visibility: 'default',
        organizer_self: true,
        source: 'native',
        source_state: 'native_confirmed',
        recurrence_scope: 'single',
      },
    ]);
    setImportedUIDs((prev) => [...prev, icsPreview.uid]);
    setLastImportEventId(newId);
    setIcsPreview(null);
    setStatusMessage(`Committed local iCalendar import "${icsPreview.title}" (0 invitations sent; undoable before publication).`);
  }

  function handleUndoICSImport(): void {
    if (!lastImportEventId) return;
    setEvents((prev) => prev.filter((e) => e.id !== lastImportEventId));
    setLastImportEventId(null);
    setImportedUIDs([]);
    setStatusMessage('Undid local import batch cleanly before external publication (DOM-013, CAL-017).');
  }

  function handlePreviewBusyExport(): void {
    // UX-011, PRV-006, CAL-018: Outgoing Busy share strips private prep notes & recovery annotations!
    const lines = [
      'BEGIN:VCALENDAR',
      'VERSION:2.0',
      'PRODID:-//Gosuda//Agenda Personal Assistant//EN',
    ];
    let strippedPrivateCount = 0;
    for (const ev of events) {
      if (ev.private_prep_notes) strippedPrivateCount += 1;
      lines.push(
        'BEGIN:VEVENT',
        `UID:${ev.id}@agenda.local`,
        'SUMMARY:Busy',
        `DTSTART:${ev.start_at}`,
        `DTEND:${ev.end_at}`,
        'END:VEVENT',
      );
    }
    lines.push('END:VCALENDAR');
    const protectedExcluded = blocks.filter((b) => b.protected || b.role === 'recovery').length;
    setExportPreviewText(
      `${lines.join('\n')}\n\n--- Fidelity & Privacy Report (CAL-018, UX-011) ---\n` +
        `• Private preparation notes excluded: ${strippedPrivateCount}\n` +
        `• Protected recovery blocks kept private: ${protectedExcluded}\n` +
        `• Live credentials & queued outbox writes excluded: true (PRV-019)`,
    );
    setStatusMessage('Previewed sanitized Busy iCalendar export & fidelity report (zero private notes disclosed).');
  }

  return (
    <div data-theme={themeMode} className="ag-root">
      <a href="#main-workspace" className="ag-skip-link">
        Skip to main workspace
      </a>

      <div className="ag-shell" data-density={compactDensity ? 'compact' : 'spacious'}>
        {/* Top Bar with Invariant 4-Surface Navigation (UX-001) */}
        <header className="ag-topbar">
          <div className="ag-brand">
            <span className="ag-brand-mark">Agenda</span>
            <span className="ag-brand-sub">Human-first personal assistant</span>
          </div>

          <Tabs.Root value={surface} onValueChange={(details) => setSurface(details.value)}>
            <Tabs.List className="ag-tablist" aria-label="Primary navigation">
              <Tabs.Trigger value="today" className="ag-tab">
                Today
              </Tabs.Trigger>
              <Tabs.Trigger value="conversations" className="ag-tab">
                Conversations
              </Tabs.Trigger>
              <Tabs.Trigger value="plans" className="ag-tab">
                Plans
              </Tabs.Trigger>
              <Tabs.Trigger value="library" className="ag-tab">
                Library
              </Tabs.Trigger>
            </Tabs.List>
          </Tabs.Root>

          <div className="ag-controls-row" role="group" aria-label="Immediate focus, quiet, and stop controls">
            <button
              type="button"
              className="ag-btn ag-btn-primary"
              onClick={() =>
                setFocusSession((prev) =>
                  !prev.active
                    ? { active: true, paused: false, durationMin: 25, fenced: false }
                    : { ...prev, paused: !prev.paused },
                )
              }
            >
              {!focusSession.active
                ? 'Mindful (25m)'
                : focusSession.paused
                  ? 'Resume Mindful'
                  : 'Pause Mindful'}
            </button>

            <Dialog.Root open={quietRestOpen} onOpenChange={(d) => setQuietRestOpen(d.open)}>
              <Dialog.Trigger className="ag-btn">Quiet Rest</Dialog.Trigger>
              <Dialog.Backdrop />
              <Dialog.Positioner>
                <Dialog.Content className="ag-card" aria-label="Voluntary Quiet Rest">
                  <Dialog.Title>Quiet Rest (Zero Exercises Required)</Dialog.Title>
                  <Dialog.Description className="ag-muted">
                    Nothing is measured or expected here. No breath counting, no audio, and no timers.
                    Your work and schedule remain untouched.
                  </Dialog.Description>
                  <div className="ag-controls-row" style={{ marginTop: 16 }}>
                    <Dialog.CloseTrigger className="ag-btn ag-btn-primary">
                      Return to Workspace
                    </Dialog.CloseTrigger>
                    <button type="button" className="ag-btn ag-btn-stop" onClick={handleUnconditionalStop}>
                      Stop All Cues
                    </button>
                  </div>
                </Dialog.Content>
              </Dialog.Positioner>
            </Dialog.Root>

            <button
              type="button"
              className="ag-btn"
              onClick={() =>
                setQuietScope((s) => (s === 'none' ? 'focus' : s === 'focus' ? 'all' : 'none'))
              }
              title="Quiet focus prompts and Quiet all reminders are kept distinct (UX-009)"
            >
              {quietScope === 'none'
                ? 'Quiet: Off'
                : quietScope === 'focus'
                  ? 'Quiet: Focus Prompts (45m)'
                  : 'Quiet: All Reminders (45m)'}
            </button>

            <button type="button" className="ag-btn ag-btn-stop" onClick={handleUnconditionalStop}>
              Stop
            </button>

            <Switch.Root
              checked={themeMode === 'dark'}
              onCheckedChange={(d) => setThemeMode(d.checked ? 'dark' : 'light')}
              className="ag-btn"
            >
              <Switch.HiddenInput />
              <Switch.Control />
              <Switch.Label>{themeMode === 'dark' ? 'Dark Theme' : 'Warm Light'}</Switch.Label>
            </Switch.Root>

            <button
              type="button"
              className="ag-btn"
              onClick={() => setCompactDensity((d) => !d)}
              aria-pressed={compactDensity}
            >
              {compactDensity ? 'Density: Compact' : 'Density: Spacious'}
            </button>
          </div>
        </header>

        {/* Direct Verbatim Capture + Zero-Explanation Disruption Controls (UX-003, UX-006) */}
        <section className="ag-card" aria-label="Direct capture and day adjustments">
          <form onSubmit={handleCaptureSubmit} className="ag-capture-form">
            <label htmlFor="direct-capture-input" style={{ fontWeight: 600 }}>
              Direct Capture
            </label>
            <input
              id="direct-capture-input"
              className="ag-input"
              type="text"
              value={captureInput}
              onChange={(e) => setCaptureInput(e.target.value)}
              placeholder="Save a thought or task verbatim — no project, estimate, or date required…"
            />
            <button type="submit" className="ag-btn ag-btn-primary">
              Save Capture
            </button>
          </form>
          {captureError && (
            <p role="alert" style={{ color: 'var(--ag-danger)', marginTop: 8, marginBottom: 0 }}>
              {captureError}
            </p>
          )}

          <div className="ag-controls-row" style={{ marginTop: 16 }}>
            <span className="ag-muted">When plans shift (no explanation required):</span>
            <button
              type="button"
              className="ag-btn ag-btn-warm"
              onClick={() => handleDisruption('make_today_smaller')}
            >
              Make today smaller
            </button>
            <button
              type="button"
              className="ag-btn"
              onClick={() => handleDisruption('running_late')}
            >
              I&apos;m running late
            </button>
            <button
              type="button"
              className="ag-btn"
              onClick={() => handleDisruption('something_changed')}
            >
              Something changed
            </button>
          </div>
        </section>

        {/* Main Workspace Surface */}
        <main id="main-workspace">
          {surface === 'today' && (
            <div className="ag-grid-two">
              <section className="ag-card" aria-labelledby="today-tasks-heading">
                <h2 id="today-tasks-heading">Chosen Next Action &amp; Capture Inbox</h2>
                <p className="ag-muted">
                  Starting a task exposes its concrete step without starting a timer or tracking.
                </p>
                <ul className="ag-list">
                  {tasks.map((tk) => (
                    <li key={tk.id} className="ag-list-item">
                      <div>
                        <div style={{ display: 'flex', gap: 8, alignItems: 'center', flexWrap: 'wrap' }}>
                          <span className="ag-badge">{tk.state.toUpperCase()}</span>
                          <strong>{tk.title}</strong>
                          {tk.deadline?.date && (
                            <span className="ag-badge ag-badge-caution">
                              Deadline: {tk.deadline.date}
                            </span>
                          )}
                        </div>
                        {tk.next_action && (
                          <div className="ag-muted" style={{ marginTop: 6 }}>
                            Next concrete step: {tk.next_action}
                          </div>
                        )}
                      </div>
                      <div className="ag-controls-row">
                        {tk.state !== 'active' && tk.state !== 'done' && (
                          <button
                            type="button"
                            className="ag-btn"
                            onClick={() => handleTaskStart(tk.id)}
                          >
                            Start
                          </button>
                        )}
                        <button
                          type="button"
                          className="ag-btn ag-btn-primary"
                          onClick={() => handleTaskToggleDone(tk.id)}
                        >
                          {tk.state === 'done' ? 'Restore' : 'Complete'}
                        </button>
                      </div>
                    </li>
                  ))}
                </ul>
              </section>

              <section className="ag-card" aria-labelledby="today-schedule-heading">
                <h2 id="today-schedule-heading">Genuine Commitments, Prep &amp; Recovery</h2>
                <p className="ag-muted">
                  Open unallocated hours stay calm—never framed as unscheduled debt.
                </p>
                <ul className="ag-list">
                  {events.map((ev) => (
                    <li key={ev.id} className="ag-list-item">
                      <div>
                        <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap' }}>
                          <span className="ag-badge">Appointment · {ev.source}</span>
                          <span className="ag-badge">{ev.source_state}</span>
                        </div>
                        <div style={{ marginTop: 6, fontWeight: 600 }}>
                          {ev.start_at.slice(11, 16)}–{ev.end_at.slice(11, 16)} · {ev.title}
                        </div>
                        {ev.private_prep_notes && (
                          <div className="ag-muted" style={{ marginTop: 4 }}>
                            Private note (never shared externally): {ev.private_prep_notes}
                          </div>
                        )}
                      </div>
                    </li>
                  ))}

                  {blocks.map((blk) => (
                    <li key={blk.id} className="ag-list-item">
                      <div>
                        <span
                          className={`ag-badge ${blk.protected ? 'ag-badge-protected' : ''}`}
                        >
                          {blk.role.toUpperCase()} {blk.protected ? '· Protected' : blk.pinned ? '· Pinned' : '· Flexible'}
                        </span>
                        <div style={{ marginTop: 6, fontWeight: 600 }}>
                          {blk.start_at.slice(11, 16)}–{blk.end_at.slice(11, 16)} · {blk.title}
                        </div>
                      </div>
                      {blk.role === 'work' && (
                        <button
                          type="button"
                          className="ag-btn"
                          onClick={() => handleRemoveWorkBlock(blk.id)}
                        >
                          Unschedule Block
                        </button>
                      )}
                    </li>
                  ))}
                </ul>
              </section>
            </div>
          )}

          {surface === 'conversations' && (
            <section className="ag-card" aria-labelledby="conv-heading">
              <h2 id="conv-heading">Conversations · Voluntary Assistance &amp; Requested Involvement</h2>
              <p className="ag-muted">
                Choose the exact depth of assistance (PROD-018). Switching roles never triggers a quiz or competence label.
              </p>

              <div className="ag-controls-row" style={{ margin: '16px 0' }} role="radiogroup" aria-label="Requested involvement">
                {(
                  [
                    ['hint', 'Hint Only'],
                    ['critique', 'Critique'],
                    ['guided_practice', 'Guided Practice'],
                    ['finished_artifact', 'Finished Draft'],
                  ] as const
                ).map(([modeKey, label]) => (
                  <button
                    key={modeKey}
                    type="button"
                    className={`ag-btn ${involvement === modeKey ? 'ag-btn-primary' : ''}`}
                    aria-pressed={involvement === modeKey}
                    onClick={() => setInvolvement(modeKey)}
                  >
                    {label}
                  </button>
                ))}
              </div>

              <form onSubmit={handleAskSubmit} className="ag-capture-form">
                <label htmlFor="ask-agenda-input" style={{ fontWeight: 600 }}>
                  Ask Agenda
                </label>
                <input
                  id="ask-agenda-input"
                  className="ag-input"
                  type="text"
                  value={askInput}
                  onChange={(e) => setAskInput(e.target.value)}
                  placeholder="Request a hint, critique, practice prompt, or finished draft…"
                />
                <button type="submit" className="ag-btn ag-btn-primary">
                  Run Bounded Turn
                </button>
              </form>

              {agentOutput && (
                <div className="ag-list-item" style={{ marginTop: 20, flexDirection: 'column', alignItems: 'flex-start' }}>
                  <span className="ag-badge ag-badge-protected">
                    Honored Involvement: {agentOutput.mode} · 0 execution grants added
                  </span>
                  <pre style={{ whiteSpace: 'pre-wrap', fontFamily: 'inherit', margin: 0 }}>
                    {agentOutput.text}
                  </pre>
                  <div className="ag-muted">
                    <strong>Checkable basis:</strong> {agentOutput.basis.join(' · ')}
                  </div>
                </div>
              )}
            </section>
          )}

          {surface === 'plans' && (
            <section className="ag-card" aria-labelledby="plans-heading">
              <div style={{ display: 'flex', justifyContent: 'space-between', flexWrap: 'wrap', gap: 12 }}>
                <div>
                  <h2 id="plans-heading">Plans · Schedule, Tasks, Goals &amp; Routines</h2>
                  <p className="ag-muted">
                    List view supports every scheduling and recurrence-scope edit with keyboard alone—no dragging required (UX-002).
                  </p>
                </div>
                <div className="ag-controls-row" role="group" aria-label="Schedule view mode">
                  {(['list', 'day', 'week', 'month'] as const).map((vMode) => (
                    <button
                      key={vMode}
                      type="button"
                      className={`ag-btn ${plansView === vMode ? 'ag-btn-primary' : ''}`}
                      onClick={() => setPlansView(vMode)}
                    >
                      {vMode.toUpperCase()}
                    </button>
                  ))}
                </div>
              </div>

              {proposal && (
                <div
                  className="ag-list-item"
                  style={{ marginTop: 16, borderColor: 'var(--ag-accent)', flexDirection: 'column', alignItems: 'flex-start' }}
                >
                  <span className="ag-badge ag-badge-caution">
                    Reviewable Replan Delta · {proposal.disruption}
                  </span>
                  <p style={{ margin: 0, fontWeight: 600 }}>{proposal.summary}</p>
                  <ul style={{ margin: 0, paddingLeft: 20 }}>
                    {proposal.deltas.map((d) => (
                      <li key={d.block_id}>
                        <strong>[{d.action}]</strong> {d.title} — {d.reason}
                      </li>
                    ))}
                  </ul>
                  <div className="ag-controls-row">
                    <button type="button" className="ag-btn ag-btn-primary" onClick={handleAcceptProposal}>
                      Accept Proposed Changes
                    </button>
                    <button type="button" className="ag-btn" onClick={() => setProposal(null)}>
                      Keep Current Plan
                    </button>
                  </div>
                </div>
              )}

              <table className="ag-table" aria-label={`Schedule ${plansView} view`}>
                <thead>
                  <tr>
                    <th>Kind</th>
                    <th>Time (Asia/Seoul)</th>
                    <th>Title</th>
                    <th>Authority / Scope</th>
                  </tr>
                </thead>
                <tbody>
                  {events.map((ev) => (
                    <tr key={ev.id}>
                      <td>Appointment</td>
                      <td>
                        {ev.start_at.slice(11, 16)}–{ev.end_at.slice(11, 16)}
                      </td>
                      <td>{ev.title}</td>
                      <td>
                        <label>
                          Scope:{' '}
                          <select
                            aria-label={`Recurrence scope for ${ev.title}`}
                            value={ev.recurrence_scope ?? 'instance'}
                            onChange={(e) => {
                              const nextScope = e.target.value as 'single' | 'instance' | 'following' | 'series';
                              setEvents((prev) =>
                                prev.map((item) =>
                                  item.id === ev.id ? { ...item, recurrence_scope: nextScope } : item,
                                ),
                              );
                              setStatusMessage(`Explicit recurrence edit scope set to "${nextScope}" before commitment (CAL-005).`);
                            }}
                          >
                            <option value="single">Single event</option>
                            <option value="instance">This instance only</option>
                            <option value="following">This and following</option>
                            <option value="series">Entire series</option>
                          </select>
                        </label>
                      </td>
                    </tr>
                  ))}
                  {blocks.map((b) => (
                    <tr key={b.id}>
                      <td>Time Block ({b.role})</td>
                      <td>
                        {b.start_at.slice(11, 16)}–{b.end_at.slice(11, 16)}
                      </td>
                      <td>{b.title}</td>
                      <td>{b.protected ? 'Protected recovery' : b.pinned ? 'Pinned buffer' : 'Owned flexible'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>

              <h3 style={{ marginTop: 24 }}>Goals &amp; Definition of Enough</h3>
              <ul className="ag-list">
                {goals.map((g) => (
                  <li key={g.id} className="ag-list-item">
                    <div>
                      <span className="ag-badge">{g.state}</span> <strong>{g.title}</strong>
                      <div className="ag-muted">
                        Enough: {g.definition_of_enough} · Review date (not a deadline): {g.review_date}
                      </div>
                    </div>
                    <button
                      type="button"
                      className="ag-btn"
                      onClick={() =>
                        setGoals((prev) =>
                          prev.map((item) =>
                            item.id === g.id
                              ? { ...item, state: item.state === 'retired' ? 'active' : 'retired' }
                              : item,
                          ),
                        )
                      }
                    >
                      {g.state === 'retired' ? 'Reactivate Goal' : 'Retire Goal (No Penalty)'}
                    </button>
                  </li>
                ))}
              </ul>
            </section>
          )}

          {surface === 'library' && (
            <div className="ag-grid-two">
              <section className="ag-card" aria-labelledby="lib-artifacts-heading">
                <h2 id="lib-artifacts-heading">Accepted Notes, iCalendar Migration &amp; Portable Exit</h2>
                <p className="ag-muted">
                  Import previews suppress invitations, inherited alarms, and remote attachments (CAL-017). Outgoing Busy shares strip private prep notes (UX-011).
                </p>

                <label htmlFor="ics-import-textarea" style={{ fontWeight: 600, display: 'block', marginTop: 12 }}>
                  iCalendar (.ics) Import Preview
                </label>
                <textarea
                  id="ics-import-textarea"
                  className="ag-input"
                  rows={5}
                  style={{ width: '100%', marginTop: 6 }}
                  value={icsRawText}
                  onChange={(e) => setIcsRawText(e.target.value)}
                />

                <div className="ag-controls-row" style={{ marginTop: 10 }}>
                  <button type="button" className="ag-btn" onClick={handlePreviewICS}>
                    Preview .ics Import
                  </button>
                  {icsPreview && !icsPreview.alreadyImported && (
                    <button type="button" className="ag-btn ag-btn-primary" onClick={handleCommitICSImport}>
                      Commit Local Import
                    </button>
                  )}
                  {lastImportEventId && (
                    <button type="button" className="ag-btn" onClick={handleUndoICSImport}>
                      Undo Import Batch
                    </button>
                  )}
                  <button type="button" className="ag-btn" onClick={handlePreviewBusyExport}>
                    Preview Sanitized Busy Export
                  </button>
                </div>

                {icsPreview && (
                  <div className="ag-list-item" style={{ marginTop: 12, flexDirection: 'column', alignItems: 'flex-start' }}>
                    <strong>
                      {icsPreview.alreadyImported ? '[Duplicate — Safe No-Op]' : '[Mapped]'}{' '}
                      {icsPreview.title} ({icsPreview.uid})
                    </strong>
                    <div className="ag-muted">
                      Suppressed side effects: {icsPreview.suppressed.join(' · ') || 'None'}
                    </div>
                  </div>
                )}

                {exportPreviewText && (
                  <pre
                    aria-label="Sanitized export preview"
                    className="ag-list-item"
                    style={{ marginTop: 12, whiteSpace: 'pre-wrap', fontSize: '0.82rem' }}
                  >
                    {exportPreviewText}
                  </pre>
                )}
              </section>

              <section className="ag-card" aria-labelledby="lib-memory-heading">
                <h2 id="lib-memory-heading">What Agenda Remembers</h2>
                <p className="ag-muted">
                  Only explicitly supplied or accepted facts live here—never inferred diagnoses or motivation scores (PRV-002).
                </p>
                <ul className="ag-list">
                  {memories.map((m) => (
                    <li key={m.id} className="ag-list-item">
                      <div>
                        <strong>{m.statement}</strong>
                        <div className="ag-muted">{m.source}</div>
                      </div>
                      <button
                        type="button"
                        className="ag-btn"
                        onClick={() => {
                          setMemories((prev) => prev.filter((x) => x.id !== m.id));
                          setStatusMessage('Forgot remembered fact and excluded it from future model projections (PRV-003).');
                        }}
                      >
                        Forget Fact
                      </button>
                    </li>
                  ))}
                </ul>

                <div style={{ marginTop: 20 }}>
                  <button
                    type="button"
                    className="ag-btn"
                    onClick={() => setPhoneOfflinePending((p) => !p)}
                  >
                    {phoneOfflinePending
                      ? 'Paired Android Status: Pending Remote Ack (Honest Offline State)'
                      : 'Simulate Offline Paired Phone Quiet Request'}
                  </button>
                </div>
              </section>
            </div>
          )}
        </main>

        {/* Honest Boundary & Acknowledgement Footer (DOM-011, UX-009, UX-015) */}
        <footer className="ag-status-bar" aria-live="polite">
          <span>
            <strong>Status:</strong> {statusMessage}
          </span>
          <span>
            {focusSession.active
              ? `Mindful: ${focusSession.paused ? 'Paused' : 'Running'} (${focusSession.durationMin}m · Device-Owned)`
              : focusSession.fenced
                ? 'Mindful: Stopped (Local Suppression Fence Active)'
                : 'Mindful: Voluntary Idle'}
            {phoneOfflinePending ? ' · Paired Phone: Pending Acknowledgement' : ''}
          </span>
        </footer>
      </div>
    </div>
  );
}

export default App;
