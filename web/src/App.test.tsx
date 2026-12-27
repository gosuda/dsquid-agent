import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import '@testing-library/jest-dom/vitest';
import { App, buildLocalTimeline, shiftRfc3339PreservingOffset } from './App';
import { validateLocalHostBaseUrl } from './lib/client';
import {
  CommandEnvelopeSchema,
  validateCaptureTitle,
  validatePublicResearchUrl,
  type ReplanProposalRecord,
} from './lib/wire';
import * as v from 'valibot';

afterEach(() => {
  vi.restoreAllMocks();
});

describe('Agenda Web Neurodivergent Ergonomics & Wire Contracts', () => {
  it('keeps the 4 invariant destinations (Today, Conversations, Plans, Library) across density changes and keyboard arrow navigation (UX-001, UX-A01)', () => {
    render(<App />);
    const todayTab = screen.getByRole('tab', { name: 'Today' });
    expect(todayTab).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: 'Conversations' })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: 'Plans' })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: 'Library' })).toBeInTheDocument();

    fireEvent.keyDown(todayTab, { key: 'ArrowRight' });
    expect(screen.getByRole('tab', { name: 'Conversations' })).toHaveAttribute('aria-selected', 'true');

    fireEvent.click(screen.getByRole('button', { name: /Density:/i }));
    expect(screen.getByRole('tab', { name: 'Today' })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: 'Library' })).toBeInTheDocument();
  });

  it('rejects Unicode White_Space-only titles while preserving recoverable input and accepting Korean text (DOM-003, UX-015)', () => {
    expect(validateCaptureTitle(' \t\u3000 ').ok).toBe(false);
    expect(validateCaptureTitle('회의 준비').ok).toBe(true);
  });

  it('starts a task without implicitly starting a Mindful focus timer, supports Pause & Ground, and protects recovery blocks on Make today smaller (PROD-010, PROD-013, MND-014)', () => {
    render(<App />);
    expect(screen.getByText(/Mindful: Voluntary Idle/i)).toBeInTheDocument();

    const startButtons = screen.getAllByRole('button', { name: 'Start' });
    fireEvent.click(startButtons[0]!);
    expect(screen.getByText(/Mindful: Voluntary Idle/i)).toBeInTheDocument();

    // Voluntary Mindful start opens explicit "Why now" check-in; Pause & Ground pauses focus first
    fireEvent.click(screen.getByRole('button', { name: 'Mindful (25m)' }));
    expect(screen.getByText(/Why now:/i)).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole('button', { name: /Pause & Ground/i })[0]!);
    expect(screen.getByRole('dialog', { name: /Quiet Rest/i })).toBeInTheDocument();
    expect(screen.getByText(/Mindful: Paused/i)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /Return to Workspace/i }));

    fireEvent.click(screen.getByRole('button', { name: /Make today smaller/i }));
    expect(screen.getByText(/Reviewable Replan Delta/i)).toBeInTheDocument();
    expect(screen.getByText(/Protected recovery break kept untouched/i)).toBeInTheDocument();
  });

  it('saves a concrete resumption checkpoint breadcrumb in Today before stepping away (PROD-009, UX-004)', () => {
    render(<App />);
    const cpInput = screen.getByPlaceholderText(/Leave one concrete next step/i);
    fireEvent.change(cpInput, { target: { value: 'Reopen row 3 of compatibility table' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save Checkpoint' }));
    expect(screen.getByText(/Reopen row 3 of compatibility table/i)).toBeInTheDocument();
  });

  it('enforces loopback-only custom host base URLs, clears stale initial checkpoints on empty snapshot, and routes capture/disruption/research through Go host (ARC-010, API-002, PROD-010, PROD-014)', async () => {
    expect(validateLocalHostBaseUrl('').ok).toBe(true);
    expect(validateLocalHostBaseUrl('http://127.0.0.1:8480').ok).toBe(true);
    expect(validateLocalHostBaseUrl('http://localhost:8480').ok).toBe(true);
    expect(validateLocalHostBaseUrl('https://remote.example.com:8480').ok).toBe(false);

    const dispatchedOperations: string[] = [];
    let researchHitCount = 0;
    let hostProposal: ReplanProposalRecord | undefined;
    let hostTasks = [
      {
        id: '30000000-0000-4000-8000-000000000077',
        revision: 0,
        title: 'Live Encrypted Host Task',
        state: 'ready',
        archived: false,
      },
    ];

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const headers = new Headers(init?.headers);
      expect(headers.get('Authorization')).toBe('Bearer test-owner-token-256');
      expect(url.startsWith('http://127.0.0.1:8480/api/v1/')).toBe(true);

      if (url.endsWith('/api/v1/snapshot')) {
        return new Response(
          JSON.stringify({
            owner_epoch: 2,
            erasure_generation: 3,
            tasks: hostTasks,
            goals: [],
            events: [],
            blocks: [],
            checkpoints: [],
            artifacts: [],
            memories: [],
            latest_proposal: hostProposal,
            ai_status: 'Manual Core Active',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (url.endsWith('/api/v1/commands')) {
        const body = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
        expect(v.safeParse(CommandEnvelopeSchema, body).success).toBe(true);
        const op = String(body.operation ?? '');
        dispatchedOperations.push(op);

        if (op === 'task.create') {
          const payload = body.payload as { title?: string };
          hostTasks = [
            {
              id: (body.target as { id: string }).id,
              revision: 0,
              title: payload.title ?? 'Captured',
              state: 'inbox',
              archived: false,
            },
            ...hostTasks,
          ];
        } else if (op === 'plan.disrupt') {
          hostProposal = {
            id: (body.target as { id: string }).id,
            disruption: 'make_today_smaller',
            summary: 'Live host smaller-day proposal preserving recovery',
            explanation_basis: ['Protected recovery untouched'],
            deltas: [],
            protected_unchanged: ['Protected recovery'],
            unplaced_tasks: [],
            remaining_conflicts: [],
          };
        } else if (op === 'plan.accept') {
          hostProposal = undefined;
        }

        return new Response(
          JSON.stringify({
            schema_version: '1',
            command_id: body.command_id,
            outcome: 'committed',
            committed_revision: 0,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (url.endsWith('/api/v1/research')) {
        researchHitCount += 1;
        return new Response(
          JSON.stringify({
            id: '80000000-0000-4000-8000-000000000088',
            revision: 0,
            kind: 'brief',
            title: 'Live Go Broker Brief',
            body: 'Synthesized by Go G1 ResearchBroker with injection neutralized',
            citations: [{ id: 'web-src-1', title: 'W3C', uri: 'https://www.w3.org/TR/WCAG22/' }],
            unresolved_questions: [],
            source_changed: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      return new Response('{}', { status: 404 });
    });

    render(<App />);
    expect(screen.getByText(/Verified Day and Week keyboard focus rings/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Host: Offline Core/i }));
    const baseUrlInput = screen.getByLabelText(/Local Host Base URL/i);
    fireEvent.change(baseUrlInput, { target: { value: 'http://127.0.0.1:8480' } });
    const tokenInput = screen.getByLabelText(/Local Owner Bearer Token/i);
    fireEvent.change(tokenInput, { target: { value: 'test-owner-token-256' } });
    fireEvent.click(screen.getByRole('button', { name: /Connect & Hydrate Snapshot/i }));

    await waitFor(() => {
      expect(screen.getByText('Live Encrypted Host Task')).toBeInTheDocument();
    });
    expect(screen.getByRole('button', { name: /Host: Live Encrypted Store/i })).toBeInTheDocument();
    // Stale offline INITIAL_CHECKPOINTS must be cleared when host returns checkpoints: []
    expect(screen.queryByText(/Verified Day and Week keyboard focus rings/i)).not.toBeInTheDocument();

    const captureBox = screen.getByRole('textbox', { name: /^Direct Capture$/i });
    fireEvent.change(captureBox, { target: { value: 'Full-stack Valibot Command' } });
    fireEvent.click(screen.getByRole('button', { name: /Save Capture/i }));

    await waitFor(() => {
      expect(screen.getByText('Full-stack Valibot Command')).toBeInTheDocument();
    });

    // Trigger live plan.disrupt + plan.accept against Go host
    fireEvent.click(screen.getByRole('button', { name: /Make today smaller/i }));
    await waitFor(() => {
      expect(screen.getByText('Live host smaller-day proposal preserving recovery')).toBeInTheDocument();
    });
    fireEvent.click(screen.getByRole('button', { name: /Accept Proposed Changes/i }));
    await waitFor(() => {
      expect(screen.queryByText('Live host smaller-day proposal preserving recovery')).not.toBeInTheDocument();
    });

    // Trigger live /api/v1/research against Go host
    fireEvent.click(screen.getByRole('tab', { name: 'Conversations' }));
    fireEvent.click(screen.getByRole('button', { name: /Synthesize Grounded Brief/i }));
    await waitFor(() => {
      expect(screen.getByText('Live Go Broker Brief')).toBeInTheDocument();
    });

    expect(dispatchedOperations).toEqual(['task.create', 'plan.disrupt', 'plan.accept']);
    expect(researchHitCount).toBe(1);
  }, 15000);

  it('moves focus into WAI-ARIA dialogs on open, closes via window Escape, and restores focus to the trigger button (UX-014)', () => {
    render(<App />);
    const quietTrigger = screen.getByRole('button', { name: 'Quiet Rest' });
    quietTrigger.focus();
    fireEvent.click(quietTrigger);

    const returnBtn = screen.getByRole('button', { name: /Return to Workspace/i });
    expect(document.activeElement).toBe(returnBtn);

    fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.queryByRole('dialog', { name: /Quiet Rest/i })).not.toBeInTheDocument();
    expect(document.activeElement).toBe(quietTrigger);
  });

  it('previews side-effect-free iCalendar imports and strips private prep notes from sanitized Busy exports (CAL-017, UX-011)', () => {
    render(<App />);
    fireEvent.click(screen.getByRole('tab', { name: 'Library' }));
    fireEvent.click(screen.getByRole('button', { name: /Preview \.ics Import/i }));
    expect(screen.getByText(/Inherited VALARM suppressed/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Preview Sanitized Busy Export/i }));
    const exportBox = screen.getByLabelText('Sanitized export preview');
    expect(exportBox.textContent).toContain('SUMMARY:Busy');
    expect(exportBox.textContent).not.toContain('Camera optional');
  });

  it('blocks SSRF metadata/CGNAT/trailing-dot/IPv4-mapped targets, neutralizes prompt injections in G1 research briefs, and preserves accepted Library briefs across scoped conversation erasure (DAL-008, PROD-001, PRV-004, PRV-014)', () => {
    expect(validatePublicResearchUrl('https://169.254.169.254/latest/meta-data').ok).toBe(false);
    expect(validatePublicResearchUrl('https://localhost./api/v1/snapshot').ok).toBe(false);
    expect(validatePublicResearchUrl('https://100.64.0.10/internal').ok).toBe(false);
    expect(validatePublicResearchUrl('https://[::ffff:169.254.169.254]/meta').ok).toBe(false);
    expect(validatePublicResearchUrl('https://[fc00::1]/secret').ok).toBe(false);
    expect(validatePublicResearchUrl('http://example.com').ok).toBe(false);
    expect(validatePublicResearchUrl('https://www.w3.org/TR/WCAG22/').ok).toBe(true);

    render(<App />);
    fireEvent.click(screen.getByRole('tab', { name: 'Conversations' }));
    fireEvent.click(screen.getByRole('button', { name: /Synthesize Grounded Brief/i }));
    expect(screen.getByText(/2 injection directive\(s\) neutralized/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Accept & Save Brief to Library/i }));
    fireEvent.click(screen.getByRole('tab', { name: 'Library' }));
    fireEvent.click(screen.getByRole('button', { name: /Simulate Offline Paired Phone/i }));
    fireEvent.click(screen.getByRole('button', { name: /Erase Conversation Scope/i }));

    expect(screen.getByText(/pending_device_ack/i)).toBeInTheDocument();
    expect(screen.getAllByText(/source_changed/i).length).toBeGreaterThan(0);
    expect(screen.getByText(/Research Brief: WCAG 2\.2 cognitive accessibility focus appearance/i)).toBeInTheDocument();
  });

  it('runs X1 WASI preview1 sandboxed pacing proposals in Plans and supports zero-reason attendee decline RSVP (PLG-004, PRV-006)', () => {
    render(<App />);
    const rsvpSelect = screen.getByLabelText(/Attendee RSVP for Design pairing/i);
    fireEvent.change(rsvpSelect, { target: { value: 'declined' } });
    expect(screen.getByText(/zero personal or health decline explanation required/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('tab', { name: 'Plans' }));
    fireEvent.click(screen.getByRole('button', { name: /Run WASI Pacing Plugin/i }));
    expect(screen.getByText(/agenda\.plugin\.gentle-pacing@1\.0\.0/i)).toBeInTheDocument();
  });

  it('rejects caller-asserted authority in Valibot wire envelopes (API-002)', () => {
    const forged = {
      schema_version: '1',
      command_id: '00000000-0000-4000-8000-000000000001',
      idempotency_key: '00000000-0000-4000-8000-000000000101',
      operation: 'task.create',
      target: { kind: 'task', id: '00000000-0000-4000-8000-000000000201' },
      precondition: { kind: 'absent' },
      payload: { title: 'Test' },
      actor: { role: 'admin' },
    };
    expect(v.safeParse(CommandEnvelopeSchema, forged).success).toBe(false);
  });

  it('synchronizes event.rsvp, goal.transition, quiet.set, focus.start/stop, bounded assist, ICS import/undo/export, and watermarked backup restore with the live Go host (CAL-007, CAL-017, PRV-017, UX-009, MND-012)', async () => {
    const dispatchedOps: string[] = [];
    const hitPaths: string[] = [];
    let currentAttendeeStatus = 'accepted';
    let currentGoalState: 'active' | 'retired' = 'active';
    let importedEventPresent = false;

    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = typeof input === 'string' ? input : input.toString();
      const parsed = new URL(url);
      hitPaths.push(parsed.pathname + parsed.search);

      if (parsed.pathname === '/api/v1/snapshot') {
        const events = [
          {
            id: '40000000-0000-4000-8000-000000000001',
            revision: currentAttendeeStatus === 'accepted' ? 0 : 1,
            calendar_id: 'cal-primary',
            title: 'Live Studio Invite',
            start_at: '2026-12-25T14:00:00+09:00',
            end_at: '2026-12-25T15:00:00+09:00',
            zone: 'Asia/Seoul',
            availability: 'busy',
            visibility: 'default',
            organizer_self: false,
            source: 'google_calendar',
            source_state: 'provider_synced',
            attendee_status: currentAttendeeStatus,
          },
        ];
        if (importedEventPresent) {
          events.push({
            id: '40000000-0000-4000-8000-000000000099',
            revision: 0,
            calendar_id: 'cal-imported',
            title: 'Imported Live Event',
            start_at: '2026-12-26T10:00:00+09:00',
            end_at: '2026-12-26T11:00:00+09:00',
            zone: 'Asia/Seoul',
            availability: 'busy',
            visibility: 'default',
            organizer_self: true,
            source: 'native',
            source_state: 'native_confirmed',
            attendee_status: 'accepted',
          });
        }
        return new Response(
          JSON.stringify({
            owner_epoch: 1,
            erasure_generation: 1,
            tasks: [],
            goals: [
              {
                id: '60000000-0000-4000-8000-000000000001',
                revision: currentGoalState === 'active' ? 0 : 1,
                title: 'Live Calm Ownership Goal',
                definition_of_enough: 'Zero lock-in',
                state: currentGoalState,
                review_date: '2027-01-15',
              },
            ],
            events,
            blocks: [],
            checkpoints: [],
            artifacts: [],
            memories: [],
            quiet_policy: { scope: 'none' },
            ai_status: 'Manual Core Active',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (parsed.pathname === '/api/v1/commands') {
        const env = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
        expect(v.safeParse(CommandEnvelopeSchema, env).success).toBe(true);
        const op = String(env.operation ?? '');
        dispatchedOps.push(op);
        if (op === 'event.rsvp') {
          currentAttendeeStatus = String((env.payload as { status: string }).status);
        } else if (op === 'goal.transition') {
          currentGoalState = (env.payload as { state: 'active' | 'retired' }).state;
        }
        return new Response(
          JSON.stringify({
            schema_version: '1',
            command_id: env.command_id,
            outcome: 'committed',
            committed_revision: 1,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (parsed.pathname === '/api/v1/assist') {
        return new Response(
          JSON.stringify({
            involvement: 'hint',
            output_text: 'Live Dalgona bounded hint output',
            checkable_basis: ['Literal prompt only'],
            execution_granted: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (parsed.pathname === '/api/v1/schedule/import-preview') {
        return new Response(
          JSON.stringify({
            preview_id: 'prev-live-1',
            import_source_id: 'web-ics-import',
            source_digest: 'sha256-live-1',
            mapped_count: 1,
            duplicate_count: 0,
            entries: [
              {
                uid: 'live-uid-1',
                component: 'VEVENT',
                title: 'Imported Live Event',
                status: 'mapped',
                suppressed_effects: ['VALARM suppressed'],
              },
            ],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (parsed.pathname === '/api/v1/schedule/import-commit') {
        importedEventPresent = true;
        return new Response(
          JSON.stringify({
            batch_id: 'batch-live-1',
            preview_id: 'prev-live-1',
            created_task_ids: [],
            created_event_ids: ['40000000-0000-4000-8000-000000000099'],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (parsed.pathname === '/api/v1/schedule/import-undo') {
        importedEventPresent = false;
        return new Response(
          JSON.stringify({ undone: true, batch_id: 'batch-live-1' }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (parsed.pathname === '/api/v1/schedule/export.ics') {
        return new Response(
          JSON.stringify({
            ics_content: 'BEGIN:VCALENDAR\nSUMMARY:Busy\nEND:VCALENDAR',
            fidelity_report: {
              exported_events: 1,
              excluded_private_prep_count: 1,
              excluded_recovery_block_count: 1,
            },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (parsed.pathname === '/api/v1/archive/export') {
        return new Response(
          JSON.stringify({
            archive_format_version: 'agenda-archive-v1',
            exported_at: '2026-12-26T00:00:00Z',
            origin_owner_epoch: 1,
            quarantined_effects: 1,
            live_secrets_included: false,
            snapshot: {
              owner_epoch: 1,
              erasure_generation: 1,
              tasks: [],
              goals: [],
              events: [],
              blocks: [],
              checkpoints: [],
              artifacts: [],
              memories: [],
              ai_status: 'Manual Core Active',
            },
            ics_export: {
              ics_content: 'BEGIN:VCALENDAR\nEND:VCALENDAR',
              fidelity_report: {
                exported_events: 1,
                excluded_private_prep_count: 0,
                excluded_recovery_block_count: 0,
              },
            },
            fidelity_limits: [],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (parsed.pathname === '/api/v1/capabilities') {
        return new Response(
          JSON.stringify({
            schema_version: '1',
            product: 'Agenda',
            surfaces: ['Today', 'Conversations', 'Plans', 'Library'],
            operations: ['task.create', 'event.rsvp'],
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (parsed.pathname === '/api/v1/diagnostics') {
        return new Response(
          JSON.stringify({
            store_diagnostics: [{ op_type: 'event.rsvp', outcome_code: 'committed', policy_version: 'v1', duration_ms: 1 }],
            plugin_diagnostics: [],
            off_device_enabled: false,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (parsed.pathname === '/api/v1/backups/export') {
        return new Response(
          JSON.stringify({
            backup_id: 'bkp-live-1',
            owner_epoch: 1,
            erasure_watermark: 1,
            created_at: '2026-12-26T00:00:00Z',
            expires_at: '2027-01-09T00:00:00Z',
            encrypted_snapshot: 'YWdlbmRhLWVuY3J5cHRlZA==',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (parsed.pathname === '/api/v1/backups/verify') {
        return new Response(
          JSON.stringify({
            backup_id: 'bkp-live-1',
            owner_epoch: 1,
            erasure_watermark: 1,
            restored_aggregates: 4,
            skipped_fenced_targets: 0,
            quarantined_outbox_count: 1,
            restored_at: '2026-12-26T00:01:00Z',
            rehearsal_only: true,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (parsed.pathname === '/api/v1/backups/restore') {
        return new Response(
          JSON.stringify({
            backup_id: 'bkp-live-1',
            owner_epoch: 1,
            erasure_watermark: 1,
            restored_aggregates: 4,
            skipped_fenced_targets: 0,
            quarantined_outbox_count: 1,
            restored_at: '2026-12-26T00:02:00Z',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      return new Response('{}', { status: 404 });
    });

    render(<App />);
    fireEvent.click(screen.getByRole('button', { name: /Host: Offline Core/i }));
    fireEvent.change(screen.getByLabelText(/Local Host Base URL/i), {
      target: { value: 'http://127.0.0.1:8480' },
    });
    fireEvent.change(screen.getByLabelText(/Local Owner Bearer Token/i), {
      target: { value: 'test-token-live' },
    });
    fireEvent.click(screen.getByRole('button', { name: /Connect & Hydrate Snapshot/i }));

    await waitFor(() => {
      expect(screen.getByText(/Live Studio Invite/i)).toBeInTheDocument();
    });

    // 1. Live event.rsvp (attendee_status wire normalization + zero-reason decline)
    fireEvent.change(screen.getByLabelText(/Attendee RSVP for Live Studio Invite/i), {
      target: { value: 'declined' },
    });
    await waitFor(() => {
      expect(screen.getByText(/RSVP: declined/i)).toBeInTheDocument();
    });

    // 2. Live Mindful focus.start -> toolbar Pause (focus.pause) -> check-in Continue (focus.resume)
    //    -> ordered Pause & Ground (focus.pause BEFORE support.start) -> Return to Workspace (support.stop)
    //    -> Quiet boundary (quiet.set) -> unconditional Stop (focus.stop)
    fireEvent.click(screen.getByRole('button', { name: 'Mindful (25m)' }));
    await waitFor(() => {
      expect(dispatchedOps).toContain('focus.start');
    });
    fireEvent.click(screen.getByRole('button', { name: 'Pause Mindful' }));
    await waitFor(() => {
      expect(dispatchedOps).toContain('focus.pause');
    });
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
    await waitFor(() => {
      expect(dispatchedOps).toContain('focus.resume');
    });
    const pauseIdxBeforeGround = dispatchedOps.length;
    fireEvent.click(screen.getByRole('button', { name: 'Pause & Ground' }));
    await waitFor(() => {
      expect(dispatchedOps.slice(pauseIdxBeforeGround)).toEqual(['focus.pause', 'support.start']);
    });
    fireEvent.click(screen.getByRole('button', { name: /Return to Workspace/i }));
    await waitFor(() => {
      expect(dispatchedOps).toContain('support.stop');
    });
    fireEvent.click(screen.getByRole('button', { name: 'Quiet: Off' }));
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }));

    // 3. Live /api/v1/assist in Conversations
    fireEvent.click(screen.getByRole('tab', { name: 'Conversations' }));
    fireEvent.change(screen.getByLabelText(/Ask Agenda/i), {
      target: { value: 'Help me start small' },
    });
    fireEvent.click(screen.getByRole('button', { name: /Run Bounded Turn/i }));
    await waitFor(() => {
      expect(screen.getByText('Live Dalgona bounded hint output')).toBeInTheDocument();
    });

    // 4. Live goal.transition in Plans
    fireEvent.click(screen.getByRole('tab', { name: 'Plans' }));
    fireEvent.click(screen.getByRole('button', { name: /Retire Goal/i }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /Reactivate Goal/i })).toBeInTheDocument();
    });

    // 5. Live ICS preview -> commit -> undo -> sanitized Busy export + Departure Archive + Watermarked Backup Verify & Restore + Diagnostics in Library
    fireEvent.click(screen.getByRole('tab', { name: 'Library' }));
    fireEvent.click(screen.getByRole('button', { name: /Preview \.ics Import/i }));
    await waitFor(() => {
      expect(screen.getByText(/VALARM suppressed/i)).toBeInTheDocument();
    });
    fireEvent.click(screen.getByRole('button', { name: /Commit Local Import/i }));
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /Undo Import Batch/i })).toBeInTheDocument();
    });
    fireEvent.click(screen.getByRole('button', { name: /Undo Import Batch/i }));
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: /Undo Import Batch/i })).not.toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', { name: /Preview Sanitized Busy Export/i }));
    await waitFor(() => {
      expect(screen.getByLabelText('Sanitized export preview').textContent).toContain('Exported events as Busy: 1');
    });

    fireEvent.click(screen.getByRole('button', { name: /Export Complete Departure Archive/i }));
    await waitFor(() => {
      expect(screen.getByText(/Departure Archive agenda-archive-v1/i)).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', { name: /Verify Watermarked Backup/i }));
    await waitFor(() => {
      expect(screen.getByText(/Watermarked Backup bkp-live-1 \(read-only rehearsal\)/i)).toBeInTheDocument();
    });
    fireEvent.click(screen.getByRole('button', { name: /Restore Verified Backup/i }));
    await waitFor(() => {
      expect(screen.getByText(/Restored Watermarked Backup bkp-live-1 \(live committed\)/i)).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', { name: /Inspect Local Diagnostics/i }));
    await waitFor(() => {
      expect(screen.getByText(/User task\/chat text logged: 0 bytes/i)).toBeInTheDocument();
    });

    expect(dispatchedOps).toContain('event.rsvp');
    expect(dispatchedOps).toContain('focus.start');
    expect(dispatchedOps).toContain('focus.pause');
    expect(dispatchedOps).toContain('focus.resume');
    expect(dispatchedOps).toContain('support.start');
    expect(dispatchedOps).toContain('support.stop');
    expect(dispatchedOps).toContain('quiet.set');
    expect(dispatchedOps).toContain('focus.stop');
    expect(dispatchedOps).toContain('goal.transition');
    expect(hitPaths).toContain('/api/v1/assist');
    expect(hitPaths).toContain('/api/v1/schedule/import-preview');
    expect(hitPaths).toContain('/api/v1/schedule/import-commit');
    expect(hitPaths).toContain('/api/v1/schedule/import-undo');
    expect(hitPaths).toContain('/api/v1/schedule/export.ics?busy_only=1');
    expect(hitPaths).toContain('/api/v1/archive/export?busy_only=0');
    expect(hitPaths).toContain('/api/v1/backups/export');
    expect(hitPaths).toContain('/api/v1/backups/verify');
    expect(hitPaths).toContain('/api/v1/backups/restore');
    expect(hitPaths).toContain('/api/v1/capabilities');
    expect(hitPaths).toContain('/api/v1/diagnostics');
  }, 15000);

  it('normalizes middleware HTTP 401/413 command error envelopes in AgendaHostClient.dispatchCommand', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          error: { code: 'authority_denied', message: 'missing or invalid owner bearer token' },
        }),
        { status: 401, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    const { AgendaHostClient } = await import('./lib/client');
    const client = new AgendaHostClient('stale-token', 'http://127.0.0.1:8480');
    const rep = await client.dispatchCommand(
      'quiet.set',
      { kind: 'quiet_policy', id: '30000000-0000-4000-8000-000000000099' },
      { kind: 'absent' },
      { scope: 'focus', duration_minutes: 30 },
    );
    expect(rep.outcome).toBe('rejected');
    expect(rep.error?.code).toBe('authority_denied');

    // Structured quarantine reason from HTTP 409 /api/v1/backups/restore MUST be preserved
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          error: {
            code: 'state_conflict',
            message: 'backup predates current erasure watermark and remains quarantined',
          },
        }),
        { status: 409, headers: { 'Content-Type': 'application/json' } },
      ),
    );
    await expect(
      client.restoreManagedBackup({
        backup_id: 'bkp-stale',
        owner_epoch: 1,
        erasure_watermark: 1,
        created_at: '2026-12-26T00:00:00Z',
        expires_at: '2027-01-09T00:00:00Z',
        encrypted_snapshot: 'YWdlbmRh',
      }),
    ).rejects.toThrow('state_conflict: backup predates current erasure watermark and remains quarantined');
  });

  it('supports no-shame task Pause/Drop/Restore, preserves RFC3339 offsets on drag-free block shifts, switches List/Day/Week/Month views, and saves explicit accommodation memories (UX-002, UX-005, PRV-002)', () => {
    expect(shiftRfc3339PreservingOffset('2026-12-25T10:00:00+09:00', 15)).toBe('2026-12-25T10:15:00+09:00');
    expect(shiftRfc3339PreservingOffset('2026-12-25T00:05:00+09:00', -15)).toBe('2026-12-24T23:50:00+09:00');
    expect(shiftRfc3339PreservingOffset('2026-12-25T10:00:00Z', 30)).toBe('2026-12-25T10:30:00Z');

    // Mixed-offset timeline sorting: all_day deadline first, then 10:00+09:00 (01:00Z) BEFORE 06:00Z (15:00+09:00)!
    const mixed = buildLocalTimeline(
      [
        {
          id: '40000000-0000-4000-8000-000000000055',
          revision: 0,
          calendar_id: 'cal-utc',
          title: 'Afternoon UTC Sync',
          start_at: '2026-12-25T06:00:00Z',
          end_at: '2026-12-25T07:00:00Z',
          zone: 'UTC',
          availability: 'busy',
          visibility: 'default',
          organizer_self: true,
          source: 'native',
          source_state: 'native_confirmed',
        },
      ],
      [
        {
          id: '50000000-0000-4000-8000-000000000055',
          revision: 0,
          title: 'Morning Seoul Work Block',
          role: 'work',
          start_at: '2026-12-25T10:00:00+09:00',
          end_at: '2026-12-25T11:00:00+09:00',
          zone: 'Asia/Seoul',
          flexible: true,
          pinned: false,
          protected: false,
        },
      ],
      [
        {
          id: '30000000-0000-4000-8000-000000000055',
          revision: 0,
          title: 'Active Deadline Task',
          state: 'ready',
          deadline: { kind: 'date', date: '2026-12-25' },
          archived: false,
        },
      ],
      false,
    );
    expect(mixed.map((e) => e.kind)).toEqual(['task_deadline', 'time_block', 'appointment']);

    render(<App />);

    // 1. Start -> Pause -> Drop (0 Penalty) -> Restore on Today task
    fireEvent.click(screen.getAllByRole('button', { name: 'Start' })[0]!);
    fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
    expect(screen.getByText('PAUSED')).toBeInTheDocument();

    fireEvent.click(screen.getAllByRole('button', { name: 'Drop (0 Penalty)' })[0]!);
    expect(screen.getByText('DROPPED')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Restore' }));
    expect(screen.queryByText('DROPPED')).not.toBeInTheDocument();

    // 2. Plans: drag-free +15m block shift, +30m Protected Recovery, and List -> Day -> Week -> Month switching
    fireEvent.click(screen.getByRole('tab', { name: 'Plans' }));
    expect(screen.getByLabelText('Schedule list view')).toBeInTheDocument();
    fireEvent.click(screen.getByLabelText(/Shift Accessibility checklist work block later 15 minutes/i));
    expect(screen.getByText('10:15–11:15')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /\+ 30m Protected Recovery/i }));
    expect(screen.getByText('Protected sensory decompression buffer')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'DAY' }));
    expect(screen.getByLabelText('Schedule day timeline')).toBeInTheDocument();
    expect(screen.getByText('TASK_DEADLINE')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'WEEK' }));
    expect(screen.getByLabelText('Schedule week horizon')).toBeInTheDocument();
    expect(screen.getByText('Fri Dec 25')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'MONTH' }));
    expect(screen.getByLabelText('Schedule month overview')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /Open in Drag-Free List/i }));
    expect(screen.getByLabelText('Schedule list view')).toBeInTheDocument();

    // 3. Explicit user-authored accommodation memory in Library (PRV-002)
    fireEvent.click(screen.getByRole('tab', { name: 'Library' }));
    fireEvent.change(screen.getByLabelText(/Remember Accommodation Fact/i), {
      target: { value: 'Prefer written agendas 24h before synchronous meetings' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Save Fact' }));
    expect(
      screen.getByText('Prefer written agendas 24h before synchronous meetings'),
    ).toBeInTheDocument();
  });
});
