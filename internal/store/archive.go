package store

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/gosuda/dsquid-agent/internal/calendar"
	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/protocol"
)

// PortableArchive represents Agenda's complete, non-lock-in departure archive
// containing all user-owned meaning while quarantining live secrets and queued
// external effects (PROD-006, CAL-018, PRV-019).
type PortableArchive struct {
	ArchiveFormatVersion string                `json:"archive_format_version"`
	ExportedAt           string                `json:"exported_at"`
	OriginOwnerEpoch     int64                 `json:"origin_owner_epoch"`
	QuarantinedEffects   int                   `json:"quarantined_effects"`
	LiveSecretsIncluded  bool                  `json:"live_secrets_included"` // Always false (PRV-019)
	Snapshot             Snapshot              `json:"snapshot"`
	ICSExport            calendar.ExportResult `json:"ics_export"`
	FidelityLimits       []string              `json:"fidelity_limits"`
}

// ImportBatchReceipt records an undoable local import batch before external publication (DOM-013, CAL-017).
type ImportBatchReceipt struct {
	BatchID           string            `json:"batch_id"`
	PreviewID         string            `json:"preview_id"`
	ImportSourceID    string            `json:"import_source_id"`
	CreatedTaskIDs    []string          `json:"created_task_ids"`
	CreatedEventIDs   []string          `json:"created_event_ids"`
	CreatedSourceKeys []string          `json:"created_source_keys,omitempty"`
	SourceKeyTargets  map[string]string `json:"source_key_targets,omitempty"`
	Published         bool              `json:"published"`
	Undone            bool              `json:"undone"`
	CommittedAt       string            `json:"committed_at"`
}

// BuildPortableArchive exports a complete, human-readable JSON + RFC 5545 .ics
// departure archive with zero live credentials and explicit effect quarantine metadata (PRV-019).
func (s *Store) BuildPortableArchive(genericBusyOnly bool) (PortableArchive, error) {
	snap, err := s.Snapshot()
	if err != nil {
		return PortableArchive{}, err
	}
	now := time.Now().UTC()
	icsRes := calendar.ExportICS(snap.Events, snap.Tasks, snap.Blocks, genericBusyOnly, now)

	// Quarantine pending outbox items so restoring an archive never silently replays provider mutations (CAL-018, PRV-019).
	quarantined := len(snap.Outbox)
	snap.Outbox = nil

	return PortableArchive{
		ArchiveFormatVersion: "agenda-archive-v1",
		ExportedAt:           now.Format(time.RFC3339),
		OriginOwnerEpoch:     snap.OwnerEpoch,
		QuarantinedEffects:   quarantined,
		LiveSecretsIncluded:  false,
		Snapshot:             snap,
		ICSExport:            icsRes,
		FidelityLimits: []string{
			"Live OAuth tokens and SQLite master keys are excluded from portable archives (PRV-019).",
			"Queued provider writes are quarantined on export and never execute automatically on restore (CAL-018).",
			"External provider server copies remain governed by that provider's retention settings.",
		},
	}, nil
}

// PreviewICSImport generates and stores an encrypted import preview in the local store (API-012, CAL-017).
func (s *Store) PreviewICSImport(importSourceID string, rawICS []byte) (*calendar.ImportPreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return nil, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	defer func() { _ = tx.Rollback() }()

	existingKeys, err := s.loadImportedSourceFingerprintsTx(tx)
	if err != nil {
		return nil, err
	}
	previewID := uuid.NewString()
	prev, err := calendar.PreviewICS(previewID, importSourceID, rawICS, existingKeys)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if err := s.putAggregateTx(tx, "import_preview", prev.PreviewID, 0, false, prev, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	return prev, nil
}

// CommitICSImport commits mapped records from a stored ImportPreview in one atomic
// transaction without sending invitations or queuing external provider writes,
// returning an undoable ImportBatchReceipt (CAL-017, DOM-013).
func (s *Store) CommitICSImport(auth protocol.AuthContext, previewID, expectedDigest string) (*ImportBatchReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if auth.PrincipalScope == "" {
		return nil, domain.NewError(domain.ErrUnauthenticated, "unauthenticated import commit")
	}
	if s.retired[auth.OwnerEpoch] || auth.OwnerEpoch != s.activeEpoch {
		return nil, domain.NewError(domain.ErrEpochRetired, "retired owner epoch")
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	defer func() { _ = tx.Rollback() }()

	var prev calendar.ImportPreview
	if err := s.loadAggregateAnyRevisionTx(tx, "import_preview", previewID, &prev); err != nil {
		return nil, err
	}
	if expectedDigest != "" && prev.SourceDigest != expectedDigest {
		return nil, domain.NewError(domain.ErrIdempotencyConflict, "import preview digest mismatch")
	}

	now := time.Now().UTC()
	batch := &ImportBatchReceipt{
		BatchID:           uuid.NewString(),
		PreviewID:         prev.PreviewID,
		ImportSourceID:    prev.ImportSourceID,
		CreatedTaskIDs:    make([]string, 0),
		CreatedEventIDs:   make([]string, 0),
		CreatedSourceKeys: make([]string, 0),
		SourceKeyTargets:  make(map[string]string),
		Published:         false,
		Undone:            false,
		CommittedAt:       now.Format(time.RFC3339),
	}

	fingerprints, err := s.loadImportedSourceFingerprintsTx(tx)
	if err != nil {
		return nil, err
	}

	for _, entry := range prev.Entries {
		if entry.Status != calendar.ImportStatusMapped {
			continue
		}
		if _, already := fingerprints[entry.StableSourceKey]; already {
			continue
		}
		newID := uuid.NewString()
		if entry.Component == "VTODO" {
			tk := domain.Task{
				ID:                newID,
				Revision:          0,
				Title:             entry.Title,
				State:             domain.TaskInbox,
				CreationReceiptID: "import:" + batch.BatchID,
				CreatedAt:         now,
				UpdatedAt:         now,
			}
			if entry.EndValue != "" && len(entry.EndValue) == 10 {
				tk.Deadline = &domain.DeadlineValue{Kind: "date", Date: entry.EndValue}
			}
			if err := s.putAggregateTx(tx, "task", tk.ID, 0, false, tk, now); err != nil {
				return nil, err
			}
			batch.CreatedTaskIDs = append(batch.CreatedTaskIDs, tk.ID)
			batch.SourceKeyTargets[entry.StableSourceKey] = "task:" + tk.ID
		} else {
			zone := entry.Zone
			if zone == "" {
				zone = "UTC"
			}
			ev := domain.CalendarEvent{
				ID:            newID,
				Revision:      0,
				CalendarID:    "cal-imported",
				Title:         entry.Title,
				AllDay:        entry.StartKind == calendar.KindDate,
				StartAt:       entry.StartValue,
				EndAt:         defaultStr(entry.EndValue, entry.StartValue),
				Zone:          zone,
				Availability:  "busy",
				Visibility:    "default",
				OrganizerSelf: true,
				Source:        "native", // Local import stays unpublished until explicit publication (CAL-017)
				SourceState:   domain.EventNativeConfirmed,
				UpdatedAt:     now,
			}
			if err := s.putAggregateTx(tx, "event", ev.ID, 0, false, ev, now); err != nil {
				return nil, err
			}
			batch.CreatedEventIDs = append(batch.CreatedEventIDs, ev.ID)
			batch.SourceKeyTargets[entry.StableSourceKey] = "event:" + ev.ID
		}
		fingerprints[entry.StableSourceKey] = entry.Title + "|" + entry.StartValue + "|" + entry.EndValue
		batch.CreatedSourceKeys = append(batch.CreatedSourceKeys, entry.StableSourceKey)
	}

	if err := s.putAggregateTx(tx, "import_fingerprints", "global", 0, false, fingerprints, now); err != nil {
		return nil, err
	}
	if err := s.putAggregateTx(tx, "import_batch", batch.BatchID, 0, false, batch, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	return batch, nil
}

// UndoICSImportBatch compensates a local import batch before publication, checking
// that every imported item is still at revision 0 so later user edits are never
// silently overwritten, and removes the batch's source fingerprints so the stream
// can be re-previewed and re-imported later (DOM-013, CAL-017).
func (s *Store) UndoICSImportBatch(batchID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	defer func() { _ = tx.Rollback() }()

	var batch ImportBatchReceipt
	if err := s.loadAggregateAnyRevisionTx(tx, "import_batch", batchID, &batch); err != nil {
		return err
	}
	if batch.Published {
		return domain.NewError(domain.ErrStateConflict, "published import batch cannot be undone via local batch removal")
	}
	if batch.Undone {
		return nil
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	for _, tkID := range batch.CreatedTaskIDs {
		var tk domain.Task
		if err := s.loadAggregateAtRevisionTx(tx, "task", tkID, 0, &tk); err != nil {
			return err // Fails with revision_conflict if user edited the task after import (DOM-013)!
		}
		if _, err := tx.Exec(`UPDATE aggregates SET revision = 1, tombstoned = 1, ciphertext = NULL, updated_at = ? WHERE kind = 'task' AND id = ?`, nowStr, tkID); err != nil {
			return domain.NewError(domain.ErrStorageUnavailable, err.Error())
		}
	}
	for _, evID := range batch.CreatedEventIDs {
		var ev domain.CalendarEvent
		if err := s.loadAggregateAtRevisionTx(tx, "event", evID, 0, &ev); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE aggregates SET revision = 1, tombstoned = 1, ciphertext = NULL, updated_at = ? WHERE kind = 'event' AND id = ?`, nowStr, evID); err != nil {
			return domain.NewError(domain.ErrStorageUnavailable, err.Error())
		}
	}

	if len(batch.CreatedSourceKeys) > 0 {
		fingerprints, err := s.loadImportedSourceFingerprintsTx(tx)
		if err != nil {
			return err
		}
		for _, k := range batch.CreatedSourceKeys {
			delete(fingerprints, k)
		}
		if err := s.putAggregateTx(tx, "import_fingerprints", "global", 0, false, fingerprints, now); err != nil {
			return err
		}
	}

	batch.Undone = true
	if err := s.putAggregateTx(tx, "import_batch", batch.BatchID, 1, false, batch, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) loadImportedSourceFingerprintsTx(tx *sql.Tx) (map[string]string, error) {
	var ct []byte
	err := tx.QueryRow(`SELECT ciphertext FROM aggregates WHERE kind = 'import_fingerprints' AND id = 'global' AND tombstoned = 0`).Scan(&ct)
	if err == sql.ErrNoRows {
		return make(map[string]string), nil
	}
	if err != nil {
		return nil, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	var m map[string]string
	if err := json.Unmarshal([]byte("{}"), &m); err != nil {
		m = make(map[string]string)
	}
	if err := s.vault.DecryptJSON("import_fingerprints:global", ct, &m); err != nil {
		return nil, err
	}
	return m, nil
}
