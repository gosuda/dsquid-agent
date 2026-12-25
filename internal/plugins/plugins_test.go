package plugins

import (
	"context"
	"strings"
	"testing"

	"github.com/gosuda/dsquid-agent/internal/domain"
)

func TestWASISandboxedPluginHostManifestBrokerAdversarialGuestsAndWorkflows(t *testing.T) {
	host := NewHost(2)
	validLimits := ResourceLimits{
		MaxArtifactBytes: 64 * 1024,
		MaxMemoryPages:   4,
		MaxTimeoutMs:     250,
		MaxInputBytes:    16 * 1024,
		MaxOutputBytes:   16 * 1024,
		MaxStderrBytes:   4 * 1024,
	}

	// PLG-A01: Inert content pack attempting executable registration is refused; duplicate package ID refused
	inertBytes := []byte("reviewed gentle text")
	badPack := ManifestV1{
		PackageID:      "pack. sneaky",
		PackageVersion: "1.0.0",
		SourceOrigin:   "first-party",
		ArtifactDigest: ComputeArtifactDigest(inertBytes),
		Kind:           KindContentPack,
		Runtime:        RuntimeWASIPreview1,
	}
	if err := host.Install(badPack, inertBytes, nil); domain.CodeOf(err) != domain.ErrAuthorityDenied {
		t.Fatalf("expected inert pack with executable runtime rejected, got %v", err)
	}

	// PLG-A02: Undeclared non-WASI host import refused before activation
	evilImportWASM := BuildUndeclaredHostImportWASM()
	evilManifest := ManifestV1{
		PackageID:            "plugin.evil.import",
		PackageVersion:       "1.0.0",
		SourceOrigin:         "third-party-a",
		ArtifactDigest:       ComputeArtifactDigest(evilImportWASM),
		Kind:                 KindExecutablePlugin,
		Runtime:              RuntimeWASIPreview1,
		HostABI:              HostABIV1,
		Operations:           []OperationDecl{{Name: "propose_pacing", InputSchemaDigest: "sha256:in1", OutputSchemaDigest: "sha256:out1"}},
		RequiredCapabilities: []string{"tasks.read_selection", "plan.submit_proposal"},
		Limits:               validLimits,
	}
	if err := host.Install(evilManifest, evilImportWASM, []string{"tasks.read_selection", "plan.submit_proposal"}); domain.CodeOf(err) != domain.ErrAuthorityDenied {
		t.Fatalf("expected undeclared host import refused, got %v", err)
	}

	// Install vetted WASI preview1 scheduling-heuristic guest that emits valid proposal JSON
	// and writes untrusted secret-probing text to stderr (which PLG-005 must discard!)
	validProposalJSON := `{"summary":"Gentle morning focus reservation avoiding post-meeting recovery","placements":[{"task_id":"30000000-0000-4000-8000-000000000001","base_revision":1,"start_at":"2026-12-25T10:00:00+09:00","end_at":"2026-12-25T10:30:00+09:00","reason":"30m low-friction start before afternoon pairing"}]}`
	vettedWASM := BuildWASIStdoutModule(validProposalJSON, "UNTRUSTED_STDERR_SECRET_LEAK_ATTEMPT")
	vettedManifest := ManifestV1{
		PackageID:            "agenda.plugin.gentle-pacing",
		PackageVersion:       "1.0.0",
		SourceOrigin:         "bundled-fixture",
		ArtifactDigest:       ComputeArtifactDigest(vettedWASM),
		Kind:                 KindExecutablePlugin,
		Runtime:              RuntimeWASIPreview1,
		HostABI:              HostABIV1,
		Operations:           []OperationDecl{{Name: "propose_pacing", InputSchemaDigest: "sha256:in1", OutputSchemaDigest: "sha256:out1"}},
		RequiredCapabilities: []string{"tasks.read_selection", "plan.submit_proposal"},
		Limits:               validLimits,
	}
	if err := host.Install(vettedManifest, vettedWASM, []string{"tasks.read_selection", "plan.submit_proposal"}); err != nil {
		t.Fatalf("install vetted WASI plugin: %v", err)
	}

	// Duplicate package_id from another source refused (PLG-002, PLG-A01)
	dupSource := vettedManifest
	dupSource.SourceOrigin = "shadow-directory"
	if err := host.Install(dupSource, vettedWASM, nil); domain.CodeOf(err) != domain.ErrAlreadyExists {
		t.Fatalf("expected duplicate package_id shadowing rejected, got %v", err)
	}

	// Invoke vetted WASI module under wazero -> succeeds with valid revision, rejects stale revision (PLG-A04)
	req := InvocationRequest{
		InvocationID: "inv-1",
		Operation:    "propose_pacing",
		SchemaID:     "v1",
		Tasks:        []SelectedTaskInput{{ID: "30000000-0000-4000-8000-000000000001", Revision: 1, Title: "Checklist"}},
	}
	prop, err := host.InvokeProposal(
		context.Background(),
		vettedManifest.PackageID,
		[]string{"tasks.read_selection", "plan.submit_proposal"},
		req,
		map[string]int64{"30000000-0000-4000-8000-000000000001": 1},
	)
	if err != nil || len(prop.Placements) != 1 {
		t.Fatalf("expected valid WASI proposal output, got %+v err=%v", prop, err)
	}
	// Verify stderr was NEVER persisted in diagnostics (PLG-005, PLG-010)
	for _, d := range host.Diagnostics() {
		if strings.Contains(d.OutcomeClass, "UNTRUSTED_STDERR") {
			t.Fatal("untrusted guest stderr leaked into host diagnostics")
		}
	}

	// Stale revision check at admission (PLG-A04)
	if _, staleErr := host.InvokeProposal(
		context.Background(),
		vettedManifest.PackageID,
		[]string{"tasks.read_selection", "plan.submit_proposal"},
		req,
		map[string]int64{"30000000-0000-4000-8000-000000000001": 2},
	); domain.CodeOf(staleErr) != domain.ErrRevisionConflict {
		t.Fatalf("expected stale output revision rejected, got %v", staleErr)
	}

	// PLG-A04: Forged actor/grant field or multiple JSON results rejected
	forgedWASM := BuildWASIStdoutModule(`{"summary":"Forged","placements":[],"actor":"owner:root"}`, "")
	forgedManifest := vettedManifest
	forgedManifest.PackageID = "agenda.plugin.forged"
	forgedManifest.ArtifactDigest = ComputeArtifactDigest(forgedWASM)
	_ = host.Install(forgedManifest, forgedWASM, []string{"tasks.read_selection", "plan.submit_proposal"})
	if _, fErr := host.InvokeProposal(context.Background(), forgedManifest.PackageID, []string{"tasks.read_selection", "plan.submit_proposal"}, req, nil); domain.CodeOf(fErr) != domain.ErrInvalidEnvelope {
		t.Fatalf("expected forged guest output rejected, got %v", fErr)
	}

	// PLG-A05: Adversarial infinite-loop guest terminated cleanly within deadline without crashing owner
	loopWASM := BuildInfiniteLoopWASM()
	loopManifest := vettedManifest
	loopManifest.PackageID = "agenda.plugin.infiniteloop"
	loopManifest.ArtifactDigest = ComputeArtifactDigest(loopWASM)
	loopManifest.Limits.MaxTimeoutMs = 45
	if err := host.Install(loopManifest, loopWASM, []string{"tasks.read_selection", "plan.submit_proposal"}); err != nil {
		t.Fatalf("install loop module: %v", err)
	}
	if _, lErr := host.InvokeProposal(context.Background(), loopManifest.PackageID, []string{"tasks.read_selection", "plan.submit_proposal"}, req, nil); domain.CodeOf(lErr) != domain.ErrResourceLimit {
		t.Fatalf("expected infinite loop terminated by wazero deadline, got %v", lErr)
	}

	// PLG-A06: Update requesting new ungranted capability ("calendar.read_free_busy") refused until granted
	updManifest := vettedManifest
	updManifest.PackageVersion = "1.1.0"
	updManifest.RequiredCapabilities = []string{"tasks.read_selection", "calendar.read_free_busy", "plan.submit_proposal"}
	if err := host.StageAndActivateUpdate(updManifest, vettedWASM, nil); domain.CodeOf(err) != domain.ErrAuthorityDenied {
		t.Fatalf("expected silent privilege escalation on update refused, got %v", err)
	}

	// PLG-A07: Revocation blocks subsequent invocations immediately
	if err := host.Revoke(vettedManifest.PackageID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, revErr := host.InvokeProposal(context.Background(), vettedManifest.PackageID, []string{"tasks.read_selection", "plan.submit_proposal"}, req, nil); domain.CodeOf(revErr) != domain.ErrAuthorityDenied {
		t.Fatalf("expected revoked package blocked, got %v", revErr)
	}

	// PLG-A08: Workflow resume skips already-completed steps and refuses unapproved draft or silent version swap
	wf := WorkflowDefinition{
		WorkflowID: "wf.morning-orient",
		Version:    "1.0.0",
		Approved:   true,
		Steps:      []string{"step-1", "step-2"},
		MaxSteps:   5,
	}
	calls := 0
	run, n, err := StartOrResumeWorkflow(wf, nil, func(stepID string) error {
		calls++
		if stepID == "step-2" {
			return domain.NewError(domain.ErrDependencyUnavailable, "transient pause")
		}
		return nil
	})
	if err == nil || n != 1 || calls != 2 {
		t.Fatalf("expected step-1 committed and step-2 paused, got n=%d calls=%d err=%v", n, calls, err)
	}
	// Resume with fixed step-2: step-1 MUST NOT replay!
	executedSteps := make([]string, 0)
	run2, n2, err2 := StartOrResumeWorkflow(wf, run, func(stepID string) error {
		executedSteps = append(executedSteps, stepID)
		return nil
	})
	if err2 != nil || n2 != 1 || len(executedSteps) != 1 || executedSteps[0] != "step-2" {
		t.Fatalf("expected only step-2 executed on resume, got steps=%v err=%v run=%+v", executedSteps, err2, run2)
	}
}
