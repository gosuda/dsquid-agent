package store

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/protocol"
)

func TestEncryptedAtRestReplayErasureFenceBlockMoveAndTombstoneNonReuse(t *testing.T) {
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

	// PRV-013: Diagnostics log MUST NOT contain secretTitle!
	diags, err := s.ListAndPurgeDiagnostics(time.Now().UTC())
	if err != nil || len(diags) == 0 {
		t.Fatalf("expected allowlisted diagnostic row, got %+v err=%v", diags, err)
	}
	for _, d := range diags {
		if strings.Contains(d.OpType, secretTitle) || strings.Contains(d.OutcomeCode, secretTitle) {
			t.Fatal("SECURITY FAILURE: private title leaked into diagnostics")
		}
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

	// DOM-006 / PROD-005: Create, move (block.move), and delete a time block without deleting its linked task!
	blkCreate := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000301","idempotency_key":"00000000-0000-4000-8000-000000000302","operation":"block.create","target":{"kind":"block","id":"00000000-0000-4000-8000-000000000401"},"precondition":{"kind":"absent"},"payload":{"title":"Work block","role":"work","start_at":"2026-12-25T10:00:00+09:00","end_at":"2026-12-25T10:30:00+09:00","task_id":"00000000-0000-4000-8000-000000000201"}}`
	if r := s.Dispatch(auth, []byte(blkCreate)); r.Outcome != protocol.OutcomeCommitted {
		t.Fatalf("block create failed: %+v", r)
	}
	blkMove := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000311","idempotency_key":"00000000-0000-4000-8000-000000000312","operation":"block.move","target":{"kind":"block","id":"00000000-0000-4000-8000-000000000401"},"precondition":{"kind":"revision","revision":0},"payload":{"start_at":"2026-12-25T11:00:00+09:00","end_at":"2026-12-25T11:45:00+09:00"}}`
	if r := s.Dispatch(auth, []byte(blkMove)); r.Outcome != protocol.OutcomeCommitted || *r.CommittedRevision != 1 {
		t.Fatalf("block move failed: %+v", r)
	}
	// Sending absent precondition to block.delete MUST return invalid_envelope cleanly (zero panic!)
	blkBadPre := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000313","idempotency_key":"00000000-0000-4000-8000-000000000314","operation":"block.delete","target":{"kind":"block","id":"00000000-0000-4000-8000-000000000401"},"precondition":{"kind":"absent"},"payload":{}}`
	if r := s.Dispatch(auth, []byte(blkBadPre)); r.Outcome != protocol.OutcomeRejected || r.Error.Code != domain.ErrInvalidEnvelope {
		t.Fatalf("expected block.delete with absent precondition rejected cleanly, got %+v", r)
	}
	blkDel := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000303","idempotency_key":"00000000-0000-4000-8000-000000000304","operation":"block.delete","target":{"kind":"block","id":"00000000-0000-4000-8000-000000000401"},"precondition":{"kind":"revision","revision":1},"payload":{}}`
	if r := s.Dispatch(auth, []byte(blkDel)); r.Outcome != protocol.OutcomeCommitted {
		t.Fatalf("block delete failed: %+v", r)
	}
	blkReuse := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000305","idempotency_key":"00000000-0000-4000-8000-000000000306","operation":"block.create","target":{"kind":"block","id":"00000000-0000-4000-8000-000000000401"},"precondition":{"kind":"absent"},"payload":{"title":"Reused block","role":"work","start_at":"2026-12-25T11:00:00+09:00","end_at":"2026-12-25T11:30:00+09:00"}}`
	if r := s.Dispatch(auth, []byte(blkReuse)); r.Outcome != protocol.OutcomeRejected || r.Error.Code != domain.ErrAlreadyExists {
		t.Fatalf("expected tombstoned ID reuse rejected, got %+v", r)
	}
	snap, err := s.Snapshot()
	if err != nil || len(snap.Tasks) != 1 {
		t.Fatalf("expected linked task intact after block deletion, got tasks=%d err=%v", len(snap.Tasks), err)
	}

	// Save two artifacts: one independent note tied to thread-other, one tied to thread-erased
	artOther := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000501","idempotency_key":"00000000-0000-4000-8000-000000000502","operation":"artifact.save","target":{"kind":"artifact","id":"00000000-0000-4000-8000-000000000601"},"precondition":{"kind":"absent"},"payload":{"kind":"note","title":"Unrelated Library Note","body":"Independent content","origin_thread_id":"thread-keep"}}`
	artLinked := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000503","idempotency_key":"00000000-0000-4000-8000-000000000504","operation":"artifact.save","target":{"kind":"artifact","id":"00000000-0000-4000-8000-000000000602"},"precondition":{"kind":"absent"},"payload":{"kind":"brief","title":"Derived Thread Brief","body":"Derived content","origin_thread_id":"thread-erase"}}`
	_ = s.Dispatch(auth, []byte(artOther))
	_ = s.Dispatch(auth, []byte(artLinked))

	// PRV-004, PRV-014..PRV-017: Export backup before erasure -> execute scoped erasure on task ->
	// verify unrelated artifacts are NOT falsely marked source_changed!
	bkpBefore, err := s.ExportManagedBackup(24 * time.Hour)
	if err != nil {
		t.Fatalf("export backup: %v", err)
	}
	inFlightGen := s.ErasureGeneration()

	erasureRcpt, err := s.ExecuteScopedErasure("scope-test-1", []protocol.Target{{Kind: "task", ID: "00000000-0000-4000-8000-000000000201"}}, false, false)
	if err != nil {
		t.Fatalf("scoped erasure: %v", err)
	}
	if !erasureRcpt.LocalCompleted || erasureRcpt.PairedDeviceStatus != "pending_device_ack" {
		t.Fatalf("expected separate local completion vs pending offline phone status (PRV-016), got %+v", erasureRcpt)
	}
	if len(erasureRcpt.MarkedSourceChangedArts) != 0 {
		t.Fatalf("erasing an unrelated task should not mark unrelated Library artifacts source_changed, got %+v", erasureRcpt.MarkedSourceChangedArts)
	}

	// Erasing thread-erase marks ONLY the linked artifact source_changed while keeping thread-keep clean!
	threadRcpt, err := s.ExecuteScopedErasure("scope-thread", []protocol.Target{{Kind: "conversation", ID: "thread-erase"}}, true, false)
	if err != nil || len(threadRcpt.MarkedSourceChangedArts) != 1 || threadRcpt.MarkedSourceChangedArts[0] != "00000000-0000-4000-8000-000000000602" {
		t.Fatalf("expected only matching thread artifact marked source_changed, got %+v err=%v", threadRcpt, err)
	}

	// In-flight model output captured at old generation MUST be rejected (PRV-A03)
	staleErr := s.CommitDerivedOutputIfGenerationCurrent(inFlightGen, domain.Artifact{ID: "art-stale", Title: "Stale summary"})
	if domain.CodeOf(staleErr) != domain.ErrSourceStale {
		t.Fatalf("expected stale in-flight derivative rejected across erasure generation, got %v", staleErr)
	}

	// Old backup predating erasure watermark MUST remain quarantined (PRV-A11)
	if restoreErr := s.VerifyBackupRestoreEligibility(bkpBefore, time.Now().UTC()); domain.CodeOf(restoreErr) != domain.ErrStateConflict {
		t.Fatalf("expected pre-erasure backup quarantined, got %v", restoreErr)
	}

	// Verify concurrent ActiveEpoch + RetireEpoch synchronization under -race
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(step int64) {
			defer wg.Done()
			_ = s.ActiveEpoch()
			_ = s.EpochHMACKey()
			_ = s.RetireEpoch(step + 1)
		}(int64(i))
	}
	wg.Wait()

	if len(StorageDataInventory()) != 10 {
		t.Fatal("expected 10 storage data inventory classes")
	}

	// PRV-008: Strict key lock fails closed
	s.Vault().SetLocked(true)
	if _, err := s.Snapshot(); domain.CodeOf(err) != domain.ErrStorageUnavailable {
		t.Fatalf("expected strict lock to withhold content access, got %v", err)
	}
}

func TestSQLiteRestartPreservesVaultKeyringErasureFencesAndRetiredEpochs(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "agenda-persistent.sqlite")

	// Partial env override MUST fail closed without writing env secret to disk (PRV-008)
	partialKey := strings.Repeat("a", 64)
	if _, _, err := ResolveOrCreateLocalKeyring(dbPath, partialKey, ""); domain.CodeOf(err) != domain.ErrStorageUnavailable {
		t.Fatalf("expected partial env keyring override rejected, got %v", err)
	}
	if _, statErr := os.Stat(dbPath + ".keys"); !os.IsNotExist(statErr) {
		t.Fatalf("expected no keyring file written on partial env rejection, got statErr=%v", statErr)
	}

	// Verify file:// URI DSN normalization
	uriDSN := "file://" + dbPath + "?_pragma=busy_timeout(5000)"
	ck1, ek1, err := ResolveOrCreateLocalKeyring(uriDSN, "", "")
	if err != nil {
		t.Fatalf("create keyring via file:// DSN: %v", err)
	}
	st1, err := Open(dbPath, ck1, ek1, "linux-host", nil)
	if err != nil {
		t.Fatalf("open persistent store 1: %v", err)
	}

	if fresh, err := st1.IsFreshEmptyWorkspace(); err != nil || !fresh {
		t.Fatalf("expected brand-new vault IsFreshEmptyWorkspace=true, got fresh=%v err=%v", fresh, err)
	}

	auth1 := protocol.AuthContext{
		PrincipalScope: "owner:local",
		DeviceID:       "linux-host",
		OwnerEpoch:     st1.ActiveEpoch(),
		LocalOwner:     true,
	}
	keepCmd := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000901","idempotency_key":"00000000-0000-4000-8000-000000000902","operation":"task.create","target":{"kind":"task","id":"00000000-0000-4000-8000-000000000911"},"precondition":{"kind":"absent"},"payload":{"title":"Surviving Persistent Task"}}`
	eraseTaskCmd := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000903","idempotency_key":"00000000-0000-4000-8000-000000000904","operation":"task.create","target":{"kind":"task","id":"00000000-0000-4000-8000-000000000922"},"precondition":{"kind":"absent"},"payload":{"title":"Erased Before Restart"}}`
	if r := st1.Dispatch(auth1, []byte(keepCmd)); r.Outcome != protocol.OutcomeCommitted {
		t.Fatalf("commit keep task: %+v", r)
	}
	if r := st1.Dispatch(auth1, []byte(eraseTaskCmd)); r.Outcome != protocol.OutcomeCommitted {
		t.Fatalf("commit erase task: %+v", r)
	}

	if _, err := st1.ExecuteScopedErasure("persist-erase-1", []protocol.Target{{Kind: "task", ID: "00000000-0000-4000-8000-000000000922"}}, true, false); err != nil {
		t.Fatalf("scoped erasure before restart: %v", err)
	}
	genBeforeClose := st1.ErasureGeneration()
	epochBeforeClose := st1.RetireEpoch(1) // advances activeEpoch to 2
	if err := st1.Close(); err != nil {
		t.Fatalf("close store 1: %v", err)
	}

	// Verify insecure 0644 keyring permissions are rejected on Unix (PRV-008)
	keyPath := dbPath + ".keys"
	if runtime.GOOS != "windows" {
		if err := os.Chmod(keyPath, 0o644); err != nil {
			t.Fatalf("chmod 0644: %v", err)
		}
		if _, _, err := ResolveOrCreateLocalKeyring(dbPath, "", ""); domain.CodeOf(err) != domain.ErrStorageUnavailable {
			t.Fatalf("expected insecure 0644 keyring permissions rejected, got %v", err)
		}
		if err := os.Chmod(keyPath, 0o600); err != nil {
			t.Fatalf("restore chmod 0600: %v", err)
		}
	}

	// Reopen with persisted keyring -> verify decrypted task, retired epoch, and erasure fence survive restart!
	ck2, ek2, err := ResolveOrCreateLocalKeyring(dbPath, "", "")
	if err != nil {
		t.Fatalf("reload keyring: %v", err)
	}
	st2, err := Open(dbPath, ck2, ek2, "linux-host", nil)
	if err != nil {
		t.Fatalf("reopen persistent store 2: %v", err)
	}
	defer st2.Close()

	if fresh, err := st2.IsFreshEmptyWorkspace(); err != nil || fresh {
		t.Fatalf("expected non-fresh workspace after restart/erasure, got fresh=%v err=%v", fresh, err)
	}

	if st2.ActiveEpoch() != epochBeforeClose || st2.ErasureGeneration() != genBeforeClose {
		t.Fatalf("expected epoch=%d gen=%d after restart, got epoch=%d gen=%d",
			epochBeforeClose, genBeforeClose, st2.ActiveEpoch(), st2.ErasureGeneration())
	}

	snap, err := st2.Snapshot()
	if err != nil || len(snap.Tasks) != 1 || snap.Tasks[0].Title != "Surviving Persistent Task" {
		t.Fatalf("expected 1 decrypted surviving task after restart, got %+v err=%v", snap.Tasks, err)
	}

	// Stale epoch 1 command MUST be rejected with epoch_retired after restart
	staleAuth := protocol.AuthContext{PrincipalScope: "owner:local", DeviceID: "linux-host", OwnerEpoch: 1, LocalOwner: true}
	if rep := st2.Dispatch(staleAuth, []byte(keepCmd)); rep.Outcome != protocol.OutcomeRejected || rep.Error.Code != domain.ErrEpochRetired {
		t.Fatalf("expected retired epoch 1 rejected after restart, got %+v", rep)
	}

	// Re-targeting erased task 0922 under active epoch 2 MUST be rejected by reloaded erasure fence!
	activeAuth := protocol.AuthContext{PrincipalScope: "owner:local", DeviceID: "linux-host", OwnerEpoch: 2, LocalOwner: true}
	resurrectCmd := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000905","idempotency_key":"00000000-0000-4000-8000-000000000906","operation":"task.create","target":{"kind":"task","id":"00000000-0000-4000-8000-000000000922"},"precondition":{"kind":"absent"},"payload":{"title":"Resurrected After Restart"}}`
	if rep := st2.Dispatch(activeAuth, []byte(resurrectCmd)); rep.Outcome != protocol.OutcomeRejected || rep.Error.Code != domain.ErrStateConflict {
		t.Fatalf("expected durable erasure fence to block re-creation after restart, got %+v", rep)
	}
}
