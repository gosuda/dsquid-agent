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

func TestEventRSVPZeroReasonOutboxAndForeignOrganizerRefusal(t *testing.T) {
	st, err := Open(":memory:", nil, nil, "linux-host", nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	auth := protocol.AuthContext{PrincipalScope: "owner:local", DeviceID: "linux-host", OwnerEpoch: 1, LocalOwner: true}

	// Create foreign-organized Google Calendar invitation
	createForeign := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000001001","idempotency_key":"20000000-0000-4000-8000-000000001001","operation":"event.create","target":{"kind":"event","id":"40000000-0000-4000-8000-000000001001"},"precondition":{"kind":"absent"},"payload":{"title":"External Architecture Sync","start_at":"2026-12-26T14:00:00+09:00","end_at":"2026-12-26T15:00:00+09:00","zone":"Asia/Seoul","source":"google_calendar","organizer_self":false,"attendee_status":"accepted"}}`
	if rep := st.Dispatch(auth, []byte(createForeign)); rep.Outcome != protocol.OutcomeCommitted {
		t.Fatalf("expected foreign event.create committed, got %+v", rep)
	}

	// Moving an event organized by another person MUST fail with authority_denied (CAL-007)
	moveForeign := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000001002","idempotency_key":"20000000-0000-4000-8000-000000001002","operation":"event.move","target":{"kind":"event","id":"40000000-0000-4000-8000-000000001001"},"precondition":{"kind":"revision","revision":0},"payload":{"start_at":"2026-12-26T16:00:00+09:00","end_at":"2026-12-26T17:00:00+09:00"}}`
	if rep := st.Dispatch(auth, []byte(moveForeign)); rep.Outcome != protocol.OutcomeRejected || rep.Error.Code != domain.ErrAuthorityDenied {
		t.Fatalf("expected foreign event.move rejected with authority_denied, got %+v", rep)
	}

	// PRV-006: Extra reason/comment field in event.rsvp MUST be rejected by closed schema
	rsvpWithReason := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000001003","idempotency_key":"20000000-0000-4000-8000-000000001003","operation":"event.rsvp","target":{"kind":"event","id":"40000000-0000-4000-8000-000000001001"},"precondition":{"kind":"revision","revision":0},"payload":{"status":"declined","reason":"medical appointment"}}`
	if rep := st.Dispatch(auth, []byte(rsvpWithReason)); rep.Outcome != protocol.OutcomeRejected || rep.Error.Code != domain.ErrInvalidEnvelope {
		t.Fatalf("expected closed zero-reason schema rejection on event.rsvp, got %+v", rep)
	}

	// Valid zero-reason event.rsvp updates attendee_status and queues google_calendar.rsvp outbox effect
	rsvpValid := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000001004","idempotency_key":"20000000-0000-4000-8000-000000001004","operation":"event.rsvp","target":{"kind":"event","id":"40000000-0000-4000-8000-000000001001"},"precondition":{"kind":"revision","revision":0},"payload":{"status":"tentative"}}`
	rep := st.Dispatch(auth, []byte(rsvpValid))
	if rep.Outcome != protocol.OutcomeCommitted || len(rep.EffectIDs) != 1 {
		t.Fatalf("expected event.rsvp committed with 1 queued outbox effect, got %+v", rep)
	}

	snap, err := st.Snapshot()
	if err != nil || len(snap.Events) != 1 || snap.Events[0].AttendeeStatus != "tentative" || snap.Events[0].Revision != 1 {
		t.Fatalf("expected attendee_status=tentative at rev 1, got %+v err=%v", snap.Events, err)
	}
	if len(snap.Outbox) == 0 || snap.Outbox[0].Kind != "google_calendar.rsvp" || snap.Outbox[0].State != "queued" {
		t.Fatalf("expected queued google_calendar.rsvp outbox effect, got %+v", snap.Outbox)
	}

	// Native event RSVP commits locally with zero implicit outgoing mail (0 outbox effects, CAL-008)
	createNative := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000001005","idempotency_key":"20000000-0000-4000-8000-000000001005","operation":"event.create","target":{"kind":"event","id":"40000000-0000-4000-8000-000000001002"},"precondition":{"kind":"absent"},"payload":{"title":"Local Study Circle","start_at":"2026-12-26T09:00:00+09:00","end_at":"2026-12-26T10:00:00+09:00","zone":"Asia/Seoul","source":"native","organizer_self":false}}`
	_ = st.Dispatch(auth, []byte(createNative))
	rsvpNative := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000001006","idempotency_key":"20000000-0000-4000-8000-000000001006","operation":"event.rsvp","target":{"kind":"event","id":"40000000-0000-4000-8000-000000001002"},"precondition":{"kind":"revision","revision":0},"payload":{"status":"declined"}}`
	repNative := st.Dispatch(auth, []byte(rsvpNative))
	if repNative.Outcome != protocol.OutcomeCommitted || len(repNative.EffectIDs) != 0 {
		t.Fatalf("expected native event.rsvp committed with 0 external mail effects, got %+v", repNative)
	}

	// Unknown RSVP status must be rejected
	rsvpBad := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000001007","idempotency_key":"20000000-0000-4000-8000-000000001007","operation":"event.rsvp","target":{"kind":"event","id":"40000000-0000-4000-8000-000000001002"},"precondition":{"kind":"revision","revision":1},"payload":{"status":"maybe"}}`
	if repBad := st.Dispatch(auth, []byte(rsvpBad)); repBad.Outcome != protocol.OutcomeRejected {
		t.Fatalf("expected unknown RSVP status rejected, got %+v", repBad)
	}
}

func TestTransactionalManagedBackupRestoreQuarantineFencesAndRestartDurability(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "agenda-backup-test.db")
	contentKey, epochKey, err := ResolveOrCreateLocalKeyring(dbPath, "", "")
	if err != nil {
		t.Fatalf("keyring: %v", err)
	}

	st, err := Open(dbPath, contentKey, epochKey, "linux-host", nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	auth := protocol.AuthContext{PrincipalScope: "owner:local", DeviceID: "linux-host", OwnerEpoch: 1, LocalOwner: true}

	// Device quiet policy + bundle revision must survive restart and keep IsFreshEmptyWorkspace() == true!
	quietCmd := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000002001","idempotency_key":"20000000-0000-4000-8000-000000002001","operation":"quiet.set","target":{"kind":"quiet_policy","id":"30000000-0000-4000-8000-000000002001"},"precondition":{"kind":"absent"},"payload":{"scope":"all","duration_minutes":120}}`
	if rep := st.Dispatch(auth, []byte(quietCmd)); rep.Outcome != protocol.OutcomeCommitted {
		t.Fatalf("expected quiet.set committed, got %+v", rep)
	}
	if fresh, fErr := st.IsFreshEmptyWorkspace(); fErr != nil || !fresh {
		t.Fatalf("expected quiet_policy alone not to mark workspace non-empty, got fresh=%v err=%v", fresh, fErr)
	}
	r1, err := st.NextBundleRevision()
	if err != nil || r1 != 1 {
		t.Fatalf("expected bundle revision 1, got %d err=%v", r1, err)
	}
	r2, err := st.NextBundleRevision()
	if err != nil || r2 != 2 {
		t.Fatalf("expected bundle revision 2, got %d err=%v", r2, err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	st, err = Open(dbPath, contentKey, epochKey, "linux-host", nil)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer st.Close()

	r3, err := st.NextBundleRevision()
	if err != nil || r3 != 3 {
		t.Fatalf("expected monotonic bundle revision 3 after restart, got %d err=%v", r3, err)
	}
	snapAfterRestart, err := st.Snapshot()
	if err != nil || snapAfterRestart.QuietPolicy.Scope != "all" {
		t.Fatalf("expected encrypted quiet_policy=all reloaded after restart, got %+v err=%v", snapAfterRestart.QuietPolicy, err)
	}

	// Create baseline task + memory + self-organized google_calendar event (queues outbox effect)
	baseTask := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000002002","idempotency_key":"20000000-0000-4000-8000-000000002002","operation":"task.create","target":{"kind":"task","id":"30000000-0000-4000-8000-000000002010"},"precondition":{"kind":"absent"},"payload":{"title":"Baseline Encrypted Task"}}`
	baseMem := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000002003","idempotency_key":"20000000-0000-4000-8000-000000002003","operation":"memory.save","target":{"kind":"memory","id":"90000000-0000-4000-8000-000000002010"},"precondition":{"kind":"absent"},"payload":{"statement":"Prefer written agendas before calls"}}`
	_ = st.Dispatch(auth, []byte(baseTask))
	_ = st.Dispatch(auth, []byte(baseMem))

	bkp, err := st.ExportManagedBackup(14 * 24 * time.Hour)
	if err != nil {
		t.Fatalf("export backup: %v", err)
	}

	// Tombstone memory via memory.forget (stays in same erasure_generation 1!), add a post-backup task, and queue an external calendar write
	forgetMem := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000002004","idempotency_key":"20000000-0000-4000-8000-000000002004","operation":"memory.forget","target":{"kind":"memory","id":"90000000-0000-4000-8000-000000002010"},"precondition":{"kind":"revision","revision":0},"payload":{}}`
	postTask := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000002005","idempotency_key":"20000000-0000-4000-8000-000000002005","operation":"task.create","target":{"kind":"task","id":"30000000-0000-4000-8000-000000002099"},"precondition":{"kind":"absent"},"payload":{"title":"Ephemeral Post-Backup Task"}}`
	postEvent := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000002006","idempotency_key":"20000000-0000-4000-8000-000000002006","operation":"event.create","target":{"kind":"event","id":"40000000-0000-4000-8000-000000002099"},"precondition":{"kind":"absent"},"payload":{"title":"Queued External Write","start_at":"2026-12-27T10:00:00+09:00","end_at":"2026-12-27T11:00:00+09:00","zone":"Asia/Seoul","source":"google_calendar","organizer_self":true}}`
	_ = st.Dispatch(auth, []byte(forgetMem))
	_ = st.Dispatch(auth, []byte(postTask))
	_ = st.Dispatch(auth, []byte(postEvent))

	rcpt, err := st.RestoreManagedBackup(bkp, time.Now().UTC())
	if err != nil {
		t.Fatalf("restore backup: %v", err)
	}
	if rcpt.RestoredAggregates != 1 || rcpt.SkippedFencedTargets != 1 || rcpt.QuarantinedOutboxCount != 1 {
		t.Fatalf("expected 1 restored task, 1 skipped tombstoned memory, 1 quarantined outbox effect, got %+v", rcpt)
	}

	restoredSnap, err := st.Snapshot()
	if err != nil {
		t.Fatalf("snapshot after restore: %v", err)
	}
	if len(restoredSnap.Tasks) != 1 || restoredSnap.Tasks[0].Title != "Baseline Encrypted Task" {
		t.Fatalf("expected only baseline task after restore, got %+v", restoredSnap.Tasks)
	}
	if len(restoredSnap.Memories) != 0 {
		t.Fatalf("expected forgotten tombstoned memory NOT resurrected on restore, got %+v", restoredSnap.Memories)
	}
	if restoredSnap.QuietPolicy.Scope != "all" {
		t.Fatalf("expected device quiet_policy preserved across restore, got %+v", restoredSnap.QuietPolicy)
	}
	for _, ef := range restoredSnap.Outbox {
		if ef.State == "queued" || ef.State == "admitted" {
			t.Fatalf("expected zero active outbox effects after restore quarantine, got %+v", ef)
		}
	}

	// Expired backup MUST be refused
	if _, expErr := st.RestoreManagedBackup(bkp, time.Now().UTC().Add(30*24*time.Hour)); domain.CodeOf(expErr) != domain.ErrStateConflict {
		t.Fatalf("expected expired backup refused with state_conflict, got %v", expErr)
	}

	// Advancing erasure generation MUST quarantine pre-erasure backup
	if _, eErr := st.ExecuteScopedErasure("erase-after-bkp", []protocol.Target{{Kind: "conversation", ID: "c1"}}, true, false); eErr != nil {
		t.Fatalf("erasure: %v", eErr)
	}
	if _, staleErr := st.RestoreManagedBackup(bkp, time.Now().UTC()); domain.CodeOf(staleErr) != domain.ErrStateConflict {
		t.Fatalf("expected stale watermark backup refused with state_conflict, got %v", staleErr)
	}

	// Fresh vault sharing keyring at generation 1 restoring gen-2 backup MUST advance watermark to 2
	bkpGen2, err := st.ExportManagedBackup(24 * time.Hour)
	if err != nil {
		t.Fatalf("export gen2 backup: %v", err)
	}
	freshSt, err := Open(":memory:", contentKey, epochKey, "linux-host", nil)
	if err != nil {
		t.Fatalf("open fresh store: %v", err)
	}
	defer freshSt.Close()
	if _, fErr := freshSt.RestoreManagedBackup(bkpGen2, time.Now().UTC()); fErr != nil {
		t.Fatalf("expected fresh store restore of gen2 backup to succeed, got %v", fErr)
	}
	if freshSt.ErasureGeneration() != 2 {
		t.Fatalf("expected fresh store erasure_generation advanced to 2 after restore, got %d", freshSt.ErasureGeneration())
	}
	if _, oldErr := freshSt.RestoreManagedBackup(bkp, time.Now().UTC()); domain.CodeOf(oldErr) != domain.ErrStateConflict {
		t.Fatalf("expected older gen-1 backup refused after fresh store watermark advanced to 2, got %v", oldErr)
	}

	// Retiring epoch MUST quarantine retired-epoch backup
	st.RetireEpoch(1)
	if _, epErr := st.RestoreManagedBackup(bkpGen2, time.Now().UTC()); domain.CodeOf(epErr) != domain.ErrEpochRetired {
		t.Fatalf("expected retired-epoch backup refused with epoch_retired, got %v", epErr)
	}
}

func TestManagedBackupAEADAuthenticationRehearsalImportPreservationAndSharedDBBundleRevisions(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "agenda-shared-test.db")
	contentKey, epochKey, err := ResolveOrCreateLocalKeyring(dbPath, "", "")
	if err != nil {
		t.Fatalf("keyring: %v", err)
	}

	st1, err := Open(dbPath, contentKey, epochKey, "linux-host", nil)
	if err != nil {
		t.Fatalf("open st1: %v", err)
	}
	defer st1.Close()

	st2, err := Open(dbPath, contentKey, epochKey, "linux-gui", nil)
	if err != nil {
		t.Fatalf("open st2: %v", err)
	}
	defer st2.Close()

	// Concurrent store handles sharing one SQLite database must never reuse or lower bundle_revision
	gotRevs := make([]int64, 0, 4)
	for _, handle := range []*Store{st1, st1, st2, st1} {
		r, rErr := handle.NextBundleRevision()
		if rErr != nil {
			t.Fatalf("NextBundleRevision: %v", rErr)
		}
		gotRevs = append(gotRevs, r)
	}
	for i, want := range []int64{1, 2, 3, 4} {
		if gotRevs[i] != want {
			t.Fatalf("expected strictly monotonic shared-DB revisions [1 2 3 4], got %v", gotRevs)
		}
	}

	auth := protocol.AuthContext{PrincipalScope: "owner:local", DeviceID: "linux-host", OwnerEpoch: 1, LocalOwner: true}

	// Commit an ICS import before backup -> verify fingerprints and undo batch survive restore
	rawICS := []byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:backup-ics-1@agenda.local\r\nDTSTART:20261226T090000Z\r\nDTEND:20261226T100000Z\r\nSUMMARY:Imported Focus Workshop\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	prev, err := st1.PreviewICSImport("ics-test-src", rawICS)
	if err != nil {
		t.Fatalf("PreviewICSImport: %v", err)
	}
	batch, err := st1.CommitICSImport(auth, prev.PreviewID, prev.SourceDigest)
	if err != nil {
		t.Fatalf("CommitICSImport: %v", err)
	}

	bkp, err := st1.ExportManagedBackup(14 * 24 * time.Hour)
	if err != nil {
		t.Fatalf("ExportManagedBackup: %v", err)
	}

	// Tampering with outer OwnerEpoch, ErasureWatermark, or ExpiresAt MUST fail AEAD authentication
	tamperedEpoch := bkp
	tamperedEpoch.OwnerEpoch = 99
	if tErr := st1.VerifyBackupRestoreEligibility(tamperedEpoch, time.Now().UTC()); domain.CodeOf(tErr) != domain.ErrInvalidInput {
		t.Fatalf("expected tampered OwnerEpoch rejected with invalid_input, got %v", tErr)
	}
	tamperedWatermark := bkp
	tamperedWatermark.ErasureWatermark = 99
	if tErr := st1.VerifyBackupRestoreEligibility(tamperedWatermark, time.Now().UTC()); domain.CodeOf(tErr) != domain.ErrInvalidInput {
		t.Fatalf("expected tampered ErasureWatermark rejected with invalid_input, got %v", tErr)
	}
	tamperedExpiry := bkp
	tamperedExpiry.ExpiresAt = time.Now().UTC().Add(365 * 24 * time.Hour).Format(time.RFC3339)
	if tErr := st1.VerifyBackupRestoreEligibility(tamperedExpiry, time.Now().UTC()); domain.CodeOf(tErr) != domain.ErrInvalidInput {
		t.Fatalf("expected tampered ExpiresAt rejected with invalid_input, got %v", tErr)
	}

	// Queue a live external provider effect and verify VerifyManagedBackupPreview does NOT cancel it!
	liveEvent := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000003001","idempotency_key":"20000000-0000-4000-8000-000000003001","operation":"event.create","target":{"kind":"event","id":"40000000-0000-4000-8000-000000003001"},"precondition":{"kind":"absent"},"payload":{"title":"Live Pending Sync","start_at":"2026-12-28T10:00:00+09:00","end_at":"2026-12-28T11:00:00+09:00","zone":"Asia/Seoul","source":"google_calendar","organizer_self":true}}`
	_ = st1.Dispatch(auth, []byte(liveEvent))

	rehearsal, err := st1.VerifyManagedBackupPreview(bkp, time.Now().UTC())
	if err != nil || !rehearsal.RehearsalOnly || rehearsal.QuarantinedOutboxCount != 1 {
		t.Fatalf("expected read-only backup rehearsal reporting 1 would-quarantine effect, got %+v err=%v", rehearsal, err)
	}
	snapAfterRehearsal, err := st1.Snapshot()
	if err != nil || len(snapAfterRehearsal.Outbox) == 0 || snapAfterRehearsal.Outbox[0].State != "queued" {
		t.Fatalf("expected live queued outbox write untouched by VerifyManagedBackupPreview, got %+v err=%v", snapAfterRehearsal.Outbox, err)
	}

	// Now run live RestoreManagedBackup -> must preserve ICS duplicate fingerprints AND undo batch receipt
	if _, err := st1.RestoreManagedBackup(bkp, time.Now().UTC()); err != nil {
		t.Fatalf("RestoreManagedBackup: %v", err)
	}
	rePrev, err := st1.PreviewICSImport("ics-test-src", rawICS)
	if err != nil {
		t.Fatalf("re-preview after restore: %v", err)
	}
	if rePrev.DuplicateCount != 1 || rePrev.MappedCount != 0 {
		t.Fatalf("expected restored ICS fingerprints to prevent duplicate re-import, got dup=%d mapped=%d", rePrev.DuplicateCount, rePrev.MappedCount)
	}
	if uErr := st1.UndoICSImportBatch(batch.BatchID); uErr != nil {
		t.Fatalf("expected restored ICS batch undo to succeed cleanly, got %v", uErr)
	}
}

func TestStorePreconditionAndIntervalHardeningOnCreateAndSaveMutations(t *testing.T) {
	st, err := Open(":memory:", nil, nil, "linux-host", nil)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()
	auth := protocol.AuthContext{PrincipalScope: "owner:local", DeviceID: "linux-host", OwnerEpoch: 1, LocalOwner: true}

	// 1. event.create & block.create must reject invalid time intervals and unknown roles/sources
	badCases := []struct {
		name string
		raw  string
		want domain.ErrorCode
	}{
		{
			name: "event.create reversed timestamps",
			raw:  `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000004001","idempotency_key":"20000000-0000-4000-8000-000000004001","operation":"event.create","target":{"kind":"event","id":"40000000-0000-4000-8000-000000004001"},"precondition":{"kind":"absent"},"payload":{"title":"Reversed","start_at":"2026-12-26T15:00:00+09:00","end_at":"2026-12-26T14:00:00+09:00"}}`,
			want: domain.ErrInvalidInput,
		},
		{
			name: "event.create non-RFC3339 timestamp",
			raw:  `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000004002","idempotency_key":"20000000-0000-4000-8000-000000004002","operation":"event.create","target":{"kind":"event","id":"40000000-0000-4000-8000-000000004002"},"precondition":{"kind":"absent"},"payload":{"title":"Bad Time","start_at":"not-a-timestamp","end_at":"2026-12-26T14:00:00+09:00"}}`,
			want: domain.ErrInvalidLocalTime,
		},
		{
			name: "block.create invalid role",
			raw:  `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000004003","idempotency_key":"20000000-0000-4000-8000-000000004003","operation":"block.create","target":{"kind":"block","id":"50000000-0000-4000-8000-000000004003"},"precondition":{"kind":"absent"},"payload":{"title":"Bad Role","role":"surveillance","start_at":"2026-12-26T10:00:00+09:00","end_at":"2026-12-26T10:30:00+09:00"}}`,
			want: domain.ErrInvalidInput,
		},
		{
			name: "memory.save whitespace-only statement",
			raw:  `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000004004","idempotency_key":"20000000-0000-4000-8000-000000004004","operation":"memory.save","target":{"kind":"memory","id":"90000000-0000-4000-8000-000000004004"},"precondition":{"kind":"absent"},"payload":{"statement":"   "}}`,
			want: domain.ErrInvalidInput,
		},
		{
			name: "priority.reject blank item_id",
			raw:  `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000004005","idempotency_key":"20000000-0000-4000-8000-000000004005","operation":"priority.reject","target":{"kind":"rejected_priority","id":"95000000-0000-4000-8000-000000004005"},"precondition":{"kind":"absent"},"payload":{"item_id":"  "}}`,
			want: domain.ErrInvalidInput,
		},
	}
	for _, tc := range badCases {
		rep := st.Dispatch(auth, []byte(tc.raw))
		if rep.Outcome != protocol.OutcomeRejected || rep.Error == nil || rep.Error.Code != tc.want {
			t.Fatalf("%s: expected rejected %s, got %+v", tc.name, tc.want, rep)
		}
	}

	// 2. artifact.save & checkpoint.save enforce absent vs revision preconditions cleanly
	artCreate := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000004010","idempotency_key":"20000000-0000-4000-8000-000000004010","operation":"artifact.save","target":{"kind":"artifact","id":"70000000-0000-4000-8000-000000004010"},"precondition":{"kind":"absent"},"payload":{"kind":"draft","title":"Initial Draft","body":"v0"}}`
	if rep := st.Dispatch(auth, []byte(artCreate)); rep.Outcome != protocol.OutcomeCommitted {
		t.Fatalf("expected initial artifact.save committed, got %+v", rep)
	}
	// Duplicate absent precondition on same ID must fail with already_exists instead of overwriting!
	artDupAbsent := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000004011","idempotency_key":"20000000-0000-4000-8000-000000004011","operation":"artifact.save","target":{"kind":"artifact","id":"70000000-0000-4000-8000-000000004010"},"precondition":{"kind":"absent"},"payload":{"kind":"draft","title":"Overwrite Attempt","body":"v1"}}`
	if rep := st.Dispatch(auth, []byte(artDupAbsent)); rep.Outcome != protocol.OutcomeRejected || rep.Error.Code != domain.ErrAlreadyExists {
		t.Fatalf("expected duplicate absent artifact.save rejected with already_exists, got %+v", rep)
	}
	// Revisioned update at revision 0 succeeds and advances revision to 1
	artUpdate := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000004012","idempotency_key":"20000000-0000-4000-8000-000000004012","operation":"artifact.save","target":{"kind":"artifact","id":"70000000-0000-4000-8000-000000004010"},"precondition":{"kind":"revision","revision":0},"payload":{"kind":"draft","title":"Updated Draft","body":"v1"}}`
	if rep := st.Dispatch(auth, []byte(artUpdate)); rep.Outcome != protocol.OutcomeCommitted || *rep.CommittedRevision != 1 {
		t.Fatalf("expected revisioned artifact.save committed at rev 1, got %+v", rep)
	}

	// Cited G1 research brief updated via partial revisioned artifact.save MUST preserve Citations, UnresolvedQuestions, Assumptions, Kind, and Involvement!
	citedBriefID := "70000000-0000-4000-8000-000000004020"
	if err := st.CommitDerivedOutputIfGenerationCurrent(st.ErasureGeneration(), domain.Artifact{
		ID:                  citedBriefID,
		Kind:                "brief",
		Title:               "Cited G1 Brief",
		Body:                "Original body",
		Involvement:         domain.InvolvementCritique,
		Citations:           []domain.SourceRef{{ID: "src-1", Title: "W3C", URI: "https://www.w3.org/TR/WCAG22/", Status: "admitted"}},
		UnresolvedQuestions: []string{"169.254.169.254 blocked"},
		Assumptions:         []string{"Public HTTPS only"},
		OriginThreadID:      "thread-g1",
	}); err != nil {
		t.Fatalf("CommitDerivedOutputIfGenerationCurrent: %v", err)
	}
	citedUpdate := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000004021","idempotency_key":"20000000-0000-4000-8000-000000004021","operation":"artifact.save","target":{"kind":"artifact","id":"70000000-0000-4000-8000-000000004020"},"precondition":{"kind":"revision","revision":0},"payload":{"body":"Edited body keeping citations"}}`
	if rep := st.Dispatch(auth, []byte(citedUpdate)); rep.Outcome != protocol.OutcomeCommitted || *rep.CommittedRevision != 1 {
		t.Fatalf("expected partial revisioned artifact.save committed, got %+v", rep)
	}

	// Revisioned checkpoint.save omitting target_kind/target_id/accepted_text MUST preserve existing target & accepted_text!
	cpCreate := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000004030","idempotency_key":"20000000-0000-4000-8000-000000004030","operation":"checkpoint.save","target":{"kind":"checkpoint","id":"75000000-0000-4000-8000-000000004030"},"precondition":{"kind":"absent"},"payload":{"target_kind":"artifact","target_id":"70000000-0000-4000-8000-000000004020","accepted_text":"Reviewed section 1","proposed_text":"Draft intro","next_concrete_action":"Check section 2"}}`
	if rep := st.Dispatch(auth, []byte(cpCreate)); rep.Outcome != protocol.OutcomeCommitted {
		t.Fatalf("checkpoint.save create: %+v", rep)
	}
	cpUpdate := `{"schema_version":"1","command_id":"10000000-0000-4000-8000-000000004031","idempotency_key":"20000000-0000-4000-8000-000000004031","operation":"checkpoint.save","target":{"kind":"checkpoint","id":"75000000-0000-4000-8000-000000004030"},"precondition":{"kind":"revision","revision":0},"payload":{"next_concrete_action":"Check section 3"}}`
	if rep := st.Dispatch(auth, []byte(cpUpdate)); rep.Outcome != protocol.OutcomeCommitted || *rep.CommittedRevision != 1 {
		t.Fatalf("checkpoint.save revisioned update: %+v", rep)
	}

	snap, err := st.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	var gotBrief *domain.Artifact
	for i := range snap.Artifacts {
		if snap.Artifacts[i].ID == citedBriefID {
			gotBrief = &snap.Artifacts[i]
		}
	}
	if gotBrief == nil || len(gotBrief.Citations) != 1 || len(gotBrief.UnresolvedQuestions) != 1 || len(gotBrief.Assumptions) != 1 || gotBrief.Involvement != domain.InvolvementCritique || gotBrief.Title != "Cited G1 Brief" {
		t.Fatalf("expected citations, unresolved questions, assumptions, title, and involvement preserved on revisioned artifact.save, got %+v", gotBrief)
	}
	if len(snap.Checkpoints) != 1 || snap.Checkpoints[0].TargetKind != "artifact" || snap.Checkpoints[0].TargetID != citedBriefID || snap.Checkpoints[0].AcceptedText != "Reviewed section 1" || snap.Checkpoints[0].ProposedText != "Draft intro" || snap.Checkpoints[0].NextConcreteAct != "Check section 3" {
		t.Fatalf("expected existing checkpoint fields preserved on partial revisioned update, got %+v", snap.Checkpoints)
	}
}
