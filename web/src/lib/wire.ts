import * as v from 'valibot';

// Closed Valibot wire schemas at client/host boundaries (ARC-009, API-002, API-009).
export const TaskStateSchema = v.picklist([
  'inbox',
  'ready',
  'active',
  'paused',
  'blocked',
  'done',
  'dropped',
]);

export type TaskState = v.InferOutput<typeof TaskStateSchema>;

export const InvolvementModeSchema = v.picklist([
  'hint',
  'critique',
  'guided_practice',
  'finished_artifact',
]);

export type InvolvementMode = v.InferOutput<typeof InvolvementModeSchema>;

export const TaskSchema = v.object({
  id: v.pipe(v.string(), v.uuid()),
  revision: v.pipe(v.number(), v.integer(), v.minValue(0)),
  title: v.pipe(v.string(), v.minLength(1), v.maxLength(1000)),
  state: TaskStateSchema,
  next_action: v.optional(v.string()),
  notes: v.optional(v.string()),
  context: v.optional(v.string()),
  min_minutes: v.optional(v.number()),
  max_minutes: v.optional(v.number()),
  deadline: v.optional(
    v.object({
      kind: v.string(),
      date: v.optional(v.string()),
    }),
  ),
  archived: v.boolean(),
});

export type TaskRecord = v.InferOutput<typeof TaskSchema>;

export const BlockRoleSchema = v.picklist([
  'work',
  'preparation',
  'travel',
  'transition',
  'recovery',
]);

export type BlockRole = v.InferOutput<typeof BlockRoleSchema>;

export const TimeBlockSchema = v.object({
  id: v.string(),
  revision: v.number(),
  title: v.string(),
  role: BlockRoleSchema,
  start_at: v.string(),
  end_at: v.string(),
  zone: v.string(),
  flexible: v.boolean(),
  pinned: v.boolean(),
  protected: v.boolean(),
  task_id: v.optional(v.string()),
  linked_event_id: v.optional(v.string()),
});

export type TimeBlockRecord = v.InferOutput<typeof TimeBlockSchema>;

export const CalendarEventSchema = v.object({
  id: v.string(),
  revision: v.number(),
  calendar_id: v.string(),
  title: v.string(),
  start_at: v.string(),
  end_at: v.string(),
  zone: v.string(),
  location: v.optional(v.string()),
  private_prep_notes: v.optional(v.string()),
  availability: v.string(),
  visibility: v.string(),
  organizer_self: v.boolean(),
  source: v.string(),
  source_state: v.string(),
  recurrence_scope: v.optional(v.picklist(['single', 'instance', 'following', 'series'])),
});

export type CalendarEventRecord = v.InferOutput<typeof CalendarEventSchema>;

export const GoalSchema = v.object({
  id: v.string(),
  revision: v.number(),
  title: v.string(),
  direction: v.optional(v.string()),
  definition_of_enough: v.string(),
  state: v.picklist(['active', 'paused', 'retired', 'enough_reached']),
  review_date: v.optional(v.string()),
});

export type GoalRecord = v.InferOutput<typeof GoalSchema>;

export const ReplanDeltaSchema = v.object({
  block_id: v.string(),
  title: v.string(),
  role: BlockRoleSchema,
  action: v.picklist(['keep_protected', 'keep_pinned', 'shift', 'defer_to_inbox']),
  old_start_at: v.string(),
  old_end_at: v.string(),
  new_start_at: v.optional(v.string()),
  new_end_at: v.optional(v.string()),
  reason: v.string(),
  base_revision: v.number(),
});

export const ReplanProposalSchema = v.object({
  id: v.string(),
  disruption: v.picklist(['running_late', 'something_changed', 'make_today_smaller']),
  summary: v.string(),
  explanation_basis: v.array(v.string()),
  deltas: v.array(ReplanDeltaSchema),
  protected_unchanged: v.array(v.string()),
  unplaced_tasks: v.array(v.string()),
  remaining_conflicts: v.array(v.string()),
});

export type ReplanProposalRecord = v.InferOutput<typeof ReplanProposalSchema>;

export const CommandEnvelopeSchema = v.strictObject({
  schema_version: v.literal('1'),
  command_id: v.pipe(v.string(), v.uuid()),
  idempotency_key: v.pipe(v.string(), v.uuid()),
  operation: v.string(),
  target: v.strictObject({
    kind: v.string(),
    id: v.pipe(v.string(), v.uuid()),
  }),
  precondition: v.variant('kind', [
    v.strictObject({ kind: v.literal('absent') }),
    v.strictObject({
      kind: v.literal('revision'),
      revision: v.pipe(v.number(), v.integer(), v.minValue(0), v.maxValue(9007199254740991)),
    }),
  ]),
  payload: v.record(v.string(), v.unknown()),
});

export type CommandEnvelope = v.InferOutput<typeof CommandEnvelopeSchema>;

// Exact Unicode White_Space check matching spec/command.schema.json (DOM-003).
const NON_UNICODE_WS = /[^\u0009-\u000D\u0020\u0085\u00A0\u1680\u2000-\u200A\u2028\u2029\u202F\u205F\u3000]/;

export function validateCaptureTitle(raw: string): { ok: true } | { ok: false; reason: string } {
  const scalars = Array.from(raw);
  if (scalars.length === 0 || !NON_UNICODE_WS.test(raw)) {
    return {
      ok: false,
      reason: 'Enter at least one visible character. Your draft stays in the box so nothing is lost.',
    };
  }
  if (scalars.length > 1000) {
    return {
      ok: false,
      reason: 'Titles are bounded to 1,000 characters. Consider moving extra context into notes.',
    };
  }
  return { ok: true };
}
