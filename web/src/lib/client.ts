import * as v from 'valibot';
import {
  CommandEnvelopeSchema,
  type CommandEnvelope,
  type TaskRecord,
  type TimeBlockRecord,
  type CalendarEventRecord,
  type GoalRecord,
  type InvolvementMode,
  type ReplanProposalRecord,
} from './wire';

export interface HostCheckpointRecord {
  id: string;
  revision: number;
  target_kind: string;
  target_id: string;
  accepted_text: string;
  next_concrete_action: string;
}

export interface HostArtifactWire {
  id: string;
  revision: number;
  kind: 'brief' | 'draft' | 'note';
  title: string;
  body: string;
  citations?: Array<{ id: string; title: string; uri: string }>;
  unresolved_questions?: string[];
  source_changed: boolean;
}

export interface HostMemoryWire {
  id: string;
  revision: number;
  statement: string;
  source: string;
}

export interface HostSnapshotWire {
  owner_epoch: number;
  erasure_generation: number;
  tasks: TaskRecord[];
  goals: GoalRecord[];
  events: CalendarEventRecord[];
  blocks: TimeBlockRecord[];
  checkpoints: HostCheckpointRecord[];
  artifacts: HostArtifactWire[];
  memories: HostMemoryWire[];
  latest_proposal?: ReplanProposalRecord;
  ai_status: string;
}

export interface HostCommandReply {
  schema_version: '1';
  command_id: string;
  outcome: 'committed' | 'rejected' | 'pending_owner' | 'receipt_body_erased';
  receipt_id?: string;
  committed_revision?: number;
  error?: {
    code: string;
    message: string;
    field?: string;
  };
}

// Restricts optional custom Go host base URLs to same-origin or loopback addresses
// so AGENDA_OWNER_TOKEN can never be transmitted off-box (ARC-010).
export function validateLocalHostBaseUrl(
  rawUrl: string,
): { ok: true; baseUrl: string } | { ok: false; reason: string } {
  const trimmed = rawUrl.trim();
  if (trimmed === '') {
    return { ok: true, baseUrl: '' };
  }
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return {
      ok: false,
      reason: 'Enter a valid loopback origin (for example http://127.0.0.1:8480) or leave blank for same-origin.',
    };
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return { ok: false, reason: 'Only http:// or https:// loopback host origins are permitted.' };
  }
  if (parsed.username || parsed.password) {
    return { ok: false, reason: 'Embedded URL credentials are prohibited.' };
  }
  if (typeof window !== 'undefined' && parsed.origin === window.location.origin) {
    return { ok: true, baseUrl: parsed.origin };
  }
  const host = parsed.hostname.toLowerCase().replace(/^\[|\]$/g, '').replace(/\.+$/, '');
  const isLoopbackIPv4 = /^127\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.test(host);
  if (host === 'localhost' || host.endsWith('.localhost') || host === '::1' || isLoopbackIPv4) {
    return { ok: true, baseUrl: parsed.origin };
  }
  return {
    ok: false,
    reason: `Refusing non-loopback host "${parsed.hostname}" to keep AGENDA_OWNER_TOKEN strictly local (ARC-010).`,
  };
}

export function buildValidatedEnvelope(
  operation: string,
  target: { kind: string; id: string },
  precondition: { kind: 'absent' } | { kind: 'revision'; revision: number },
  payload: Record<string, unknown>,
): CommandEnvelope {
  const candidate = {
    schema_version: '1' as const,
    command_id: crypto.randomUUID(),
    idempotency_key: crypto.randomUUID(),
    operation,
    target,
    precondition,
    payload,
  };
  return v.parse(CommandEnvelopeSchema, candidate);
}

export class AgendaHostClient {
  private readonly baseUrl: string;
  private readonly token: string;

  constructor(token: string, baseUrl = '') {
    this.token = token.trim();
    this.baseUrl = baseUrl.replace(/\/+$/, '');
  }

  private headers(): HeadersInit {
    return {
      Authorization: `Bearer ${this.token}`,
      'Content-Type': 'application/json',
    };
  }

  async fetchSnapshot(): Promise<HostSnapshotWire> {
    const res = await fetch(`${this.baseUrl}/api/v1/snapshot`, {
      method: 'GET',
      headers: this.headers(),
    });
    if (!res.ok) {
      throw new Error(`Host snapshot returned HTTP ${res.status}`);
    }
    return (await res.json()) as HostSnapshotWire;
  }

  async dispatchCommand(
    operation: string,
    target: { kind: string; id: string },
    precondition: { kind: 'absent' } | { kind: 'revision'; revision: number },
    payload: Record<string, unknown>,
  ): Promise<HostCommandReply> {
    const envelope = buildValidatedEnvelope(operation, target, precondition, payload);
    const res = await fetch(`${this.baseUrl}/api/v1/commands`, {
      method: 'POST',
      headers: this.headers(),
      body: JSON.stringify(envelope),
    });
    return (await res.json()) as HostCommandReply;
  }

  async invokeWASIPacing(): Promise<{
    summary: string;
    placements: Array<{ start_at: string; end_at: string; reason: string }>;
  }> {
    const res = await fetch(`${this.baseUrl}/api/v1/plugins/invoke`, {
      method: 'POST',
      headers: this.headers(),
      body: JSON.stringify({
        package_id: 'agenda.plugin.gentle-pacing',
        operation: 'propose_pacing',
      }),
    });
    if (!res.ok) {
      throw new Error(`Plugin invocation failed with HTTP ${res.status}`);
    }
    return (await res.json()) as {
      summary: string;
      placements: Array<{ start_at: string; end_at: string; reason: string }>;
    };
  }

  async runBoundedResearch(params: {
    topic: string;
    involvement: InvolvementMode;
    url: string;
    excerpt: string;
    available: boolean;
  }): Promise<HostArtifactWire> {
    const res = await fetch(`${this.baseUrl}/api/v1/research`, {
      method: 'POST',
      headers: this.headers(),
      body: JSON.stringify({
        topic: params.topic,
        involvement: params.involvement,
        save_to_store: false,
        sources: [
          {
            id: 'web-src-1',
            title: params.topic,
            url: params.url,
            excerpt: params.excerpt,
            fetched_at: new Date().toISOString(),
            available: params.available,
          },
        ],
      }),
    });
    if (!res.ok) {
      throw new Error(`Research broker returned HTTP ${res.status}`);
    }
    return (await res.json()) as HostArtifactWire;
  }

  async executeScopedErasure(params: {
    scopeId: string;
    pairedDeviceOnline: boolean;
  }): Promise<{
    scope_id: string;
    erasure_generation: number;
    phase: string;
    paired_device_status: string;
    provider_status: string;
    marked_source_changed_artifacts: string[];
  }> {
    const res = await fetch(`${this.baseUrl}/api/v1/erasure`, {
      method: 'POST',
      headers: this.headers(),
      body: JSON.stringify({
        scope_id: params.scopeId,
        targets: [{ kind: 'conversation', id: 'web-conv-active' }],
        paired_device_online: params.pairedDeviceOnline,
        authorize_provider_delete: false,
      }),
    });
    if (!res.ok) {
      throw new Error(`Scoped erasure returned HTTP ${res.status}`);
    }
    return (await res.json()) as {
      scope_id: string;
      erasure_generation: number;
      phase: string;
      paired_device_status: string;
      provider_status: string;
      marked_source_changed_artifacts: string[];
    };
  }

  async issueScheduleBundle(deviceId = 'android-companion', coverageDays = 7): Promise<{
    bundle_id: string;
    valid_until: string;
  }> {
    const res = await fetch(`${this.baseUrl}/api/v1/bundles/issue`, {
      method: 'POST',
      headers: this.headers(),
      body: JSON.stringify({ device_id: deviceId, coverage_days: coverageDays }),
    });
    if (!res.ok) {
      throw new Error(`Bundle issuance returned HTTP ${res.status}`);
    }
    return (await res.json()) as { bundle_id: string; valid_until: string };
  }
}
