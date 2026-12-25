package store

import (
	"strings"
	"testing"

	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/protocol"
)

func TestEncryptedAtRestReplayErasureFenceAndTombstoneNonReuse(t *testing.T) {
	s, err := Open(":memory:", nil, nil, "dev-1", nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer s.Close()

	auth := protocol.AuthContext{
		PrincipalScope: "owner:test",
		DeviceID:       "dev-1",
		OwnerEpoch:     s.ActiveEpoch(),
		LocalOwner:     true,
	}

	secretTitle := "ConfidentialSensoryAccommodationNote42"
	createCmd := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000001","idempotency_key":"00000000-0000-4000-8000-000000000101","operation":"task.create","target":{"kind":"task","id":"00000000-0000-4000-8000-000000000201"},"precondition":{"kind":"absent"},"payload":{"title":"` + secretTitle + `"}}`

	rep1 := s.Dispatch(auth, []byte(createCmd))
	if rep1.Outcome != protocol.OutcomeCommitted || rep1.Replay {
		t.Fatalf("expected initial commit, got %+v", rep1)
	}

	// PRV-007 / PRV-A05: Raw SQLite ciphertext MUST NOT contain plaintext title!
	dump, err := s.RawSQLiteDump()
	if err != nil {
		t.Fatalf("raw dump: %v", err)
	}
	if strings.Contains(dump, secretTitle) {
		t.Fatal("SECURITY FAILURE: plaintext task title found in SQLite ciphertext column")
	}

	// API-005 / API-A04: Replay same logical key with new transport command_id returns same receipt
	replayCmd := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000099","idempotency_key":"00000000-0000-4000-8000-000000000101","operation":"task.create","target":{"kind":"task","id":"00000000-0000-4000-8000-000000000201"},"precondition":{"kind":"absent"},"payload":{"title":"` + secretTitle + `"}}`
	rep2 := s.Dispatch(auth, []byte(replayCmd))
	if rep2.Outcome != protocol.OutcomeCommitted || !rep2.Replay || rep2.ReceiptID != rep1.ReceiptID {
		t.Fatalf("expected replay of original receipt, got %+v", rep2)
	}

	// API-005: Same idempotency_key with changed title MUST return idempotency_conflict
	conflictCmd := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000098","idempotency_key":"00000000-0000-4000-8000-000000000101","operation":"task.create","target":{"kind":"task","id":"00000000-0000-4000-8000-000000000201"},"precondition":{"kind":"absent"},"payload":{"title":"Mutated Title"}}`
	repConflict := s.Dispatch(auth, []byte(conflictCmd))
	if repConflict.Outcome != protocol.OutcomeRejected || repConflict.Error.Code != domain.ErrIdempotencyConflict {
		t.Fatalf("expected idempotency_conflict, got %+v", repConflict)
	}

	// API-008 / PRV-011 / PRV-A07: Erase receipt body -> retry MUST return receipt_body_erased without re-executing!
	if err := s.EraseReceiptBody(auth.PrincipalScope, auth.OwnerEpoch, "00000000-0000-4000-8000-000000000101"); err != nil {
		t.Fatalf("erase receipt body: %v", err)
	}
	repErased := s.Dispatch(auth, []byte(replayCmd))
	if repErased.Outcome != protocol.OutcomeReceiptBodyErased {
		t.Fatalf("expected receipt_body_erased outcome, got %+v", repErased)
	}

	// DOM-006 / PROD-005: Deleting a time block MUST NOT delete its linked task,
	// and its tombstoned block ID MUST NOT be reusable!
	blkCreate := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000301","idempotency_key":"00000000-0000-4000-8000-000000000302","operation":"block.create","target":{"kind":"block","id":"00000000-0000-4000-8000-000000000401"},"precondition":{"kind":"absent"},"payload":{"title":"Work block","role":"work","start_at":"2026-12-25T10:00:00+09:00","end_at":"2026-12-25T10:30:00+09:00","task_id":"00000000-0000-4000-8000-000000000201"}}`
	if r := s.Dispatch(auth, []byte(blkCreate)); r.Outcome != protocol.OutcomeCommitted {
		t.Fatalf("block create failed: %+v", r)
	}
	blkDel := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000303","idempotency_key":"00000000-0000-4000-8000-000000000304","operation":"block.delete","target":{"kind":"block","id":"00000000-0000-4000-8000-000000000401"},"precondition":{"kind":"revision","revision":0},"payload":{}}`
	if r := s.Dispatch(auth, []byte(blkDel)); r.Outcome != protocol.OutcomeCommitted {
		t.Fatalf("block delete failed: %+v", r)
	}
	// Attempting to reuse tombstoned block ID must fail with already_exists (DOM-002)
	blkReuse := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000305","idempotency_key":"00000000-0000-4000-8000-000000000306","operation":"block.create","target":{"kind":"block","id":"00000000-0000-4000-8000-000000000401"},"precondition":{"kind":"absent"},"payload":{"title":"Reused block","role":"work","start_at":"2026-12-25T11:00:00+09:00","end_at":"2026-12-25T11:30:00+09:00"}}`
	if r := s.Dispatch(auth, []byte(blkReuse)); r.Outcome != protocol.OutcomeRejected || r.Error.Code != domain.ErrAlreadyExists {
		t.Fatalf("expected tombstoned ID reuse rejected, got %+v", r)
	}
	snap, err := s.Snapshot()
	if err != nil || len(snap.Tasks) != 1 {
		t.Fatalf("expected linked task intact after block deletion, got tasks=%d err=%v", len(snap.Tasks), err)
	}

	// PRV-008: Strict key lock fails closed
	s.Vault().SetLocked(true)
	if _, err := s.Snapshot(); domain.CodeOf(err) != domain.ErrStorageUnavailable {
		t.Fatalf("expected strict lock to withhold content access, got %v", err)
	}
}
