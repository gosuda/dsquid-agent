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
  type BlockRole,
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

export interface HostFocusWire {
  id: string;
  revision: number;
  state: 'running' | 'paused' | 'stopped' | 'completed';
  duration_seconds: number;
}

export interface HostQuietPolicyWire {
  scope: 'none' | 'focus' | 'optional' | 'all';
  remote_status?: string;
}

export interface HostSupportPlaybackWire {
  session_id: string;
  pack_id: string;
  active: boolean;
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
  active_focus?: HostFocusWire;
  support_playback?: HostSupportPlaybackWire;
  quiet_policy?: HostQuietPolicyWire;
  ai_status: string;
}

export interface HostTimelineEntryWire {
  id: string;
  kind: 'appointment' | 'pending_provider_move' | 'time_block' | 'task_deadline' | 'stale_coverage';
  title: string;
  start_at: string;
  end_at?: string;
  zone?: string;
  all_day: boolean;
  block_role?: BlockRole;
  protected: boolean;
  source_authority: string;
  sync_state: string;
  editable_by_owner: boolean;
  linked_id?: string;
}

export interface HostCapabilitiesWire {
  schema_version: string;
  product: string;
  surfaces: string[];
  operations: string[];
}

export interface HostPortableArchiveWire {
  archive_format_version: string;
  exported_at: string;
  origin_owner_epoch: number;
  quarantined_effects: number;
  live_secrets_included: boolean;
  snapshot: HostSnapshotWire;
  ics_export: HostICSExportWire;
  fidelity_limits: string[];
}

export interface HostPluginsListWire {
  installed: Array<{
    package_id: string;
    version: string;
  }>;
  containment_note: string;
}

export interface HostDiagnosticsWire {
  store_diagnostics: Array<{
    op_type: string;
    outcome_code: string;
    policy_version: string;
    duration_ms: number;
  }>;
  plugin_diagnostics: unknown[];
  off_device_enabled: boolean;
}

export interface HostCommandReply {
  schema_version: '1';
  command_id: string;
  outcome: 'committed' | 'rejected' | 'pending_owner' | 'receipt_body_erased';
  receipt_id?: string;
  committed_revision?: number;
  fence_applied?: boolean;
  error?: {
    code: string;
    message: string;
    field?: string;
  };
}

export interface HostAssistReply {
  involvement: InvolvementMode;
  output_text: string;
  checkable_basis?: string[];
  unresolved?: string[];
  trace_unit_id?: string;
  execution_granted: boolean;
}

export interface HostICSImportPreviewWire {
  preview_id: string;
  import_source_id: string;
  source_digest: string;
  mapped_count: number;
  duplicate_count: number;
  entries: Array<{
    uid: string;
    component: string;
    title: string;
    status: string;
    suppressed_effects?: string[];
  }>;
}

export interface HostICSImportBatchWire {
  batch_id: string;
  preview_id: string;
  created_task_ids: string[];
  created_event_ids: string[];
}

export interface HostICSExportWire {
  ics_content: string;
  fidelity_report: {
    exported_events: number;
    excluded_private_prep_count: number;
    excluded_recovery_block_count: number;
  };
}

export interface HostManagedBackupWire {
  backup_id: string;
  owner_epoch: number;
  erasure_watermark: number;
  created_at: string;
  expires_at: string;
  encrypted_snapshot: string;
}

export interface HostBackupRestoreReceiptWire {
  backup_id: string;
  owner_epoch: number;
  erasure_watermark: number;
  restored_aggregates: number;
  skipped_fenced_targets: number;
  quarantined_outbox_count: number;
  restored_at: string;
  rehearsal_only?: boolean;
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

  async fetchCapabilities(): Promise<HostCapabilitiesWire> {
    const res = await fetch(`${this.baseUrl}/api/v1/capabilities`, {
      method: 'GET',
      headers: this.headers(),
    });
    if (!res.ok) {
      throw new Error(`Host capabilities returned HTTP ${res.status}`);
    }
    return (await res.json()) as HostCapabilitiesWire;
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

  async fetchTimeline(staleSource?: string): Promise<HostTimelineEntryWire[]> {
    const query = staleSource ? `?stale_source=${encodeURIComponent(staleSource)}` : '';
    const res = await fetch(`${this.baseUrl}/api/v1/schedule/timeline${query}`, {
      method: 'GET',
      headers: this.headers(),
    });
    if (!res.ok) {
      throw new Error(`Host schedule timeline returned HTTP ${res.status}`);
    }
    const body = (await res.json()) as { entries?: HostTimelineEntryWire[] };
    return body.entries ?? [];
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
    let raw: unknown;
    try {
      raw = await res.json();
    } catch {
      throw new Error(`Command endpoint returned non-JSON HTTP ${res.status}`);
    }
    const data = (raw ?? {}) as Partial<HostCommandReply> & {
      error?: { code?: string; message?: string; field?: string };
    };
    if (
      data.outcome === 'committed' ||
      data.outcome === 'rejected' ||
      data.outcome === 'pending_owner' ||
      data.outcome === 'receipt_body_erased'
    ) {
      return data as HostCommandReply;
    }
    return {
      schema_version: '1',
      command_id: envelope.command_id,
      outcome: 'rejected',
      error: {
        code: data.error?.code ?? `http_${res.status}`,
        message: data.error?.message ?? `Host rejected command with HTTP ${res.status}`,
        field: data.error?.field,
      },
    };
  }

  async askBounded(prompt: string, involvement: InvolvementMode): Promise<HostAssistReply> {
    const res = await fetch(`${this.baseUrl}/api/v1/assist`, {
      method: 'POST',
      headers: this.headers(),
      body: JSON.stringify({ prompt, involvement }),
    });
    if (!res.ok) {
      throw new Error(`Assist broker returned HTTP ${res.status}`);
    }
    return (await res.json()) as HostAssistReply;
  }

  async fetchPlugins(): Promise<HostPluginsListWire> {
    const res = await fetch(`${this.baseUrl}/api/v1/plugins`, {
      method: 'GET',
      headers: this.headers(),
    });
    if (!res.ok) {
      throw new Error(`Plugins list returned HTTP ${res.status}`);
    }
    return (await res.json()) as HostPluginsListWire;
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

  async previewICSImport(importSourceId: string, icsContent: string): Promise<HostICSImportPreviewWire> {
    const res = await fetch(`${this.baseUrl}/api/v1/schedule/import-preview`, {
      method: 'POST',
      headers: this.headers(),
      body: JSON.stringify({
        import_source_id: importSourceId,
        ics_content: icsContent,
      }),
    });
    if (!res.ok) {
      throw new Error(`ICS import preview returned HTTP ${res.status}`);
    }
    return (await res.json()) as HostICSImportPreviewWire;
  }

  async commitICSImport(previewId: string, sourceDigest: string): Promise<HostICSImportBatchWire> {
    const res = await fetch(`${this.baseUrl}/api/v1/schedule/import-commit`, {
      method: 'POST',
      headers: this.headers(),
      body: JSON.stringify({
        preview_id: previewId,
        source_digest: sourceDigest,
      }),
    });
    if (!res.ok) {
      throw new Error(`ICS import commit returned HTTP ${res.status}`);
    }
    return (await res.json()) as HostICSImportBatchWire;
  }

  async undoICSImport(batchId: string): Promise<{ undone: boolean; batch_id: string }> {
    const res = await fetch(`${this.baseUrl}/api/v1/schedule/import-undo`, {
      method: 'POST',
      headers: this.headers(),
      body: JSON.stringify({ batch_id: batchId }),
    });
    if (!res.ok) {
      throw new Error(`ICS import undo returned HTTP ${res.status}`);
    }
    return (await res.json()) as { undone: boolean; batch_id: string };
  }

  async exportSanitizedICS(busyOnly = true): Promise<HostICSExportWire> {
    const flag = busyOnly ? '1' : '0';
    const res = await fetch(`${this.baseUrl}/api/v1/schedule/export.ics?busy_only=${flag}`, {
      method: 'GET',
      headers: this.headers(),
    });
    if (!res.ok) {
      throw new Error(`ICS export returned HTTP ${res.status}`);
    }
    return (await res.json()) as HostICSExportWire;
  }

  async exportPortableArchive(busyOnly = false): Promise<HostPortableArchiveWire> {
    const flag = busyOnly ? '1' : '0';
    const res = await fetch(`${this.baseUrl}/api/v1/archive/export?busy_only=${flag}`, {
      method: 'GET',
      headers: this.headers(),
    });
    if (!res.ok) {
      throw new Error(`Portable archive export returned HTTP ${res.status}`);
    }
    return (await res.json()) as HostPortableArchiveWire;
  }

  async exportManagedBackup(): Promise<HostManagedBackupWire> {
    const res = await fetch(`${this.baseUrl}/api/v1/backups/export`, {
      method: 'POST',
      headers: this.headers(),
    });
    if (!res.ok) {
      throw new Error(`Managed backup export returned HTTP ${res.status}`);
    }
    return (await res.json()) as HostManagedBackupWire;
  }

  private async extractErrorReason(res: Response, fallbackPrefix: string): Promise<string> {
    try {
      const body = (await res.json()) as { error?: { code?: string; message?: string } };
      if (body?.error?.message) {
        return body.error.code ? `${body.error.code}: ${body.error.message}` : body.error.message;
      }
    } catch {
      // Non-JSON error body
    }
    return `${fallbackPrefix} returned HTTP ${res.status}`;
  }

  async verifyManagedBackup(backup: HostManagedBackupWire): Promise<HostBackupRestoreReceiptWire> {
    const res = await fetch(`${this.baseUrl}/api/v1/backups/verify`, {
      method: 'POST',
      headers: this.headers(),
      body: JSON.stringify(backup),
    });
    if (!res.ok) {
      throw new Error(await this.extractErrorReason(res, 'Managed backup verification'));
    }
    return (await res.json()) as HostBackupRestoreReceiptWire;
  }

  async restoreManagedBackup(backup: HostManagedBackupWire): Promise<HostBackupRestoreReceiptWire> {
    const res = await fetch(`${this.baseUrl}/api/v1/backups/restore`, {
      method: 'POST',
      headers: this.headers(),
      body: JSON.stringify(backup),
    });
    if (!res.ok) {
      throw new Error(await this.extractErrorReason(res, 'Managed backup restore'));
    }
    return (await res.json()) as HostBackupRestoreReceiptWire;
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

  async fetchDiagnostics(): Promise<HostDiagnosticsWire> {
    const res = await fetch(`${this.baseUrl}/api/v1/diagnostics`, {
      method: 'GET',
      headers: this.headers(),
    });
    if (!res.ok) {
      throw new Error(`Diagnostics endpoint returned HTTP ${res.status}`);
    }
    return (await res.json()) as HostDiagnosticsWire;
  }
}
