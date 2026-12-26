// Package store implements Agenda's authoritative SQLite domain store with
// authenticated AES-256-GCM payload encryption before SQLite/WAL writes,
// serialized revisioned command transactions, HMAC-SHA-256 replay fences,
// receipt-body erasure without re-execution, erasure generations, allowlisted
// diagnostics, and outbox effect records
// (ARC-001, ARC-004, DOM-010..DOM-014, API-005..API-008, PRV-001..PRV-020).
package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/focus"
	"github.com/gosuda/dsquid-agent/internal/notify"
	"github.com/gosuda/dsquid-agent/internal/planning"
	"github.com/gosuda/dsquid-agent/internal/protocol"
	"github.com/gosuda/dsquid-agent/internal/support"
	_ "modernc.org/sqlite"
)

// EnvelopeVault performs authenticated AES-256-GCM encryption so SQLite pages
// and WAL frames never receive plaintext personal payloads (PRV-007, PRV-008).
type EnvelopeVault struct {
	mu     sync.RWMutex
	locked bool
	aead   cipher.AEAD
	keyID  string
}

// NewEnvelopeVault constructs an AES-256-GCM content vault from a 32-byte master key.
func NewEnvelopeVault(key []byte, keyID string) (*EnvelopeVault, error) {
	if len(key) != 32 {
		return nil, domain.NewError(domain.ErrStorageUnavailable, "AES-256-GCM vault requires an exact 32-byte content key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, domain.NewError(domain.ErrStorageUnavailable, "failed to initialize AES cipher")
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, domain.NewError(domain.ErrStorageUnavailable, "failed to initialize GCM mode")
	}
	if keyID == "" {
		keyID = "v1"
	}
	return &EnvelopeVault{aead: aead, keyID: keyID}, nil
}

// SetLocked toggles strict-lock content withholding (PRV-008). When locked,
// decrypt/encrypt fail closed without falling back to plaintext.
func (v *EnvelopeVault) SetLocked(locked bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.locked = locked
}

// IsLocked reports whether the content key is currently withheld.
func (v *EnvelopeVault) IsLocked() bool {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.locked
}

func (v *EnvelopeVault) EncryptJSON(aad string, payload any) ([]byte, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if v.locked || v.aead == nil {
		return nil, domain.NewError(domain.ErrStorageUnavailable, "content key is locked; refusing plaintext fallback")
	}
	plain, err := json.Marshal(payload)
	if err != nil {
		return nil, domain.NewError(domain.ErrInvalidInput, "failed to serialize encrypted record")
	}
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, domain.NewError(domain.ErrStorageUnavailable, "entropy unavailable for encryption nonce")
	}
	ct := v.aead.Seal(nonce, nonce, plain, []byte(v.keyID+"|"+aad))
	return ct, nil
}

func (v *EnvelopeVault) DecryptJSON(aad string, blob []byte, out any) error {
	v.mu.RLock()
	defer v.mu.RUnlock()
	if v.locked || v.aead == nil {
		return domain.NewError(domain.ErrStorageUnavailable, "content key is locked")
	}
	ns := v.aead.NonceSize()
	if len(blob) < ns {
		return domain.NewError(domain.ErrStorageUnavailable, "corrupted encrypted envelope")
	}
	plain, err := v.aead.Open(nil, blob[:ns], blob[ns:], []byte(v.keyID+"|"+aad))
	if err != nil {
		return domain.NewError(domain.ErrStorageUnavailable, "authenticated decryption failed")
	}
	return json.Unmarshal(plain, out)
}

// OutboxEffect tracks an external side effect separately from local commit (DOM-012, CAL-012).
type OutboxEffect struct {
	ID          string `json:"id"`
	AggregateID string `json:"aggregate_id"`
	Kind        string `json:"kind"`
	State       string `json:"state"` // "queued" | "admitted" | "confirmed" | "conflict" | "unknown" | "canceled"
	CreatedAt   string `json:"created_at"`
}

// Snapshot bundles a clean, read-only projection of Agenda's state for TUI, Gio GUI, and Web.
type Snapshot struct {
	OwnerEpoch         int64                     `json:"owner_epoch"`
	ErasureGeneration  int64                     `json:"erasure_generation"`
	Tasks              []domain.Task             `json:"tasks"`
	Goals              []domain.Goal             `json:"goals"`
	Events             []domain.CalendarEvent    `json:"events"`
	Blocks             []domain.TimeBlock        `json:"blocks"`
	Checkpoints        []domain.Checkpoint       `json:"checkpoints"`
	Artifacts          []domain.Artifact         `json:"artifacts"`
	Memories           []domain.MemoryFact       `json:"memories"`
	RejectedPriorities []domain.RejectedPriority `json:"rejected_priority_records"`
	LatestProposal     *planning.ReplanProposal  `json:"latest_proposal,omitempty"`
	ActiveFocus        *focus.Session            `json:"active_focus,omitempty"`
	SupportPacks       []support.Pack            `json:"support_packs"`
	SupportExclusions  []support.Modality        `json:"support_exclusions"`
	SupportPlayback    *support.ActivePlayback   `json:"support_playback,omitempty"`
	QuietPolicy        notify.QuietPolicy        `json:"quiet_policy"`
	Outbox             []OutboxEffect            `json:"outbox"`
	AIStatus           string                    `json:"ai_status"`
}

// Store owns the transactional SQLite database and device-local Mindful/Support/Notify subsystems.
type Store struct {
	mu            sync.Mutex
	db            *sql.DB
	vault         *EnvelopeVault
	epochKey      []byte
	activeEpoch   int64
	erasureGen    int64
	bundleRev     int64
	retired       map[int64]bool
	erasedTargets map[string]int64
	focusMgr      *focus.Manager
	supportCat    *support.Catalog
	notifyEng     *notify.Engine
	aiStatus      string
}

// Open initializes or opens a SQLite store (pass ":memory:" for ephemeral/test runs)
// and reloads durable owner-epoch watermarks, bundle revisions, quiet policies, and erasure fences.
func Open(dsn string, contentKey, epochHMACKey []byte, deviceID string, clk focus.MonotonicClock) (*Store, error) {
	if len(contentKey) == 0 {
		contentKey = make([]byte, 32)
		_, _ = io.ReadFull(rand.Reader, contentKey)
	}
	if len(epochHMACKey) == 0 {
		epochHMACKey = make([]byte, 32)
		_, _ = io.ReadFull(rand.Reader, epochHMACKey)
	}
	vault, err := NewEnvelopeVault(contentKey, "v1")
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	db.SetMaxOpenConns(1) // Serialized owner transactions (DOM-010, API-005)

	s := &Store{
		db:            db,
		vault:         vault,
		epochKey:      epochHMACKey,
		activeEpoch:   1,
		erasureGen:    1,
		bundleRev:     0,
		retired:       make(map[int64]bool),
		erasedTargets: make(map[string]int64),
		focusMgr:      focus.NewManager(deviceID, clk),
		supportCat:    support.NewDefaultCatalog(),
		notifyEng:     notify.NewEngine(),
		aiStatus:      "Manual Core Active · Dalgona agentPolicyV1 Ready (Voluntary)",
	}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.reloadPersistentState(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Vault() *EnvelopeVault     { return s.vault }
func (s *Store) Focus() *focus.Manager     { return s.focusMgr }
func (s *Store) Support() *support.Catalog { return s.supportCat }
func (s *Store) Notify() *notify.Engine    { return s.notifyEng }
func (s *Store) ActiveEpoch() int64        { s.mu.Lock(); defer s.mu.Unlock(); return s.activeEpoch }
func (s *Store) EpochHMACKey() []byte      { s.mu.Lock(); defer s.mu.Unlock(); return append([]byte(nil), s.epochKey...) }
func (s *Store) ErasureGeneration() int64  { s.mu.Lock(); defer s.mu.Unlock(); return s.erasureGen }

// NextBundleRevision increments and persists a strictly monotonic paired-device
// schedule bundle revision in SQLite so process restarts never replay older bundle
// revisions under the same owner epoch (NOT-011).
func (s *Store) NextBundleRevision() (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var next int64
	if err := s.db.QueryRow(`
		INSERT INTO store_meta (key, int_val) VALUES ('bundle_revision', 1)
		ON CONFLICT(key) DO UPDATE SET int_val = store_meta.int_val + 1
		RETURNING int_val
	`).Scan(&next); err != nil {
		return 0, domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	s.bundleRev = next
	return next, nil
}

func (s *Store) SetAIStatus(status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.aiStatus = status
}

// RetireEpoch closes an execution epoch durably in SQLite before updating in-memory
// state so stale offline queues or restored backups from that epoch remain rejected
// with epoch_retired across restarts (API-008, DOM-014, PRV-012).
func (s *Store) RetireEpoch(oldEpoch int64) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	nextActive := s.activeEpoch
	if nextActive <= oldEpoch {
		nextActive = oldEpoch + 1
	}
	if _, err := s.db.Exec(`
		INSERT INTO store_meta (key, int_val) VALUES ('active_epoch', ?)
		ON CONFLICT(key) DO UPDATE SET int_val = excluded.int_val
	`, nextActive); err != nil {
		return s.activeEpoch
	}
	for ep := int64(1); ep < nextActive; ep++ {
		s.retired[ep] = true
	}
	s.retired[oldEpoch] = true
	s.activeEpoch = nextActive
	return s.activeEpoch
}

func (s *Store) migrate() error {
	schema := `
	PRAGMA journal_mode = WAL;
	PRAGMA foreign_keys = ON;

	CREATE TABLE IF NOT EXISTS store_meta (
		key TEXT NOT NULL PRIMARY KEY,
		int_val INTEGER NOT NULL
	);

	CREATE TABLE IF NOT EXISTS aggregates (
		kind TEXT NOT NULL,
		id TEXT NOT NULL,
		revision INTEGER NOT NULL,
		tombstoned INTEGER NOT NULL DEFAULT 0,
		ciphertext BLOB,
		updated_at TEXT NOT NULL,
		PRIMARY KEY (kind, id)
	);

	CREATE TABLE IF NOT EXISTS command_receipts (
		principal_scope TEXT NOT NULL,
		owner_epoch INTEGER NOT NULL,
		idempotency_key TEXT NOT NULL,
		receipt_id TEXT NOT NULL,
		original_command_id TEXT NOT NULL,
		keyed_digest TEXT NOT NULL,
		operation TEXT NOT NULL,
		target_kind TEXT NOT NULL,
		target_id TEXT NOT NULL,
		terminal_outcome TEXT NOT NULL,
		committed_revision INTEGER,
		owner_time TEXT NOT NULL,
		effect_ids_json TEXT NOT NULL,
		body_erased INTEGER NOT NULL DEFAULT 0,
		encrypted_body BLOB,
		PRIMARY KEY (principal_scope, owner_epoch, idempotency_key)
	);

	CREATE TABLE IF NOT EXISTS outbox_effects (
		id TEXT NOT NULL PRIMARY KEY,
		aggregate_id TEXT NOT NULL,
		kind TEXT NOT NULL,
		state TEXT NOT NULL,
		encrypted_payload BLOB,
		created_at TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS erasure_fences (
		scope_id TEXT NOT NULL PRIMARY KEY,
		target_key TEXT NOT NULL,
		generation INTEGER NOT NULL,
		phase TEXT NOT NULL,
		created_at TEXT NOT NULL
	);

	CREATE TABLE IF NOT EXISTS diagnostics_log (
		id TEXT NOT NULL PRIMARY KEY,
		op_type TEXT NOT NULL,
		outcome_code TEXT NOT NULL,
		policy_version TEXT NOT NULL,
		duration_ms INTEGER NOT NULL,
		created_at TEXT NOT NULL,
		expires_at TEXT NOT NULL
	);
	`
	_, err := s.db.Exec(schema)
	return err
}

func (s *Store) reloadPersistentState() error {
	metaRows, err := s.db.Query(`SELECT key, int_val FROM store_meta`)
	if err != nil {
		return domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	for metaRows.Next() {
		var k string
		var v int64
		if scanErr := metaRows.Scan(&k, &v); scanErr != nil {
			_ = metaRows.Close()
			return domain.NewError(domain.ErrStorageUnavailable, scanErr.Error())
		}
		switch k {
		case "active_epoch":
			if v > s.activeEpoch {
				s.activeEpoch = v
			}
		case "erasure_generation":
			if v > s.erasureGen {
				s.erasureGen = v
			}
		case "bundle_revision":
			if v > s.bundleRev {
				s.bundleRev = v
			}
		}
	}
	if rowErr := metaRows.Err(); rowErr != nil {
		_ = metaRows.Close()
		return domain.NewError(domain.ErrStorageUnavailable, rowErr.Error())
	}
	if closeErr := metaRows.Close(); closeErr != nil {
		return domain.NewError(domain.ErrStorageUnavailable, closeErr.Error())
	}

	for ep := int64(1); ep < s.activeEpoch; ep++ {
		s.retired[ep] = true
	}

	fenceRows, err := s.db.Query(`SELECT target_key, generation FROM erasure_fences`)
	if err != nil {
		return domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	defer fenceRows.Close()
	for fenceRows.Next() {
		var targetKey string
		var gen int64
		if scanErr := fenceRows.Scan(&targetKey, &gen); scanErr != nil {
			return domain.NewError(domain.ErrStorageUnavailable, scanErr.Error())
		}
		s.erasedTargets[targetKey] = gen
		if gen > s.erasureGen {
			s.erasureGen = gen
		}
	}
	if rowErr := fenceRows.Err(); rowErr != nil {
		return domain.NewError(domain.ErrStorageUnavailable, rowErr.Error())
	}

	// Reload encrypted device quiet boundary across restarts if unexpired (UX-009, NOT-010).
	var quietCT []byte
	qErr := s.db.QueryRow(`SELECT ciphertext FROM aggregates WHERE kind = 'quiet_policy' AND id = 'device' AND tombstoned = 0`).Scan(&quietCT)
	if qErr != nil && qErr != sql.ErrNoRows {
		return domain.NewError(domain.ErrStorageUnavailable, qErr.Error())
	}
	if qErr == nil && len(quietCT) > 0 {
		var qp notify.QuietPolicy
		if decErr := s.vault.DecryptJSON("quiet_policy:device", quietCT, &qp); decErr != nil {
			return decErr
		}
		if qp.Scope != "" && qp.Scope != notify.QuietNone {
			if qp.Until == nil || time.Now().UTC().Before(*qp.Until) {
				s.notifyEng.SetQuiet(qp.Scope, qp.Until, qp.UntilResumed, qp.RemoteStatus != "pending_remote_ack")
			}
		}
	}
	return nil
}

// Dispatch processes a raw version-1 JSON command envelope strictly following
// API-005 ordering: decode -> auth/epoch -> receipt/fence lookup -> digest check ->
// serialize precondition & mutation -> atomic commit of aggregate + receipt + outbox.
func (s *Store) Dispatch(auth protocol.AuthContext, rawCommand []byte) protocol.CommandReply {
	started := time.Now()
	env, rawPayload, err := protocol.DecodeAndValidateEnvelope(rawCommand)
	if err != nil {
		cmdID := extractFallbackCommandID(rawCommand)
		return rejectedReply(cmdID, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if auth.PrincipalScope == "" {
		return rejectedReply(env.CommandID, domain.NewError(domain.ErrUnauthenticated, "missing authenticated principal scope"))
	}
	if s.retired[auth.OwnerEpoch] || auth.OwnerEpoch != s.activeEpoch {
		return rejectedReply(env.CommandID, domain.NewError(domain.ErrEpochRetired, "command execution epoch is retired or inactive"))
	}
	if auth.AllowedOps != nil && !auth.AllowedOps[env.Operation] {
		return rejectedReply(env.CommandID, domain.NewError(domain.ErrAuthorityDenied, "caller grant does not permit "+env.Operation))
	}

	if _, fenced := s.erasedTargets[env.Target.Kind+":"+env.Target.ID]; fenced {
		return rejectedReply(env.CommandID, domain.NewError(domain.ErrStateConflict, "target is covered by a durable erasure fence"))
	}

	digest, err := protocol.ComputeKeyedDigest(s.epochKey, env, rawPayload)
	if err != nil {
		return rejectedReply(env.CommandID, err)
	}

	// Step 3 & 4 (API-005): Receipt / replay fence lookup precedes new revision check!
	existing, lookupErr := s.lookupReceiptLocked(auth.PrincipalScope, auth.OwnerEpoch, env.IdempotencyKey, env.CommandID, digest)
	if lookupErr != nil {
		return rejectedReply(env.CommandID, lookupErr)
	}
	if existing != nil {
		return *existing
	}

	// Step 5: Validate operation-specific schema and domain invariants.
	payloadMap := rawPayload.(map[string]any)
	typedPayload, opErr := protocol.ValidateOperationPayload(env, payloadMap)
	if opErr != nil {
		return rejectedReply(env.CommandID, opErr)
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	receiptID := uuid.NewString()

	if isDeviceFocusOrSupportOp(env.Operation) {
		rep := s.dispatchDeviceOwnedLocked(auth, env, typedPayload, payloadMap, digest, receiptID, nowStr)
		s.recordDiagnosticLocked(env.Operation, string(rep.Outcome), "v1", time.Since(started).Milliseconds(), now)
		return rep
	}

	tx, txErr := s.db.Begin()
	if txErr != nil {
		return rejectedReply(env.CommandID, domain.NewError(domain.ErrStorageUnavailable, txErr.Error()))
	}
	defer func() { _ = tx.Rollback() }()

	committedRev, effectIDs, execErr := s.applyDomainMutationTx(tx, env, payloadMap, receiptID, now)
	if execErr != nil {
		// Release single SQLite connection via Rollback BEFORE writing allowlisted diagnostic!
		_ = tx.Rollback()
		s.recordDiagnosticLocked(env.Operation, string(domain.CodeOf(execErr)), "v1", time.Since(started).Milliseconds(), now)
		return rejectedReply(env.CommandID, execErr)
	}

	effectsJSON, _ := json.Marshal(effectIDs)
	encReceiptBody, encErr := s.vault.EncryptJSON("receipt:"+receiptID, map[string]any{
		"operation": env.Operation,
		"target_id": env.Target.ID,
		"revision":  committedRev,
	})
	if encErr != nil {
		return rejectedReply(env.CommandID, encErr)
	}

	_, insErr := tx.Exec(`
		INSERT INTO command_receipts (
			principal_scope, owner_epoch, idempotency_key, receipt_id, original_command_id,
			keyed_digest, operation, target_kind, target_id, terminal_outcome,
			committed_revision, owner_time, effect_ids_json, body_erased, encrypted_body
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)
	`, auth.PrincipalScope, auth.OwnerEpoch, env.IdempotencyKey, receiptID, env.CommandID,
		digest, env.Operation, env.Target.Kind, env.Target.ID, string(protocol.OutcomeCommitted),
		committedRev, nowStr, string(effectsJSON), encReceiptBody)
	if insErr != nil {
		return rejectedReply(env.CommandID, domain.NewError(domain.ErrStorageUnavailable, insErr.Error()))
	}

	if err := tx.Commit(); err != nil {
		return rejectedReply(env.CommandID, domain.NewError(domain.ErrStorageUnavailable, err.Error()))
	}

	s.recordDiagnosticLocked(env.Operation, string(protocol.OutcomeCommitted), "v1", time.Since(started).Milliseconds(), now)

	targetCopy := env.Target
	return protocol.CommandReply{
		SchemaVersion:     protocol.SchemaVersionV1,
		CommandID:         env.CommandID,
		Outcome:           protocol.OutcomeCommitted,
		ReceiptID:         receiptID,
		OriginalCommandID: env.CommandID,
		Target:            &targetCopy,
		CommittedRevision: &committedRev,
		OwnerTime:         nowStr,
		EffectIDs:         effectIDs,
		Replay:            false,
	}
}

// EraseReceiptBody removes the sensitive encrypted result body while preserving
// the minimal keyed replay fence so retries return receipt_body_erased without
// re-executing the mutation (API-008, PRV-010, PRV-011).
func (s *Store) EraseReceiptBody(principalScope string, epoch int64, idempotencyKey string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`
		UPDATE command_receipts
		SET body_erased = 1, encrypted_body = NULL
		WHERE principal_scope = ? AND owner_epoch = ? AND idempotency_key = ?
	`, principalScope, epoch, idempotencyKey)
	if err != nil {
		return domain.NewError(domain.ErrStorageUnavailable, err.Error())
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return domain.NewError(domain.ErrNotFound, "receipt not found")
	}
	return nil
}

// RawSQLiteDump returns all stored ciphertexts concatenated as hex for testing
// PRV-007 / PRV-A05 (verifying zero plaintext titles/notes appear in SQLite).
func (s *Store) RawSQLiteDump() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT ciphertext FROM aggregates WHERE ciphertext IS NOT NULL`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var out string
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return "", err
		}
		out += string(b) + "|" + hex.EncodeToString(b)
	}
	return out, nil
}
