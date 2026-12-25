package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

// SelectedTaskInput is the immutable, minimal task projection passed to a scheduling plugin (PLG-004, PRV-005).
type SelectedTaskInput struct {
	ID         string `json:"id"`
	Revision   int64  `json:"revision"`
	Title      string `json:"title"`
	MinMinutes int    `json:"min_minutes,omitempty"`
}

// FreeBusyInterval exposes only busy spans without shared descriptions or private prep notes (PLG-004, PRV-006).
type FreeBusyInterval struct {
	StartAt   string `json:"start_at"`
	EndAt     string `json:"end_at"`
	Uncertain bool   `json:"uncertain"`
}

// InvocationRequest is serialized to the fresh WASI preview1 guest's stdin (PLG-005).
type InvocationRequest struct {
	InvocationID string              `json:"invocation_id"`
	Operation    string              `json:"operation"`
	SchemaID     string              `json:"schema_id"`
	Tasks        []SelectedTaskInput `json:"tasks"`
	BusySpans    []FreeBusyInterval  `json:"busy_spans"`
}

// ProposedBlockPlacement is one untrusted proposal item returned by the guest (PLG-005).
type ProposedBlockPlacement struct {
	TaskID       string `json:"task_id"`
	BaseRevision int64  `json:"base_revision"`
	StartAt      string `json:"start_at"`
	EndAt        string `json:"end_at"`
	Reason       string `json:"reason"`
}

// GuestProposalOutput is the strict closed JSON schema admitted on guest stdout (PLG-005, PLG-008).
// Any guest-asserted actor, grant, or extra field is rejected!
type GuestProposalOutput struct {
	Summary    string                   `json:"summary"`
	Placements []ProposedBlockPlacement `json:"placements"`
}

// PluginDiagnostic records content-free invocation telemetry (PLG-005, PLG-010, PRV-013).
type PluginDiagnostic struct {
	PackageID      string `json:"package_id"`
	ArtifactDigest string `json:"artifact_digest"`
	Operation      string `json:"operation"`
	GrantRevision  int64  `json:"grant_revision"`
	OutcomeClass   string `json:"outcome_class"`
	DurationMs     int64  `json:"duration_ms"`
}

type installedPackage struct {
	manifest      ManifestV1
	artifact      []byte
	hostGrants    []string
	grantRevision int64
	revoked       bool
}

// Host supervises package admission, atomic updates, revocation fences, and
// fresh-per-invocation wazero WASI preview1 execution (PLG-002..PLG-010, ARC-008).
type Host struct {
	mu            sync.Mutex
	packages      map[string]*installedPackage
	activeCancels map[string]map[string]context.CancelFunc // packageID -> invocationID -> cancel
	workerSem     chan struct{}
	diagnostics   []PluginDiagnostic
}

// NewHost constructs a bounded WASI preview1 plugin supervisor.
func NewHost(maxConcurrency int) *Host {
	if maxConcurrency < 1 {
		maxConcurrency = 2
	}
	return &Host{
		packages:      make(map[string]*installedPackage),
		activeCancels: make(map[string]map[string]context.CancelFunc),
		workerSem:     make(chan struct{}, maxConcurrency),
		diagnostics:   make([]PluginDiagnostic, 0, 32),
	}
}

// Install admits a new extension package, rejecting duplicate package_id claims
// or undeclared imports without executing any guest code during discovery/install (PLG-002, PLG-003).
func (h *Host) Install(m ManifestV1, artifact []byte, initialGrants []string) error {
	if err := ValidateManifestAndArtifact(m, artifact); err != nil {
		return err
	}
	if m.Kind == KindExecutablePlugin {
		if err := validateWASIImportsOnly(artifact, m.Limits); err != nil {
			return err
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if existing, exists := h.packages[m.PackageID]; exists {
		if existing.manifest.SourceOrigin != m.SourceOrigin {
			return domain.NewError(domain.ErrAlreadyExists, "ambiguous duplicate package_id across sources refused (PLG-002)")
		}
		return domain.NewError(domain.ErrAlreadyExists, "package already installed; use StageAndActivateUpdate")
	}

	artifactCopy := make([]byte, len(artifact))
	copy(artifactCopy, artifact)
	grantsCopy := append([]string(nil), initialGrants...)

	h.packages[m.PackageID] = &installedPackage{
		manifest:      m,
		artifact:      artifactCopy,
		hostGrants:    grantsCopy,
		grantRevision: 1,
	}
	return nil
}

// StageAndActivateUpdate validates a new version before atomic activation without
// silently granting new required privileges or mutating in-flight pinned invocations (PLG-009).
func (h *Host) StageAndActivateUpdate(m ManifestV1, artifact []byte, newlyApprovedGrants []string) error {
	if err := ValidateManifestAndArtifact(m, artifact); err != nil {
		return err
	}
	if m.Kind == KindExecutablePlugin {
		if err := validateWASIImportsOnly(artifact, m.Limits); err != nil {
			return err
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	cur, ok := h.packages[m.PackageID]
	if !ok {
		return domain.NewError(domain.ErrNotFound, "package not installed")
	}
	if cur.manifest.SourceOrigin != m.SourceOrigin {
		return domain.NewError(domain.ErrAuthorityDenied, "update source_origin does not match installed package origin")
	}

	effectiveGrants := cur.hostGrants
	if newlyApprovedGrants != nil {
		effectiveGrants = append([]string(nil), newlyApprovedGrants...)
	}
	// PLG-003 / PLG-009: An enabled package cannot silently gain privileges through an update!
	grantMap := make(map[string]bool, len(effectiveGrants))
	for _, g := range effectiveGrants {
		grantMap[g] = true
	}
	for _, reqCap := range m.RequiredCapabilities {
		if !grantMap[reqCap] {
			return domain.NewError(domain.ErrAuthorityDenied, fmt.Sprintf("updated package requests ungranted capability %q; explicit new grant required (PLG-009)", reqCap))
		}
	}

	artifactCopy := make([]byte, len(artifact))
	copy(artifactCopy, artifact)
	h.packages[m.PackageID] = &installedPackage{
		manifest:      m,
		artifact:      artifactCopy,
		hostGrants:    effectiveGrants,
		grantRevision: cur.grantRevision + 1,
		revoked:       cur.revoked,
	}
	return nil
}

// Revoke blocks subsequent admissions immediately and terminates all active
// invocations for packageID without claiming to retract earlier disclosures (PLG-010).
func (h *Host) Revoke(packageID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	pkg, ok := h.packages[packageID]
	if !ok {
		return domain.NewError(domain.ErrNotFound, "package not found")
	}
	pkg.revoked = true
	pkg.grantRevision++
	for invID, cancel := range h.activeCancels[packageID] {
		cancel()
		delete(h.activeCancels[packageID], invID)
	}
	return nil
}

// InvokeProposal executes a fresh WASI preview1 guest instance under wazero with
// strict linear memory caps, finite deadline, bounded stdin/stdout, discarded stderr,
// zero inherited env/filesystem/sockets, and post-invocation revision & revocation checks (PLG-004..PLG-010).
func (h *Host) InvokeProposal(
	parentCtx context.Context,
	packageID string,
	invocationScope []string,
	req InvocationRequest,
	currentTaskRevisions map[string]int64,
) (*GuestProposalOutput, error) {
	select {
	case h.workerSem <- struct{}{}:
		defer func() { <-h.workerSem }()
	default:
		return nil, domain.NewError(domain.ErrResourceLimit, "plugin worker concurrency saturated; core and reminders unaffected (ARC-008, PLG-007)")
	}

	// Pin immutable snapshot of installed package at admission (PLG-009)
	h.mu.Lock()
	pkg, ok := h.packages[packageID]
	if !ok {
		h.mu.Unlock()
		return nil, domain.NewError(domain.ErrNotFound, "plugin package not found")
	}
	if pkg.revoked {
		h.mu.Unlock()
		return nil, domain.NewError(domain.ErrAuthorityDenied, "plugin package authority has been revoked (PLG-010)")
	}
	if pkg.manifest.Kind != KindExecutablePlugin {
		h.mu.Unlock()
		return nil, domain.NewError(domain.ErrAuthorityDenied, "extension kind does not hold executable authority (PLG-001)")
	}
	pinnedManifest := pkg.manifest
	pinnedArtifact := pkg.artifact
	pinnedGrantRev := pkg.grantRevision
	eff := EffectiveAuthority(pinnedManifest.RequiredCapabilities, pkg.hostGrants, invocationScope)
	for _, needed := range []string{"tasks.read_selection", "plan.submit_proposal"} {
		if !eff[needed] {
			h.recordDiagLocked(pinnedManifest, req.Operation, pinnedGrantRev, "authority_denied", 0)
			h.mu.Unlock()
			return nil, domain.NewError(domain.ErrAuthorityDenied, fmt.Sprintf("missing effective capability %q in intersection of manifest, grant, and invocation scope (PLG-004)", needed))
		}
	}
	opDeclared := false
	for _, op := range pinnedManifest.Operations {
		if op.Name == req.Operation {
			opDeclared = true
			break
		}
	}
	if !opDeclared {
		h.recordDiagLocked(pinnedManifest, req.Operation, pinnedGrantRev, "undeclared_operation", 0)
		h.mu.Unlock()
		return nil, domain.NewError(domain.ErrUnsupportedOperation, "operation not declared in plugin manifest")
	}

	timeout := time.Duration(pinnedManifest.Limits.MaxTimeoutMs) * time.Millisecond
	invCtx, cancel := context.WithTimeout(parentCtx, timeout)
	if h.activeCancels[packageID] == nil {
		h.activeCancels[packageID] = make(map[string]context.CancelFunc)
	}
	h.activeCancels[packageID][req.InvocationID] = cancel
	h.mu.Unlock()

	defer func() {
		cancel()
		h.mu.Lock()
		delete(h.activeCancels[packageID], req.InvocationID)
		h.mu.Unlock()
	}()

	started := time.Now()
	stdinBytes, err := json.Marshal(req)
	if err != nil || len(stdinBytes) > pinnedManifest.Limits.MaxInputBytes {
		return nil, domain.NewError(domain.ErrResourceLimit, "invocation request exceeds max_input_bytes")
	}

	rtCfg := wazero.NewRuntimeConfigInterpreter().
		WithMemoryLimitPages(pinnedManifest.Limits.MaxMemoryPages).
		WithCloseOnContextDone(true)
	rt := wazero.NewRuntimeWithConfig(invCtx, rtCfg)
	defer func() { _ = rt.Close(context.Background()) }()

	if _, err := wasi_snapshot_preview1.Instantiate(invCtx, rt); err != nil {
		return nil, domain.NewError(domain.ErrDependencyUnavailable, "failed to instantiate WASI preview1 host")
	}

	stdoutBuf := &cappedBuffer{limit: pinnedManifest.Limits.MaxOutputBytes}
	stderrBuf := &cappedBuffer{limit: pinnedManifest.Limits.MaxStderrBytes} // PLG-005: bounded & discarded!

	modCfg := wazero.NewModuleConfig().
		WithName("").
		WithStdin(bytes.NewReader(stdinBytes)).
		WithStdout(stdoutBuf).
		WithStderr(stderrBuf)
	// Notice: Zero WithEnv, zero WithFS/WithFSConfig, zero host sockets! (PLG-005, PLG-A03)

	_, runErr := rt.InstantiateWithConfig(invCtx, pinnedArtifact, modCfg)
	elapsedMs := time.Since(started).Milliseconds()

	// Note: stderrBuf is intentionally never persisted or logged (PLG-005).
	_ = stderrBuf

	if runErr != nil {
		outcomeClass := "guest_trap_or_abort"
		if invCtx.Err() != nil {
			outcomeClass = "deadline_or_canceled"
		} else if stdoutBuf.overflowed {
			outcomeClass = "stdout_limit_exceeded"
		}
		h.recordDiag(pinnedManifest, req.Operation, pinnedGrantRev, outcomeClass, elapsedMs)
		return nil, domain.NewError(domain.ErrResourceLimit, "plugin invocation terminated ("+outcomeClass+"); partial output discarded (PLG-008)")
	}
	if stdoutBuf.overflowed {
		h.recordDiag(pinnedManifest, req.Operation, pinnedGrantRev, "stdout_limit_exceeded", elapsedMs)
		return nil, domain.NewError(domain.ErrResourceLimit, "plugin stdout exceeded max_output_bytes")
	}

	rawOut := stdoutBuf.buf.Bytes()
	if len(rawOut) == 0 || !utf8.Valid(rawOut) {
		h.recordDiag(pinnedManifest, req.Operation, pinnedGrantRev, "malformed_utf8_or_empty", elapsedMs)
		return nil, domain.NewError(domain.ErrInvalidEnvelope, "plugin emitted empty or invalid UTF-8 stdout (PLG-005, PLG-008)")
	}

	var proposal GuestProposalOutput
	dec := json.NewDecoder(bytes.NewReader(rawOut))
	dec.DisallowUnknownFields() // Rejects guest-asserted actor, grant, or extra fields (PLG-004, PLG-005)!
	if err := dec.Decode(&proposal); err != nil {
		h.recordDiag(pinnedManifest, req.Operation, pinnedGrantRev, "invalid_output_schema", elapsedMs)
		return nil, domain.NewError(domain.ErrInvalidEnvelope, "plugin output failed strict proposal schema validation")
	}
	// Reject multiple concatenated JSON results (PLG-A04)
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		h.recordDiag(pinnedManifest, req.Operation, pinnedGrantRev, "multiple_json_results", elapsedMs)
		return nil, domain.NewError(domain.ErrInvalidEnvelope, "plugin emitted trailing or multiple JSON results (PLG-A04)")
	}
	if err := domain.ValidateTitle(proposal.Summary); err != nil {
		return nil, err
	}

	// Revalidate revocation BEFORE admitting proposal (PLG-010, PLG-A07)
	h.mu.Lock()
	stillValid := h.packages[packageID] != nil && !h.packages[packageID].revoked
	h.mu.Unlock()
	if !stillValid {
		h.recordDiag(pinnedManifest, req.Operation, pinnedGrantRev, "revoked_before_admission", elapsedMs)
		return nil, domain.NewError(domain.ErrAuthorityDenied, "package revoked prior to proposal admission; output discarded (PLG-010)")
	}

	// Revalidate every proposed placement against current task revisions (ARC-005, PLG-004, PLG-A04)
	for _, pl := range proposal.Placements {
		curRev, exists := currentTaskRevisions[pl.TaskID]
		if !exists || curRev != pl.BaseRevision {
			h.recordDiag(pinnedManifest, req.Operation, pinnedGrantRev, "stale_output_revision", elapsedMs)
			return nil, domain.NewError(domain.ErrRevisionConflict, fmt.Sprintf("plugin proposal references stale or ungranted task %q revision", pl.TaskID))
		}
	}

	h.recordDiag(pinnedManifest, req.Operation, pinnedGrantRev, "proposal_admitted", elapsedMs)
	return &proposal, nil
}

// Diagnostics returns content-free plugin execution records (PLG-010).
func (h *Host) Diagnostics() []PluginDiagnostic {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]PluginDiagnostic, len(h.diagnostics))
	copy(out, h.diagnostics)
	return out
}

// ListInstalled returns installed extension manifests and active grant states.
func (h *Host) ListInstalled() []ManifestV1 {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]ManifestV1, 0, len(h.packages))
	for _, p := range h.packages {
		if !p.revoked {
			out = append(out, p.manifest)
		}
	}
	return out
}

func validateWASIImportsOnly(artifact []byte, limits ResourceLimits) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(limits.MaxTimeoutMs)*time.Millisecond)
	defer cancel()
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(limits.MaxMemoryPages))
	defer func() { _ = rt.Close(context.Background()) }()

	compiled, err := rt.CompileModule(ctx, artifact)
	if err != nil {
		return domain.NewError(domain.ErrInvalidEnvelope, "invalid WebAssembly module binary: "+err.Error())
	}
	for _, fn := range compiled.ImportedFunctions() {
		modName, fnName, _ := fn.Import()
		if modName != "wasi_snapshot_preview1" {
			return domain.NewError(domain.ErrAuthorityDenied, fmt.Sprintf("undeclared non-WASI host import %s.%s refused before activation (PLG-003, PLG-A02)", modName, fnName))
		}
	}
	return nil
}

type cappedBuffer struct {
	buf        bytes.Buffer
	limit      int
	overflowed bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if c.buf.Len()+len(p) > c.limit {
		c.overflowed = true
		return 0, io.ErrShortWrite
	}
	return c.buf.Write(p)
}

func (h *Host) recordDiag(m ManifestV1, op string, grantRev int64, outcome string, durMs int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.recordDiagLocked(m, op, grantRev, outcome, durMs)
}

func (h *Host) recordDiagLocked(m ManifestV1, op string, grantRev int64, outcome string, durMs int64) {
	h.diagnostics = append(h.diagnostics, PluginDiagnostic{
		PackageID:      m.PackageID,
		ArtifactDigest: m.ArtifactDigest,
		Operation:      op,
		GrantRevision:  grantRev,
		OutcomeClass:   outcome,
		DurationMs:     durMs,
	})
}
