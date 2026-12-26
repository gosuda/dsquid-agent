package store

import (
	"database/sql"
	"encoding/json"
	"strconv"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/planning"
	"github.com/gosuda/dsquid-agent/internal/protocol"
)

func (s *Store) requireAbsentTx(tx *sql.Tx, kind, id string) error {
	var rev int64
	var tombstoned int
	err := tx.QueryRow(`SELECT revision, tombstoned FROM aggregates WHERE kind = ? AND id = ?`, kind, id).Scan(&rev, &tombstoned)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	return domain.NewError(domain.ErrAlreadyExists, "aggregate ID already exists or was tombstoned in current epoch")
}

func (s *Store) loadAggregateAtRevisionTx(tx *sql.Tx, kind, id string, expectedRev int64, out any) error {
	var rev int64
	var tombstoned int
	var ct []byte
	err := tx.QueryRow(`SELECT revision, tombstoned, ciphertext FROM aggregates WHERE kind = ? AND id = ?`, kind, id).Scan(&rev, &tombstoned, &ct)
	if err == sql.ErrNoRows || tombstoned == 1 {
		return domain.NewError(domain.ErrNotFound, kind+" not found")
	}
	if err != nil {
		return domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	if rev != expectedRev {
		return domain.NewError(domain.ErrRevisionConflict, "expected revision does not match current owner revision")
	}
	return s.vault.DecryptJSON(kind+":"+id, ct, out)
}

func (s *Store) loadAggregateAnyRevisionTx(tx *sql.Tx, kind, id string, out any) error {
	var tombstoned int
	var ct []byte
	err := tx.QueryRow(`SELECT tombstoned, ciphertext FROM aggregates WHERE kind = ? AND id = ?`, kind, id).Scan(&tombstoned, &ct)
	if err == sql.ErrNoRows || tombstoned == 1 {
		return domain.NewError(domain.ErrNotFound, kind+" not found")
	}
	if err != nil {
		return domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	return s.vault.DecryptJSON(kind+":"+id, ct, out)
}

func (s *Store) putAggregateTx(tx *sql.Tx, kind, id string, rev int64, tombstoned bool, val any, now time.Time) error {
	ct, err := s.vault.EncryptJSON(kind+":"+id, val)
	if err != nil {
		return err
	}
	tombInt := 0
	if tombstoned {
		tombInt = 1
	}
	_, err = tx.Exec(`
		INSERT INTO aggregates (kind, id, revision, tombstoned, ciphertext, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(kind, id) DO UPDATE SET
			revision = excluded.revision,
			tombstoned = excluded.tombstoned,
			ciphertext = excluded.ciphertext,
			updated_at = excluded.updated_at
	`, kind, id, rev, tombInt, ct, now.Format(time.RFC3339))
	if err != nil {
		return domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	return nil
}

func (s *Store) insertOutboxTx(tx *sql.Tx, id, aggID, kind string, payload any, now time.Time) error {
	ct, err := s.vault.EncryptJSON("outbox:"+id, payload)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`
		INSERT INTO outbox_effects (id, aggregate_id, kind, state, encrypted_payload, created_at)
		VALUES (?, ?, ?, 'queued', ?, ?)
	`, id, aggID, kind, ct, now.Format(time.RFC3339))
	if err != nil {
		return domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	return nil
}

func (s *Store) loadDependencyGraphTx(tx *sql.Tx) (map[string][]string, error) {
	tasks, err := loadAllOfKindTx[domain.Task](s, tx, "task")
	if err != nil {
		return nil, err
	}
	graph := make(map[string][]string, len(tasks))
	for _, tk := range tasks {
		graph[tk.ID] = tk.Dependencies
	}
	return graph, nil
}

func loadAllOfKindTx[T any](s *Store, tx *sql.Tx, kind string) ([]T, error) {
	// Order by rowid ASC so in-place updates (ON CONFLICT DO UPDATE) never jump rows
	// visually across second boundaries, preserving spatial predictability (UX-001).
	rows, err := tx.Query(`SELECT id, ciphertext FROM aggregates WHERE kind = ? AND tombstoned = 0 ORDER BY rowid ASC`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]T, 0)
	for rows.Next() {
		var id string
		var ct []byte
		if err := rows.Scan(&id, &ct); err != nil {
			return nil, err
		}
		var item T
		if err := s.vault.DecryptJSON(kind+":"+id, ct, &item); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// IsFreshEmptyWorkspace reports whether the vault has zero domain aggregate rows
// (including tombstones), zero erasure fences, and remains at initial epoch/generation 1.
// Used by CLI/TUI/GUI entrypoints so synthetic demo seeding runs strictly on a
// brand-new empty vault and never re-runs after user deletions or scoped erasures.
func (s *Store) IsFreshEmptyWorkspace() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeEpoch > 1 || s.erasureGen > 1 || len(s.erasedTargets) > 0 {
		return false, nil
	}
	var aggCount, fenceCount int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM aggregates WHERE kind != 'quiet_policy'`).Scan(&aggCount); err != nil {
		return false, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM erasure_fences`).Scan(&fenceCount); err != nil {
		return false, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	return aggCount == 0 && fenceCount == 0, nil
}

// Snapshot reads a consistent decrypted view of all canonical and local device state.
// Fails closed immediately when strict key lock is active, even if zero rows exist (PRV-008).
func (s *Store) Snapshot() (Snapshot, error) {
	if s.vault.IsLocked() {
		return Snapshot{}, domain.NewError(domain.ErrStorageUnavailable, "content key is locked; refusing content access (PRV-008)")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		return Snapshot{}, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	defer func() { _ = tx.Rollback() }()

	return s.snapshotLockedTx(tx)
}

func (s *Store) snapshotLockedTx(tx *sql.Tx) (Snapshot, error) {
	tasks, err := loadAllOfKindTx[domain.Task](s, tx, "task")
	if err != nil {
		return Snapshot{}, err
	}
	goals, err := loadAllOfKindTx[domain.Goal](s, tx, "goal")
	if err != nil {
		return Snapshot{}, err
	}
	events, err := loadAllOfKindTx[domain.CalendarEvent](s, tx, "event")
	if err != nil {
		return Snapshot{}, err
	}
	blocks, err := loadAllOfKindTx[domain.TimeBlock](s, tx, "block")
	if err != nil {
		return Snapshot{}, err
	}
	checkpoints, err := loadAllOfKindTx[domain.Checkpoint](s, tx, "checkpoint")
	if err != nil {
		return Snapshot{}, err
	}
	artifacts, err := loadAllOfKindTx[domain.Artifact](s, tx, "artifact")
	if err != nil {
		return Snapshot{}, err
	}
	memories, err := loadAllOfKindTx[domain.MemoryFact](s, tx, "memory")
	if err != nil {
		return Snapshot{}, err
	}
	rejs, err := loadAllOfKindTx[domain.RejectedPriority](s, tx, "rejected_priority")
	if err != nil {
		return Snapshot{}, err
	}
	props, err := loadAllOfKindTx[planning.ReplanProposal](s, tx, "proposal")
	if err != nil {
		return Snapshot{}, err
	}
	var latestProp *planning.ReplanProposal
	if len(props) > 0 {
		p := props[len(props)-1]
		latestProp = &p
	}

	outboxRows, err := tx.Query(`SELECT id, aggregate_id, kind, state, created_at FROM outbox_effects ORDER BY rowid DESC LIMIT 20`)
	if err != nil {
		return Snapshot{}, err
	}
	defer outboxRows.Close()
	outbox := make([]OutboxEffect, 0)
	for outboxRows.Next() {
		var ef OutboxEffect
		if err := outboxRows.Scan(&ef.ID, &ef.AggregateID, &ef.Kind, &ef.State, &ef.CreatedAt); err == nil {
			outbox = append(outbox, ef)
		}
	}

	return Snapshot{
		OwnerEpoch:         s.activeEpoch,
		ErasureGeneration:  s.erasureGen,
		Tasks:              tasks,
		Goals:              goals,
		Events:             events,
		Blocks:             blocks,
		Checkpoints:        checkpoints,
		Artifacts:          artifacts,
		Memories:           memories,
		RejectedPriorities: rejs,
		LatestProposal:     latestProp,
		ActiveFocus:        s.focusMgr.Active(),
		SupportPacks:       s.supportCat.AvailablePacks(),
		SupportExclusions:  s.supportCat.Exclusions(),
		SupportPlayback:    s.supportCat.CurrentPlayback(),
		QuietPolicy:        s.notifyEng.Quiet(),
		Outbox:             outbox,
		AIStatus:           s.aiStatus,
	}, nil
}

// SeedSyntheticDemo populates realistic, synthetic neurodivergent-friendly items
// (zero personal history or health diagnosis per AGENTS.md and PROD-002).
func (s *Store) SeedSyntheticDemo() {
	auth := protocol.AuthContext{PrincipalScope: "owner:local", DeviceID: "linux-host", OwnerEpoch: s.ActiveEpoch(), LocalOwner: true}
	cmds := []string{
		`{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000000001","idempotency_key":"20000000-0000-4000-8000-000000000001","operation":"task.create","target":{"kind":"task","id":"30000000-0000-4000-8000-000000000001"},"precondition":{"kind":"absent"},"payload":{"title":"Review cognitive accessibility checklist for Plans list view","next_action":"Open keyboard tab-order notes and check 3 table rows","context":"Deep craft","min_minutes":25,"max_minutes":45,"deadline_date":"2026-12-25"}}`,
		`{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000000002","idempotency_key":"20000000-0000-4000-8000-000000000002","operation":"task.ready","target":{"kind":"task","id":"30000000-0000-4000-8000-000000000001"},"precondition":{"kind":"revision","revision":0},"payload":{}}`,
		`{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000000003","idempotency_key":"20000000-0000-4000-8000-000000000003","operation":"task.create","target":{"kind":"task","id":"30000000-0000-4000-8000-000000000002"},"precondition":{"kind":"absent"},"payload":{"title":"Export iCalendar compatibility archive rehearsal","next_action":"Run dry-run export preview and check fidelity report","context":"Low friction","min_minutes":15,"max_minutes":30}}`,
		`{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000000004","idempotency_key":"20000000-0000-4000-8000-000000000004","operation":"task.create","target":{"kind":"task","id":"30000000-0000-4000-8000-000000000003"},"precondition":{"kind":"absent"},"payload":{"title":"Pick up warm desk lamp bulb on walk","next_action":"Check 2700K matte frosted bulb socket size","context":"Errand"}}`,
		`{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000000005","idempotency_key":"20000000-0000-4000-8000-000000000005","operation":"event.create","target":{"kind":"event","id":"40000000-0000-4000-8000-000000000001"},"precondition":{"kind":"absent"},"payload":{"title":"Design pairing with Seongsu studio","start_at":"2026-12-25T14:00:00+09:00","end_at":"2026-12-25T15:00:00+09:00","zone":"Asia/Seoul","location":"Online · Audio-only option agreed","private_prep_notes":"Keep camera optional; 15m quiet transition block before and 25m decompression after","source":"google_calendar","organizer_self":false,"attendee_status":"accepted"}}`,
		`{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000000006","idempotency_key":"20000000-0000-4000-8000-000000000006","operation":"block.create","target":{"kind":"block","id":"50000000-0000-4000-8000-000000000001"},"precondition":{"kind":"absent"},"payload":{"title":"Accessibility checklist work block","role":"work","start_at":"2026-12-25T10:00:00+09:00","end_at":"2026-12-25T11:00:00+09:00","zone":"Asia/Seoul","flexible":true,"task_id":"30000000-0000-4000-8000-000000000001"}}`,
		`{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000000007","idempotency_key":"20000000-0000-4000-8000-000000000007","operation":"block.create","target":{"kind":"block","id":"50000000-0000-4000-8000-000000000002"},"precondition":{"kind":"absent"},"payload":{"title":"Prep & sensory transition before pairing","role":"preparation","start_at":"2026-12-25T13:45:00+09:00","end_at":"2026-12-25T14:00:00+09:00","zone":"Asia/Seoul","flexible":false,"pinned":true,"linked_event_id":"40000000-0000-4000-8000-000000000001"}}`,
		`{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000000008","idempotency_key":"20000000-0000-4000-8000-000000000008","operation":"block.create","target":{"kind":"block","id":"50000000-0000-4000-8000-000000000003"},"precondition":{"kind":"absent"},"payload":{"title":"Protected post-meeting recovery & tea","role":"recovery","start_at":"2026-12-25T15:00:00+09:00","end_at":"2026-12-25T15:30:00+09:00","zone":"Asia/Seoul","flexible":false,"protected":true,"linked_event_id":"40000000-0000-4000-8000-000000000001"}}`,
		`{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000000009","idempotency_key":"20000000-0000-4000-8000-000000000009","operation":"block.create","target":{"kind":"block","id":"50000000-0000-4000-8000-000000000004"},"precondition":{"kind":"absent"},"payload":{"title":"iCalendar export rehearsal reservation","role":"work","start_at":"2026-12-25T16:00:00+09:00","end_at":"2026-12-25T16:45:00+09:00","zone":"Asia/Seoul","flexible":true,"task_id":"30000000-0000-4000-8000-000000000002"}}`,
		`{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000000010","idempotency_key":"20000000-0000-4000-8000-000000000010","operation":"goal.create","target":{"kind":"goal","id":"60000000-0000-4000-8000-000000000001"},"precondition":{"kind":"absent"},"payload":{"title":"Replace daily calendar & task friction with calm local ownership","direction":"Sustainable personal tooling","definition_of_enough":"All everyday tasks, transitions, and exits work smoothly without model dependence","review_date":"2027-01-15"}}`,
		`{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000000011","idempotency_key":"20000000-0000-4000-8000-000000000011","operation":"checkpoint.save","target":{"kind":"checkpoint","id":"70000000-0000-4000-8000-000000000001"},"precondition":{"kind":"absent"},"payload":{"target_kind":"task","target_id":"30000000-0000-4000-8000-000000000001","accepted_text":"Verified Day and Week keyboard focus rings; List view recurrence scope selector is next.","next_concrete_action":"Test keyboard Enter/Space on List view recurrence badge"}}`,
		`{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000000012","idempotency_key":"20000000-0000-4000-8000-000000000012","operation":"artifact.save","target":{"kind":"artifact","id":"80000000-0000-4000-8000-000000000001"},"precondition":{"kind":"absent"},"payload":{"kind":"brief","title":"Cognitive Accessibility & Low-Sensory Schedule Brief","body":"1. Separate deadlines, fixed appointments, and flexible work reservations so moving a work block never alters a real promise.\n2. Keep unallocated hours visually calm rather than portraying open space as unscheduled debt.\n3. Honor requested involvement (Hint vs Critique vs Guided Practice vs Finished Draft) without quizzes or tapered support.","involvement":"finished_artifact"}}`,
		`{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000000013","idempotency_key":"20000000-0000-4000-8000-000000000013","operation":"memory.save","target":{"kind":"memory","id":"90000000-0000-4000-8000-000000000001"},"precondition":{"kind":"absent"},"payload":{"statement":"Keep 25–30m protected quiet decompression after external meetings","source":"Explicit preference set by you","purpose":"Schedule buffer template"}}`,
	}
	for _, raw := range cmds {
		_ = s.Dispatch(auth, []byte(raw))
	}
}

func rejectedReply(cmdID string, err error) protocol.CommandReply {
	de, ok := err.(*domain.DomainError)
	if !ok {
		de = domain.NewError(domain.ErrInvalidInput, err.Error())
	}
	return protocol.CommandReply{
		SchemaVersion: protocol.SchemaVersionV1,
		CommandID:     cmdID,
		Outcome:       protocol.OutcomeRejected,
		Error:         de,
	}
}

func extractFallbackCommandID(raw []byte) string {
	var partial struct {
		CommandID string `json:"command_id"`
	}
	_ = json.Unmarshal(raw, &partial)
	if partial.CommandID == "" {
		return "00000000-0000-0000-0000-000000000000"
	}
	return partial.CommandID
}

func strField(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return v
}

func defaultStr(val, fallback string) string {
	if val == "" {
		return fallback
	}
	return val
}

func extractIntField(m map[string]any, key string, fallback int) (int, bool) {
	raw, ok := m[key]
	if !ok {
		return fallback, false
	}
	switch v := raw.(type) {
	case json.Number:
		i, err := strconv.Atoi(v.String())
		if err == nil {
			return i, true
		}
	case float64:
		return int(v), true
	case int:
		return v, true
	}
	return fallback, false
}
