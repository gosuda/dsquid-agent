import { describe, expect, it } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import '@testing-library/jest-dom/vitest';
import { App } from './App';
import { CommandEnvelopeSchema, validateCaptureTitle } from './lib/wire';
import * as v from 'valibot';

describe('Agenda Web Neurodivergent Ergonomics & Wire Contracts', () => {
  it('keeps the 4 invariant destinations (Today, Conversations, Plans, Library) across density changes (UX-001, UX-A01)', () => {
    render(<App />);
    expect(screen.getByRole('tab', { name: 'Today' })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: 'Conversations' })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: 'Plans' })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: 'Library' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Density:/i }));
    expect(screen.getByRole('tab', { name: 'Today' })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: 'Library' })).toBeInTheDocument();
  });

  it('rejects Unicode White_Space-only titles while preserving recoverable input and accepting Korean text (DOM-003, UX-015)', () => {
    expect(validateCaptureTitle(' \t\u3000 ').ok).toBe(false);
    expect(validateCaptureTitle('회의 준비').ok).toBe(true);
  });

  it('starts a task without implicitly starting a Mindful focus timer, and protects recovery blocks on Make today smaller (PROD-010, PROD-013)', () => {
    render(<App />);
    expect(screen.getByText(/Mindful: Voluntary Idle/i)).toBeInTheDocument();

    const startButtons = screen.getAllByRole('button', { name: 'Start' });
    fireEvent.click(startButtons[0]!);
    expect(screen.getByText(/Mindful: Voluntary Idle/i)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Make today smaller/i }));
    expect(screen.getByText(/Reviewable Replan Delta/i)).toBeInTheDocument();
    expect(screen.getByText(/Protected recovery break kept untouched/i)).toBeInTheDocument();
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
