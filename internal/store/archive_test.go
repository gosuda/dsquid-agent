package store

import (
	"strings"
	"testing"

	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/protocol"
)

func TestQ1ICSImportCommitUndoReimportAndPortableArchive(t *testing.T) {
	st, err := Open(":memory:", nil, nil, "linux-host", nil)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	auth := protocol.AuthContext{
		PrincipalScope: "owner:local",
		DeviceID:       "linux-host",
		OwnerEpoch:     st.ActiveEpoch(),
		LocalOwner:     true,
	}

	icsPayload := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:q1-event-1@example.org",
		"SUMMARY:Imported Quiet Studio Block",
		"DTSTART:20261226T050000Z",
		"DTEND:20261226T060000Z",
		"END:VEVENT",
		"BEGIN:VTODO",
		"UID:q1-todo-1@example.org",
		"SUMMARY:Imported Accessibility Audit",
		"DUE;VALUE=DATE:20261229",
		"END:VTODO",
		"END:VCALENDAR",
	}, "\r\n")

	prev, err := st.PreviewICSImport("ics-source-1", []byte(icsPayload))
	if err != nil {
		t.Fatalf("preview import: %v", err)
	}
	if prev.MappedCount != 2 {
		t.Fatalf("expected 2 mapped entries, got %+v", prev)
	}

	batch, err := st.CommitICSImport(auth, prev.PreviewID, prev.SourceDigest)
	if err != nil {
		t.Fatalf("commit import: %v", err)
	}
	if len(batch.CreatedEventIDs) != 1 || len(batch.CreatedTaskIDs) != 1 {
		t.Fatalf("expected 1 event and 1 task created, got %+v", batch)
	}

	// Portable archive export quarantines effects and omits secrets (PRV-019)
	arch, err := st.BuildPortableArchive(false)
	if err != nil {
		t.Fatalf("build archive: %v", err)
	}
	if arch.LiveSecretsIncluded || !strings.Contains(arch.ICSExport.ICSContent, "Imported Quiet Studio Block") {
		t.Fatalf("unexpected archive content: %+v", arch)
	}

	// Undo batch before edits succeeds cleanly AND clears source fingerprints so re-importing works! (DOM-013, CAL-017)
	if err := st.UndoICSImportBatch(batch.BatchID); err != nil {
		t.Fatalf("undo batch: %v", err)
	}
	snapAfterUndo, err := st.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if len(snapAfterUndo.Tasks) != 0 || len(snapAfterUndo.Events) != 0 {
		t.Fatalf("expected imported records removed after undo, got tasks=%d events=%d", len(snapAfterUndo.Tasks), len(snapAfterUndo.Events))
	}

	// Re-previewing the exact same source ("ics-source-1") after undo MUST map both records again rather than marking duplicate!
	prevRetry, err := st.PreviewICSImport("ics-source-1", []byte(icsPayload))
	if err != nil || prevRetry.MappedCount != 2 || prevRetry.DuplicateCount != 0 {
		t.Fatalf("expected undone .ics source re-mappable (2 mapped, 0 duplicate), got %+v err=%v", prevRetry, err)
	}

	// Verify DOM-013 protection: if user edits an imported task, batch undo refuses to clobber the user's newer edit!
	batch2, err := st.CommitICSImport(auth, prevRetry.PreviewID, prevRetry.SourceDigest)
	if err != nil {
		t.Fatalf("second commit: %v", err)
	}
	tkID := batch2.CreatedTaskIDs[0]
	editCmd := `{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000811","idempotency_key":"00000000-0000-4000-8000-000000000812","operation":"task.ready","target":{"kind":"task","id":"` + tkID + `"},"precondition":{"kind":"revision","revision":0},"payload":{}}`
	if rep := st.Dispatch(auth, []byte(editCmd)); rep.Outcome != protocol.OutcomeCommitted {
		t.Fatalf("edit imported task: %+v", rep)
	}
	if err := st.UndoICSImportBatch(batch2.BatchID); domain.CodeOf(err) != domain.ErrRevisionConflict {
		t.Fatalf("expected revision_conflict preserving later user edit on undo, got %v", err)
	}
}
