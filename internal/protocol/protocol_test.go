package protocol

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

type fixtureManifest struct {
	Cases []struct {
		ID             string          `json:"id"`
		Name           string          `json:"name"`
		ExpectedSchema string          `json:"expected_schema"`
		ExpectedDomain string          `json:"expected_domain"`
		Command        json.RawMessage `json:"command"`
	} `json:"cases"`
}

func TestAll22CheckedInSpecificationFixtures(t *testing.T) {
	path := filepath.Join("..", "..", "spec", "fixtures", "cases.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixtures: %v", err)
	}
	var manifest fixtureManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	if len(manifest.Cases) != 22 {
		t.Fatalf("expected 22 fixtures, got %d", len(manifest.Cases))
	}

	for _, tc := range manifest.Cases {
		t.Run(tc.ID+"_"+tc.Name, func(t *testing.T) {
			env, rawPayload, envErr := DecodeAndValidateEnvelope(tc.Command)
			var opErr error
			if envErr == nil {
				_, opErr = ValidateOperationPayload(env, rawPayload.(map[string]any))
			}

			switch {
			case tc.ExpectedSchema == "invalid":
				if envErr == nil && opErr == nil {
					t.Fatalf("fixture %s expected rejection, but passed", tc.ID)
				}
			case tc.ExpectedSchema == "valid" && tc.ExpectedDomain == "reject":
				// Counterexamples FIX-016 and FIX-017 pass wire envelope structure
				// and MUST be rejected by domain/operation validation (API-015).
				if envErr != nil {
					t.Fatalf("fixture %s expected structural envelope decode pass, got %v", tc.ID, envErr)
				}
				if opErr == nil {
					t.Fatalf("fixture %s expected domain invariant rejection, got nil", tc.ID)
				}
			case tc.ExpectedSchema == "valid" && tc.ExpectedDomain == "not-evaluated":
				if envErr != nil || opErr != nil {
					t.Fatalf("fixture %s expected valid pass, got env=%v op=%v", tc.ID, envErr, opErr)
				}
			}
		})
	}
}

func TestKeyedDigestJCSInvarianceAndDuplicateKeyRejection(t *testing.T) {
	epochKey := []byte("0123456789abcdef0123456789abcdef")

	msgA := []byte(`{
		"schema_version": "1",
		"command_id": "00000000-0000-4000-8000-000000000001",
		"idempotency_key": "00000000-0000-4000-8000-000000000101",
		"operation": "task.create",
		"target": {"kind": "task", "id": "00000000-0000-4000-8000-0000000002AB"},
		"precondition": {"kind": "absent"},
		"payload": {"title": "회의 준비"}
	}`)
	// Reordered keys, different transport command_id, lowercase UUID -> MUST produce identical digest (API-A02).
	msgB := []byte(`{
		"payload": {"title": "회의 준비"},
		"precondition": {"kind": "absent"},
		"target": {"id": "00000000-0000-4000-8000-0000000002ab", "kind": "task"},
		"operation": "task.create",
		"idempotency_key": "00000000-0000-4000-8000-000000000101",
		"command_id": "00000000-0000-4000-8000-000000000999",
		"schema_version": "1"
	}`)

	envA, payA, err := DecodeAndValidateEnvelope(msgA)
	if err != nil {
		t.Fatalf("decode A: %v", err)
	}
	envB, payB, err := DecodeAndValidateEnvelope(msgB)
	if err != nil {
		t.Fatalf("decode B: %v", err)
	}
	dA, err := ComputeKeyedDigest(epochKey, envA, payA)
	if err != nil {
		t.Fatalf("digest A: %v", err)
	}
	dB, err := ComputeKeyedDigest(epochKey, envB, payB)
	if err != nil {
		t.Fatalf("digest B: %v", err)
	}
	if dA != dB {
		t.Fatalf("expected identical JCS digest, got %s vs %s", dA, dB)
	}

	// Duplicate JSON key rejection (API-003, API-014)
	dup := []byte(`{
		"schema_version": "1",
		"command_id": "00000000-0000-4000-8000-000000000001",
		"idempotency_key": "00000000-0000-4000-8000-000000000101",
		"operation": "task.create",
		"target": {"kind": "task", "id": "00000000-0000-4000-8000-000000000201"},
		"precondition": {"kind": "absent"},
		"payload": {"title": "First", "title": "Second"}
	}`)
	if _, _, err := DecodeAndValidateEnvelope(dup); domain.CodeOf(err) != domain.ErrInvalidEnvelope {
		t.Fatalf("expected duplicate JSON key rejected, got %v", err)
	}
}

func TestRevisionedMutationsRejectAbsentPreconditionsAndUnknownFields(t *testing.T) {
	invalidEnvelopes := []string{
		`{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000001","idempotency_key":"00000000-0000-4000-8000-000000000101","operation":"event.move","target":{"kind":"event","id":"00000000-0000-4000-8000-000000000201"},"precondition":{"kind":"absent"},"payload":{"start_at":"2026-12-25T15:00:00Z","end_at":"2026-12-25T16:00:00Z"}}`,
		`{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000001","idempotency_key":"00000000-0000-4000-8000-000000000101","operation":"block.move","target":{"kind":"block","id":"00000000-0000-4000-8000-000000000201"},"precondition":{"kind":"absent"},"payload":{"start_at":"2026-12-25T15:00:00Z","end_at":"2026-12-25T16:00:00Z"}}`,
		`{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000001","idempotency_key":"00000000-0000-4000-8000-000000000101","operation":"block.delete","target":{"kind":"block","id":"00000000-0000-4000-8000-000000000201"},"precondition":{"kind":"absent"},"payload":{}}`,
		`{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000001","idempotency_key":"00000000-0000-4000-8000-000000000101","operation":"goal.transition","target":{"kind":"goal","id":"00000000-0000-4000-8000-000000000201"},"precondition":{"kind":"absent"},"payload":{"state":"paused"}}`,
		`{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000001","idempotency_key":"00000000-0000-4000-8000-000000000101","operation":"memory.forget","target":{"kind":"memory","id":"00000000-0000-4000-8000-000000000201"},"precondition":{"kind":"absent"},"payload":{}}`,
		`{"schema_version":"1","command_id":"00000000-0000-4000-8000-000000000001","idempotency_key":"00000000-0000-4000-8000-000000000101","operation":"event.create","target":{"kind":"event","id":"00000000-0000-4000-8000-000000000201"},"precondition":{"kind":"absent"},"payload":{"title":"Sync","unexpected_secret":true}}`,
	}
	for i, raw := range invalidEnvelopes {
		env, pay, err := DecodeAndValidateEnvelope([]byte(raw))
		if err != nil {
			t.Fatalf("case %d unexpected envelope decode error: %v", i, err)
		}
		if _, opErr := ValidateOperationPayload(env, pay.(map[string]any)); domain.CodeOf(opErr) != domain.ErrInvalidEnvelope {
			t.Fatalf("case %d expected ErrInvalidEnvelope, got %v", i, opErr)
		}
	}
}
