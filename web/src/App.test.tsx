import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import '@testing-library/jest-dom/vitest';
import { App } from './App';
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
  });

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
});
