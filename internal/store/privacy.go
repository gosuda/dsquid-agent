package store

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/protocol"
)

// DataClassInventoryRow documents one stored data class under PRV-001 and PRV-009.
type DataClassInventoryRow struct {
	DataClass         string `json:"data_class"`
	Owner             string `json:"owner"`
	Purpose           string `json:"purpose"`
	DisclosureRoute   string `json:"disclosure_route"`
	DefaultRetention  string `json:"default_retention"`
	ErasureDependency string `json:"erasure_dependency"`
}

// StorageDataInventory returns Agenda's explicit 10-class storage inventory (PRV-001, PRV-009).
func StorageDataInventory() []DataClassInventoryRow {
	return []DataClassInventoryRow{
		{"domain_records", "Go host", "Canonical tasks, native calendars, goals, blocks, checkpoints", "Explicit scoped projections only", "Until user deletion", "Scoped erasure fence + local purge"},
		{"confirmed_memory", "Go host", "Explicitly supplied or accepted accommodations/facts", "Opt-in scoped projection", "Until forgotten by user", "Immediate tombstone + derivative exclusion"},
		{"model_hypotheses", "Go host (unaccepted)", "Inert candidate proposals awaiting acceptance", "Never re-shared as fact", "Purged on rejection or 30d", "Purged with originating thread/scope"},
		{"temporary_projections", "Go host", "Bounded live request context", "Admitted restricted Dalgona/plugin request", "Live request duration only", "Canceled and discarded on revocation"},
		{"support_preferences", "Initiating device", "Sensory modality exclusions and reviewed pack state", "Never disclosed to models/plugins/providers (PRV-005)", "Until user reset", "Local device wipe"},
		{"execution_payloads", "Go host", "Encrypted full command/result bodies & pending outbox payloads", "Internal owner recovery only", "At most 30 days (PRV-009)", "EraseReceiptBody preserves minimal fence"},
		{"audit_explanations", "Go host", "Encrypted user-facing explanations of plan/state changes", "User-only UI inspection", "30 days or source erasure", "Linked to source erasure fence (PRV-013)"},
		{"minimal_replay_fences", "Go host", "Keyed HMAC-SHA-256 command & slot non-replay protection", "Internal auth-checked boundary", "Active owner epoch / stale horizon", "Removed only after epoch retirement (PRV-012)"},
		{"diagnostics", "Go host", "Allowlisted op_type, outcome_code, policy_version, duration_ms", "Local only; off-device disabled by default", "At most 7 days (PRV-009, PRV-013)", "PurgeExpiredDiagnostics or scoped wipe"},
		{"managed_backups", "User-controlled storage", "Encrypted snapshot with epoch & erasure watermark", "Offline encrypted file", "Explicit per-backup expiry at creation", "Quarantined if epoch retired or watermark stale"},
	}
}

// ErasureReceipt reports per-owner outcomes separately rather than a single
// optimistic "deleted everywhere" flag (PRV-014, PRV-015, PRV-016).
type ErasureReceipt struct {
	ScopeID                  string   `json:"scope_id"`
	ErasureGeneration        int64    `json:"erasure_generation"`
	Phase                    string   `json:"phase"` // "fenced" -> "locally_purged" -> "externally_reconciled" | "pending_external_ack"
	LocalCompleted           bool     `json:"local_completed"`
	PurgedTargets            []string `json:"purged_targets"`
	CanceledQueuedEffects    int      `json:"canceled_queued_effects"`
	UncertainAdmittedEffects []string `json:"uncertain_admitted_effects"`
	MarkedSourceChangedArts  []string `json:"marked_source_changed_artifacts"`
	PairedDeviceStatus       string   `json:"paired_device_status"` // "acknowledged" | "pending_device_ack"
	ProviderStatus           string   `json:"provider_status"`      // "not_requested_local_only" | "queued_provider_delete"
	BackupBoundaryNote       string   `json:"backup_boundary_note"`
}

// ExecuteScopedErasure records a durable erasure fence first, increments the store's
// erasure generation (blocking stale in-flight model jobs), purges local ciphertexts
// and matching receipt bodies, cancels unadmitted outbox work while keeping admitted
// work honestly uncertain, marks matching accepted artifacts source_changed, and
// reports offline/provider boundaries separately (PRV-004, PRV-010, PRV-014..PRV-017).
func (s *Store) ExecuteScopedErasure(
	scopeID string,
	targets []protocol.Target,
	pairedDeviceOnline bool,
	authorizeProviderDelete bool,
) (ErasureReceipt, error) {
	if scopeID == "" {
		scopeID = "erase-" + uuid.NewString()
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return ErasureReceipt{}, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	defer func() { _ = tx.Rollback() }()

	nextGen := s.erasureGen + 1
	nowStr := time.Now().UTC().Format(time.RFC3339)

	if _, err := tx.Exec(`
		INSERT INTO store_meta (key, int_val) VALUES ('erasure_generation', ?)
		ON CONFLICT(key) DO UPDATE SET int_val = excluded.int_val
	`, nextGen); err != nil {
		return ErasureReceipt{}, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}

	receipt := ErasureReceipt{
		ScopeID:                  scopeID,
		ErasureGeneration:        nextGen,
		Phase:                    "fenced",
		PurgedTargets:            make([]string, 0, len(targets)),
		UncertainAdmittedEffects: make([]string, 0),
		MarkedSourceChangedArts:  make([]string, 0),
		BackupBoundaryNote:       "User-retained exports and external provider server copies remain outside local SQLite erasure until expired or separately deleted (PRV-016, PRV-019).",
	}

	erasedIDSet := make(map[string]bool, len(targets))
	erasedConversationScope := false
	pendingFences := make(map[string]int64, len(targets))

	for i, tgt := range targets {
		key := tgt.Kind + ":" + tgt.ID
		erasedIDSet[tgt.ID] = true
		if tgt.Kind == "conversation" || tgt.Kind == "source" {
			erasedConversationScope = true
		}
		fenceID := fmt.Sprintf("%s:%d", scopeID, i)
		if _, err := tx.Exec(`
			INSERT OR REPLACE INTO erasure_fences (scope_id, target_key, generation, phase, created_at)
			VALUES (?, ?, ?, 'fenced', ?)
		`, fenceID, key, nextGen, nowStr); err != nil {
			return ErasureReceipt{}, domain.NewError(domain.ErrStorageUnavailable, err.Error())
		}
		pendingFences[key] = nextGen

		// Purge local aggregate ciphertext while retaining tombstone (PRV-014)
		if _, err := tx.Exec(`
			UPDATE aggregates SET tombstoned = 1, ciphertext = NULL, revision = revision + 1, updated_at = ?
			WHERE kind = ? AND id = ?
		`, nowStr, tgt.Kind, tgt.ID); err != nil {
			return ErasureReceipt{}, domain.NewError(domain.ErrStorageUnavailable, err.Error())
		}

		// Purge encrypted receipt bodies targeting the erased aggregate while keeping minimal replay fences (PRV-010, PRV-014)
		if _, err := tx.Exec(`
			UPDATE command_receipts SET body_erased = 1, encrypted_body = NULL
			WHERE target_kind = ? AND target_id = ?
		`, tgt.Kind, tgt.ID); err != nil {
			return ErasureReceipt{}, domain.NewError(domain.ErrStorageUnavailable, err.Error())
		}
		receipt.PurgedTargets = append(receipt.PurgedTargets, key)

		// Cancel not-yet-admitted queued outbox effects; preserve already-admitted effects as uncertain (PRV-015)
		res, err := tx.Exec(`
			UPDATE outbox_effects SET state = 'canceled', encrypted_payload = NULL
			WHERE aggregate_id = ? AND state = 'queued'
		`, tgt.ID)
		if err == nil {
			n, _ := res.RowsAffected()
			receipt.CanceledQueuedEffects += int(n)
		}

		rows, err := tx.Query(`SELECT id FROM outbox_effects WHERE aggregate_id = ? AND state = 'admitted'`, tgt.ID)
		if err == nil {
			var admittedIDs []string
			for rows.Next() {
				var eid string
				if rows.Scan(&eid) == nil {
					admittedIDs = append(admittedIDs, eid)
				}
			}
			_ = rows.Close()
			for _, eid := range admittedIDs {
				_, _ = tx.Exec(`UPDATE outbox_effects SET state = 'unknown', encrypted_payload = NULL WHERE id = ?`, eid)
				receipt.UncertainAdmittedEffects = append(receipt.UncertainAdmittedEffects, eid)
			}
		}

		if _, err := tx.Exec(`UPDATE erasure_fences SET phase = 'locally_purged' WHERE scope_id = ?`, fenceID); err != nil {
			return ErasureReceipt{}, domain.NewError(domain.ErrStorageUnavailable, err.Error())
		}
	}

	// PRV-004 / PROD-001: Mark independent accepted artifacts as SourceChanged only when
	// their originating thread/source was erased (or on conversation-scope erasure for unlinked briefs),
	// leaving unrelated Library artifacts untouched when erasing an unrelated task or memory.
	arts, err := loadAllOfKindTx[domain.Artifact](s, tx, "artifact")
	if err == nil {
		for _, art := range arts {
			if art.SourceChanged {
				continue
			}
			matchesErasedSource := (art.OriginThreadID != "" && erasedIDSet[art.OriginThreadID]) ||
				(erasedConversationScope && art.OriginThreadID == "")
			if matchesErasedSource {
				art.SourceChanged = true
				if rev, rErr := domain.NextRevision(art.Revision); rErr == nil {
					art.Revision = rev
					_ = s.putAggregateTx(tx, "artifact", art.ID, art.Revision, false, art, time.Now().UTC())
					receipt.MarkedSourceChangedArts = append(receipt.MarkedSourceChangedArts, art.ID)
				}
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return ErasureReceipt{}, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}

	s.erasureGen = nextGen
	for k, g := range pendingFences {
		s.erasedTargets[k] = g
	}

	receipt.LocalCompleted = true
	if pairedDeviceOnline {
		receipt.PairedDeviceStatus = "acknowledged"
	} else {
		receipt.PairedDeviceStatus = "pending_device_ack"
	}
	if authorizeProviderDelete {
		receipt.ProviderStatus = "queued_provider_delete"
	} else {
		receipt.ProviderStatus = "not_requested_local_only"
	}

	if pairedDeviceOnline && !authorizeProviderDelete && len(receipt.UncertainAdmittedEffects) == 0 {
		receipt.Phase = "externally_reconciled"
	} else {
		receipt.Phase = "pending_external_ack"
	}
	return receipt, nil
}

// CommitDerivedOutputIfGenerationCurrent enforces PRV-004 / PRV-A03: if an erasure
// or source edit advanced ErasureGeneration while a delayed model/connector response
// was in flight, the stale output is rejected rather than recreating erased data.
func (s *Store) CommitDerivedOutputIfGenerationCurrent(capturedGeneration int64, art domain.Artifact) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if capturedGeneration != s.erasureGen {
		return domain.NewError(domain.ErrSourceStale, "erasure generation advanced while output was in flight; discarding stale derivative")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.putAggregateTx(tx, "artifact", art.ID, art.Revision, false, art, time.Now().UTC()); err != nil {
		return err
	}
	return tx.Commit()
}

// ManagedBackup carries an owner epoch, erasure watermark, and explicit expiry (PRV-009, PRV-017, PRV-019).
type ManagedBackup struct {
	BackupID          string `json:"backup_id"`
	OwnerEpoch        int64  `json:"owner_epoch"`
	ErasureWatermark  int64  `json:"erasure_watermark"`
	CreatedAt         string `json:"created_at"`
	ExpiresAt         string `json:"expires_at"`
	EncryptedSnapshot []byte `json:"encrypted_snapshot"`
}

// BackupRestoreReceipt reports a transactional encrypted backup restoration or
// non-destructive restore rehearsal with explicit erasure-fence preservation
// and outbox effect quarantine counts (PRV-017, ARC-011).
type BackupRestoreReceipt struct {
	BackupID               string `json:"backup_id"`
	OwnerEpoch             int64  `json:"owner_epoch"`
	ErasureWatermark       int64  `json:"erasure_watermark"`
	RestoredAggregates     int    `json:"restored_aggregates"`
	SkippedFencedTargets   int    `json:"skipped_fenced_targets"`
	QuarantinedOutboxCount int    `json:"quarantined_outbox_count"`
	RestoredAt             string `json:"restored_at"`
	RehearsalOnly          bool   `json:"rehearsal_only,omitempty"`
}

type sealedManagedBackupPayload struct {
	BackupID           string               `json:"backup_id"`
	OwnerEpoch         int64                `json:"owner_epoch"`
	ErasureWatermark   int64                `json:"erasure_watermark"`
	CreatedAt          string               `json:"created_at"`
	ExpiresAt          string               `json:"expires_at"`
	Snapshot           Snapshot             `json:"snapshot"`
	ImportFingerprints map[string]string    `json:"import_fingerprints,omitempty"`
	ImportBatches      []ImportBatchReceipt `json:"import_batches,omitempty"`
}

func backupEnvelopeAAD(bkp ManagedBackup) string {
	return fmt.Sprintf(
		"backup:%s:epoch=%d:watermark=%d:created=%s:expires=%s",
		bkp.BackupID, bkp.OwnerEpoch, bkp.ErasureWatermark, bkp.CreatedAt, bkp.ExpiresAt,
	)
}

// ExportManagedBackup seals a backup envelope under the active vault key with an
// explicit finite expiry and AEAD-authenticated epoch/watermark metadata (PRV-009, PRV-017, PRV-019).
func (s *Store) ExportManagedBackup(retention time.Duration) (ManagedBackup, error) {
	if retention <= 0 {
		retention = 14 * 24 * time.Hour
	}
	if s.vault.IsLocked() {
		return ManagedBackup{}, domain.NewError(domain.ErrStorageUnavailable, "content key is locked; refusing backup export (PRV-008)")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return ManagedBackup{}, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	defer func() { _ = tx.Rollback() }()

	snap, err := s.snapshotLockedTx(tx)
	if err != nil {
		return ManagedBackup{}, err
	}
	// Never activate queued outbox writes inside backups (PRV-017, PRV-019)
	snap.Outbox = nil

	fingerprints, err := s.loadImportedSourceFingerprintsTx(tx)
	if err != nil {
		return ManagedBackup{}, err
	}
	importBatches, err := loadAllOfKindTx[ImportBatchReceipt](s, tx, "import_batch")
	if err != nil {
		return ManagedBackup{}, err
	}

	id := "bkp-" + uuid.NewString()
	now := time.Now().UTC()
	createdAt := now.Format(time.RFC3339)
	expiresAt := now.Add(retention).Format(time.RFC3339)

	env := ManagedBackup{
		BackupID:         id,
		OwnerEpoch:       s.activeEpoch,
		ErasureWatermark: s.erasureGen,
		CreatedAt:        createdAt,
		ExpiresAt:        expiresAt,
	}
	sealed := sealedManagedBackupPayload{
		BackupID:           id,
		OwnerEpoch:         s.activeEpoch,
		ErasureWatermark:   s.erasureGen,
		CreatedAt:          createdAt,
		ExpiresAt:          expiresAt,
		Snapshot:           snap,
		ImportFingerprints: fingerprints,
		ImportBatches:      importBatches,
	}
	ct, err := s.vault.EncryptJSON(backupEnvelopeAAD(env), sealed)
	if err != nil {
		return ManagedBackup{}, err
	}
	env.EncryptedSnapshot = ct
	return env, nil
}

func (s *Store) validateAndDecryptBackupLocked(bkp ManagedBackup, now time.Time) (sealedManagedBackupPayload, error) {
	if s.vault.IsLocked() {
		return sealedManagedBackupPayload{}, domain.NewError(domain.ErrStorageUnavailable, "content key is locked; refusing backup decryption (PRV-008)")
	}
	if bkp.BackupID == "" || len(bkp.EncryptedSnapshot) == 0 {
		return sealedManagedBackupPayload{}, domain.NewError(domain.ErrInvalidInput, "managed backup requires backup_id and encrypted_snapshot")
	}
	// Authenticate and decrypt the sealed payload FIRST so unverified outer metadata
	// (owner_epoch, erasure_watermark, expires_at) can never be tampered with.
	var sealed sealedManagedBackupPayload
	if err := s.vault.DecryptJSON(backupEnvelopeAAD(bkp), bkp.EncryptedSnapshot, &sealed); err != nil {
		return sealedManagedBackupPayload{}, domain.NewError(domain.ErrInvalidInput, "managed backup authentication failed: envelope metadata tampered or invalid key")
	}
	if sealed.BackupID != bkp.BackupID ||
		sealed.OwnerEpoch != bkp.OwnerEpoch ||
		sealed.ErasureWatermark != bkp.ErasureWatermark ||
		sealed.CreatedAt != bkp.CreatedAt ||
		sealed.ExpiresAt != bkp.ExpiresAt ||
		sealed.Snapshot.OwnerEpoch != bkp.OwnerEpoch ||
		sealed.Snapshot.ErasureGeneration != bkp.ErasureWatermark {
		return sealedManagedBackupPayload{}, domain.NewError(domain.ErrInvalidInput, "managed backup metadata does not match authenticated snapshot")
	}
	if s.retired[sealed.OwnerEpoch] || sealed.OwnerEpoch != s.activeEpoch {
		return sealedManagedBackupPayload{}, domain.NewError(domain.ErrEpochRetired, "backup belongs to a retired owner epoch; quarantined until reviewed import")
	}
	if sealed.ErasureWatermark < s.erasureGen {
		return sealedManagedBackupPayload{}, domain.NewError(domain.ErrStateConflict, "backup predates current erasure watermark; quarantined to prevent resurrecting erased data")
	}
	exp, err := time.Parse(time.RFC3339, sealed.ExpiresAt)
	if err != nil {
		return sealedManagedBackupPayload{}, domain.NewError(domain.ErrInvalidInput, "managed backup requires valid RFC3339 expires_at")
	}
	if !now.Before(exp) {
		return sealedManagedBackupPayload{}, domain.NewError(domain.ErrStateConflict, "managed backup has passed its declared expiry")
	}
	return sealed, nil
}

// VerifyBackupRestoreEligibility enforces PRV-017 / PRV-A11 / ARC-011: restoring a backup
// from a retired owner epoch, with an older erasure watermark, or with tampered outer metadata
// remains quarantined rather than silently resurrecting deleted records or old effects.
func (s *Store) VerifyBackupRestoreEligibility(bkp ManagedBackup, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.validateAndDecryptBackupLocked(bkp, now)
	return err
}

func (s *Store) collectTombstonedKeysQueryLocked(queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
}) (map[string]bool, error) {
	tombstonedKeys := make(map[string]bool)
	tRows, tErr := queryer.Query(`SELECT kind, id FROM aggregates WHERE tombstoned = 1`)
	if tErr != nil {
		return nil, domain.NewError(domain.ErrStorageUnavailable, tErr.Error())
	}
	defer tRows.Close()
	for tRows.Next() {
		var k, id string
		if sErr := tRows.Scan(&k, &id); sErr != nil {
			return nil, domain.NewError(domain.ErrStorageUnavailable, sErr.Error())
		}
		tombstonedKeys[k+":"+id] = true
	}
	if rErr := tRows.Err(); rErr != nil {
		return nil, domain.NewError(domain.ErrStorageUnavailable, rErr.Error())
	}
	return tombstonedKeys, nil
}

// applyBackupRestorePlanLocked evaluates (when tx == nil, read-only rehearsal) or writes
// (when tx != nil, transactional restore) every surviving record and calendar import mapping
// while skipping any target blocked by durable erasure fences or tombstones.
func (s *Store) applyBackupRestorePlanLocked(
	tx *sql.Tx,
	sealed sealedManagedBackupPayload,
	tombstonedKeys map[string]bool,
	nowUTC time.Time,
) (int, int, error) {
	snap := sealed.Snapshot
	restored := 0
	skipped := 0

	isTargetFenced := func(key string) bool {
		_, fenced := s.erasedTargets[key]
		return fenced || tombstonedKeys[key]
	}

	restoreOne := func(kind, id string, rev int64, val any) error {
		key := kind + ":" + id
		if isTargetFenced(key) {
			skipped++
			return nil
		}
		if tx != nil {
			if err := s.putAggregateTx(tx, kind, id, rev, false, val, nowUTC); err != nil {
				return err
			}
		}
		restored++
		return nil
	}

	for _, tk := range snap.Tasks {
		if err := restoreOne("task", tk.ID, tk.Revision, tk); err != nil {
			return 0, 0, err
		}
	}
	for _, g := range snap.Goals {
		if err := restoreOne("goal", g.ID, g.Revision, g); err != nil {
			return 0, 0, err
		}
	}
	for _, ev := range snap.Events {
		if err := restoreOne("event", ev.ID, ev.Revision, ev); err != nil {
			return 0, 0, err
		}
	}
	for _, blk := range snap.Blocks {
		if err := restoreOne("block", blk.ID, blk.Revision, blk); err != nil {
			return 0, 0, err
		}
	}
	for _, cp := range snap.Checkpoints {
		if cp.TargetKind != "" && cp.TargetID != "" && isTargetFenced(cp.TargetKind+":"+cp.TargetID) {
			skipped++
			continue
		}
		if err := restoreOne("checkpoint", cp.ID, cp.Revision, cp); err != nil {
			return 0, 0, err
		}
	}
	for _, art := range snap.Artifacts {
		if err := restoreOne("artifact", art.ID, art.Revision, art); err != nil {
			return 0, 0, err
		}
	}
	for _, mem := range snap.Memories {
		if err := restoreOne("memory", mem.ID, mem.Revision, mem); err != nil {
			return 0, 0, err
		}
	}
	for i, rp := range snap.RejectedPriorities {
		rpID := rp.ID
		if rpID == "" {
			rpID = fmt.Sprintf("restored-rp-%d-%s", i, rp.ItemID)
		}
		if rp.ItemID != "" && (isTargetFenced("task:"+rp.ItemID) || isTargetFenced("event:"+rp.ItemID) || isTargetFenced("block:"+rp.ItemID)) {
			skipped++
			continue
		}
		if err := restoreOne("rejected_priority", rpID, 0, rp); err != nil {
			return 0, 0, err
		}
	}
	if snap.LatestProposal != nil {
		if err := restoreOne("proposal", snap.LatestProposal.ID, 0, *snap.LatestProposal); err != nil {
			return 0, 0, err
		}
	}

	// Preserve calendar import undo batches and duplicate-prevention fingerprints for
	// surviving records while dropping mappings whose target records were fenced/tombstoned.
	fencedSourceKeys := make(map[string]bool)
	for _, batch := range sealed.ImportBatches {
		survivingTasks := make([]string, 0, len(batch.CreatedTaskIDs))
		for _, tkID := range batch.CreatedTaskIDs {
			if !isTargetFenced("task:" + tkID) {
				survivingTasks = append(survivingTasks, tkID)
			}
		}
		survivingEvents := make([]string, 0, len(batch.CreatedEventIDs))
		for _, evID := range batch.CreatedEventIDs {
			if !isTargetFenced("event:" + evID) {
				survivingEvents = append(survivingEvents, evID)
			}
		}
		survivingSourceKeys := make([]string, 0, len(batch.CreatedSourceKeys))
		survivingKeyTargets := make(map[string]string, len(batch.SourceKeyTargets))
		for _, sk := range batch.CreatedSourceKeys {
			tgt := batch.SourceKeyTargets[sk]
			if tgt != "" && isTargetFenced(tgt) {
				fencedSourceKeys[sk] = true
				continue
			}
			survivingSourceKeys = append(survivingSourceKeys, sk)
			if tgt != "" {
				survivingKeyTargets[sk] = tgt
			}
		}
		hadCreated := len(batch.CreatedTaskIDs)+len(batch.CreatedEventIDs) > 0
		if !batch.Undone && hadCreated && len(survivingTasks)+len(survivingEvents) == 0 {
			continue
		}
		batch.CreatedTaskIDs = survivingTasks
		batch.CreatedEventIDs = survivingEvents
		batch.CreatedSourceKeys = survivingSourceKeys
		batch.SourceKeyTargets = survivingKeyTargets
		batchRev := int64(0)
		if batch.Undone {
			batchRev = 1
		}
		if tx != nil {
			if err := s.putAggregateTx(tx, "import_batch", batch.BatchID, batchRev, false, batch, nowUTC); err != nil {
				return 0, 0, err
			}
		}
	}

	if len(sealed.ImportFingerprints) > 0 && tx != nil {
		survivingFP := make(map[string]string, len(sealed.ImportFingerprints))
		for k, v := range sealed.ImportFingerprints {
			if !fencedSourceKeys[k] {
				survivingFP[k] = v
			}
		}
		if len(survivingFP) > 0 {
			if err := s.putAggregateTx(tx, "import_fingerprints", "global", 0, false, survivingFP, nowUTC); err != nil {
				return 0, 0, err
			}
		}
	}

	return restored, skipped, nil
}

// VerifyManagedBackupPreview validates AEAD-authenticated backup eligibility and computes
// the exact restore projection (surviving records, fenced skips, and active outbox writes
// that would be quarantined) completely read-only without discarding live outbox writes
// or live workspace state (PRV-017, ARC-011).
func (s *Store) VerifyManagedBackupPreview(bkp ManagedBackup, now time.Time) (BackupRestoreReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sealed, err := s.validateAndDecryptBackupLocked(bkp, now)
	if err != nil {
		return BackupRestoreReceipt{}, err
	}
	var activeOutbox int
	if qErr := s.db.QueryRow(`SELECT COUNT(*) FROM outbox_effects WHERE state IN ('queued', 'admitted')`).Scan(&activeOutbox); qErr != nil {
		return BackupRestoreReceipt{}, domain.NewError(domain.ErrStorageUnavailable, qErr.Error())
	}
	tombstonedKeys, err := s.collectTombstonedKeysQueryLocked(s.db)
	if err != nil {
		return BackupRestoreReceipt{}, err
	}
	nowUTC := now.UTC()
	restored, skipped, err := s.applyBackupRestorePlanLocked(nil, sealed, tombstonedKeys, nowUTC)
	if err != nil {
		return BackupRestoreReceipt{}, err
	}
	return BackupRestoreReceipt{
		BackupID:               sealed.BackupID,
		OwnerEpoch:             sealed.OwnerEpoch,
		ErasureWatermark:       sealed.ErasureWatermark,
		RestoredAggregates:     restored,
		SkippedFencedTargets:   skipped,
		QuarantinedOutboxCount: activeOutbox,
		RestoredAt:             nowUTC.Format(time.RFC3339),
		RehearsalOnly:          true,
	}, nil
}

// RestoreManagedBackup atomically restores an eligible encrypted backup inside one
// SQLite transaction while preserving all durable erasure fences/tombstones, advancing
// the local erasure watermark if the backup carries a newer watermark, restoring surviving
// calendar import mappings, and quarantining pending external outbox effects so provider
// writes or reminders never replay silently on restore (PRV-017, PRV-A11, ARC-011).
func (s *Store) RestoreManagedBackup(bkp ManagedBackup, now time.Time) (BackupRestoreReceipt, error) {
	started := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	sealed, err := s.validateAndDecryptBackupLocked(bkp, now)
	if err != nil {
		s.recordDiagnosticLocked("backup.restore", string(domain.CodeOf(err)), "v1", time.Since(started).Milliseconds(), now)
		return BackupRestoreReceipt{}, err
	}

	tx, txErr := s.db.Begin()
	if txErr != nil {
		return BackupRestoreReceipt{}, domain.NewError(domain.ErrStorageUnavailable, txErr.Error())
	}
	defer func() { _ = tx.Rollback() }()

	// Quarantine any queued or admitted outbox effects so restoring state never silently triggers external writes (ARC-011, PRV-017).
	qRes, qErr := tx.Exec(`UPDATE outbox_effects SET state = 'canceled', encrypted_payload = NULL WHERE state IN ('queued', 'admitted')`)
	if qErr != nil {
		return BackupRestoreReceipt{}, domain.NewError(domain.ErrStorageUnavailable, qErr.Error())
	}
	quarantinedCount, _ := qRes.RowsAffected()

	tombstonedKeys, err := s.collectTombstonedKeysQueryLocked(tx)
	if err != nil {
		return BackupRestoreReceipt{}, err
	}

	// Clear live non-tombstoned user domain & post-backup import metadata before restoring snapshot,
	// while preserving device-local quiet_policy so restore never unexpectedly un-quiets a device (NOT-010).
	if _, delErr := tx.Exec(`
		DELETE FROM aggregates
		WHERE tombstoned = 0
		  AND kind IN (
			'task', 'goal', 'event', 'block', 'checkpoint', 'artifact', 'memory',
			'rejected_priority', 'proposal', 'import_preview', 'import_batch', 'import_fingerprints'
		  )
	`); delErr != nil {
		return BackupRestoreReceipt{}, domain.NewError(domain.ErrStorageUnavailable, delErr.Error())
	}

	nowUTC := now.UTC()
	restored, skipped, err := s.applyBackupRestorePlanLocked(tx, sealed, tombstonedKeys, nowUTC)
	if err != nil {
		return BackupRestoreReceipt{}, err
	}

	// Advance durable erasure_generation watermark if the restored backup was exported at a higher generation (PRV-017).
	if sealed.ErasureWatermark > s.erasureGen {
		if _, mErr := tx.Exec(`
			INSERT INTO store_meta (key, int_val) VALUES ('erasure_generation', ?)
			ON CONFLICT(key) DO UPDATE SET int_val = excluded.int_val
		`, sealed.ErasureWatermark); mErr != nil {
			return BackupRestoreReceipt{}, domain.NewError(domain.ErrStorageUnavailable, mErr.Error())
		}
	}

	if err := tx.Commit(); err != nil {
		return BackupRestoreReceipt{}, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	if sealed.ErasureWatermark > s.erasureGen {
		s.erasureGen = sealed.ErasureWatermark
	}

	s.recordDiagnosticLocked("backup.restore", string(protocol.OutcomeCommitted), "v1", time.Since(started).Milliseconds(), nowUTC)

	return BackupRestoreReceipt{
		BackupID:               sealed.BackupID,
		OwnerEpoch:             sealed.OwnerEpoch,
		ErasureWatermark:       sealed.ErasureWatermark,
		RestoredAggregates:     restored,
		SkippedFencedTargets:   skipped,
		QuarantinedOutboxCount: int(quarantinedCount),
		RestoredAt:             nowUTC.Format(time.RFC3339),
	}, nil
}

// DiagnosticEvent holds strictly allowlisted, content-free operational telemetry (PRV-013).
type DiagnosticEvent struct {
	ID            string `json:"id"`
	OpType        string `json:"op_type"`
	OutcomeCode   string `json:"outcome_code"`
	PolicyVersion string `json:"policy_version"`
	DurationMs    int64  `json:"duration_ms"`
	CreatedAt     string `json:"created_at"`
	ExpiresAt     string `json:"expires_at"`
}

func (s *Store) recordDiagnosticLocked(opType, outcomeCode, policyVersion string, durationMs int64, now time.Time) {
	const maxRetention = 7 * 24 * time.Hour // PRV-009: at most 7 days
	_, _ = s.db.Exec(`
		INSERT INTO diagnostics_log (id, op_type, outcome_code, policy_version, duration_ms, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, uuid.NewString(), opType, outcomeCode, policyVersion, durationMs,
		now.UTC().Format(time.RFC3339), now.UTC().Add(maxRetention).Format(time.RFC3339))
}

// ListAndPurgeDiagnostics purges expired diagnostic rows (> 7 days) and returns
// remaining content-free allowlisted records (PRV-009, PRV-013).
func (s *Store) ListAndPurgeDiagnostics(now time.Time) ([]DiagnosticEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	nowStr := now.UTC().Format(time.RFC3339)
	_, _ = s.db.Exec(`DELETE FROM diagnostics_log WHERE expires_at <= ?`, nowStr)

	rows, err := s.db.Query(`
		SELECT id, op_type, outcome_code, policy_version, duration_ms, created_at, expires_at
		FROM diagnostics_log ORDER BY created_at DESC LIMIT 50
	`)
	if err != nil {
		return nil, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	defer rows.Close()
	out := make([]DiagnosticEvent, 0)
	for rows.Next() {
		var ev DiagnosticEvent
		if err := rows.Scan(&ev.ID, &ev.OpType, &ev.OutcomeCode, &ev.PolicyVersion, &ev.DurationMs, &ev.CreatedAt, &ev.ExpiresAt); err == nil {
			out = append(out, ev)
		}
	}
	return out, nil
}
