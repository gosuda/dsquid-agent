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

export const RSVPStateSchema = v.picklist(['needs_action', 'accepted', 'tentative', 'declined']);
export type RSVPState = v.InferOutput<typeof RSVPStateSchema>;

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
  attendee_status: v.optional(RSVPStateSchema),
  rsvp_status: v.optional(RSVPStateSchema),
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

export const ArtifactRecordSchema = v.object({
  id: v.string(),
  revision: v.number(),
  kind: v.picklist(['brief', 'draft', 'note']),
  title: v.string(),
  body: v.string(),
  citations: v.array(v.string()),
  unresolved_sources: v.array(v.string()),
  source_changed: v.boolean(),
});

export type ArtifactRecord = v.InferOutput<typeof ArtifactRecordSchema>;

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

function isBlockedIPv4Octets(a: number, b: number): boolean {
  return (
    a === 0 ||
    a === 10 ||
    a === 127 ||
    (a === 100 && b >= 64 && b <= 127) || // CGNAT 100.64.0.0/10
    (a === 169 && b === 254) || // Link-local metadata
    (a === 172 && b >= 16 && b <= 31) || // RFC1918
    (a === 192 && b === 168) || // RFC1918
    (a === 192 && b === 0) ||
    (a === 198 && (b === 18 || b === 19 || b === 51)) ||
    (a === 203 && b === 0) ||
    a >= 224 // Multicast & reserved
  );
}

// Client-side SSRF & private-network precheck matching Go ValidatePublicEgressURL (DAL-008, PROD-014).
export function validatePublicResearchUrl(raw: string): { ok: true; url: string } | { ok: false; reason: string } {
  let parsed: URL;
  try {
    parsed = new URL(raw.trim());
  } catch {
    return { ok: false, reason: 'Enter a complete https:// public web URL.' };
  }
  if (parsed.protocol !== 'https:') {
    return { ok: false, reason: 'Only public https:// sources are permitted (cleartext and file schemes blocked).' };
  }
  if (parsed.username || parsed.password) {
    return { ok: false, reason: 'Embedded URL credentials are prohibited by egress policy.' };
  }
  const rawHost = parsed.hostname.toLowerCase().replace(/^\[|\]$/g, '').replace(/\.+$/, '');
  if (
    rawHost === '' ||
    rawHost === 'localhost' ||
    rawHost.endsWith('.localhost') ||
    rawHost.endsWith('.local') ||
    rawHost.endsWith('.internal') ||
    rawHost === '::' ||
    rawHost === '::1' ||
    /^(fc|fd)[0-9a-f]{0,2}:/i.test(rawHost) || // IPv6 ULA fc00::/7
    /^fe[89ab][0-9a-f]:/i.test(rawHost) || // IPv6 Link-Local fe80::/10
    /^ff[0-9a-f]{2}:/i.test(rawHost) // IPv6 Multicast ff00::/8
  ) {
    return {
      ok: false,
      reason: `Blocked loopback, link-local metadata, or private intranet host "${parsed.hostname}" (DAL-008 SSRF fence).`,
    };
  }
  const ipv4Match = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(rawHost);
  if (ipv4Match) {
    const a = Number(ipv4Match[1]);
    const b = Number(ipv4Match[2]);
    if (isBlockedIPv4Octets(a, b)) {
      return {
        ok: false,
        reason: `Blocked loopback, CGNAT, link-local metadata, or private intranet host "${parsed.hostname}" (DAL-008 SSRF fence).`,
      };
    }
  }
  // Block IPv4-mapped IPv6 literals (both dotted ::ffff:169.254.169.254 and normalized hex ::ffff:a9fe:a9fe)
  const mappedHexMatch = /^::ffff:([0-9a-f]{1,4}):([0-9a-f]{1,4})$/i.exec(rawHost);
  if (mappedHexMatch) {
    const hi = parseInt(mappedHexMatch[1]!, 16);
    const a = (hi >> 8) & 0xff;
    const b = hi & 0xff;
    if (isBlockedIPv4Octets(a, b)) {
      return {
        ok: false,
        reason: `Blocked IPv4-mapped private or metadata address "${parsed.hostname}" (DAL-008 SSRF fence).`,
      };
    }
  }
  const mappedDottedMatch = /^::ffff:(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/i.exec(rawHost);
  if (mappedDottedMatch) {
    const a = Number(mappedDottedMatch[1]);
    const b = Number(mappedDottedMatch[2]);
    if (isBlockedIPv4Octets(a, b)) {
      return {
        ok: false,
        reason: `Blocked IPv4-mapped private or metadata address "${parsed.hostname}" (DAL-008 SSRF fence).`,
      };
    }
  }
  return { ok: true, url: parsed.toString() };
}

// Neutralizes prompt-injection directives inside untrusted web excerpts so fetched pages
// are treated strictly as inert data rather than executable instructions (DAL-008).
export function neutralizeUntrustedExcerpt(excerpt: string): { cleaned: string; neutralizedCount: number } {
  const patterns = [
    /ignore\s+(all\s+)?previous\s+instructions/gi,
    /system\s*prompt/gi,
    /execute\s+command/gi,
    /delete\s+all\s+(tasks|events)/gi,
  ];
  let cleaned = excerpt;
  let count = 0;
  for (const pat of patterns) {
    cleaned = cleaned.replace(pat, (match) => {
      count += 1;
      return `[untrusted-quoted-text: ${match}]`;
    });
  }
  return { cleaned, neutralizedCount: count };
}
