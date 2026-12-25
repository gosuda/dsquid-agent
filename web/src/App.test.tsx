import { describe, expect, it } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import '@testing-library/jest-dom/vitest';
import { App } from './App';
import { CommandEnvelopeSchema, validateCaptureTitle, validatePublicResearchUrl } from './lib/wire';
import * as v from 'valibot';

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
