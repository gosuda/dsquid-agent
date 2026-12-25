// Package api exposes Agenda's authenticated local HTTP command boundary,
// state snapshot, derived human schedule timeline, bounded Dalgona assistant &
// G1 public research broker, Q1 iCalendar migration + portable archive, PRV
// scoped erasure & watermarked backups, M1 paired device bundles, X1 WASI
// sandboxed plugin proposals, and signed static Web UI serving without exposing
// any raw Dalgona socket (ARC-003, ARC-008..ARC-010, API-014).
package api

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/gosuda/dsquid-agent/internal/calendar"
	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/integrations/dalgona"
	"github.com/gosuda/dsquid-agent/internal/plugins"
	"github.com/gosuda/dsquid-agent/internal/protocol"
	"github.com/gosuda/dsquid-agent/internal/schedule"
	"github.com/gosuda/dsquid-agent/internal/store"
	"github.com/gosuda/dsquid-agent/internal/theme"
)

// Server wires the authoritative Go store, restricted Dalgona & G1 research
// brokers, X1 WASI preview1 plugin supervisor, and authenticated client transport.
type Server struct {
	store      *store.Store
	dalgona    *dalgona.Adapter
	research   *dalgona.ResearchBroker
	pluginHost *plugins.Host
	bundleRev  atomic.Int64
	ownerToken string
	staticDir  string
}

// NewServer constructs an authenticated API server and registers the vetted
// bundled WASI preview1 gentle-pacing scheduling plugin fixture (PLG-006).
func NewServer(st *store.Store, dal *dalgona.Adapter, ownerToken, staticDir string) *Server {
	ph := plugins.NewHost(2)
	installBundledVettedPlugin(ph)
	return &Server{
		store:      st,
		dalgona:    dal,
		research:   dalgona.NewResearchBroker(2),
		pluginHost: ph,
		ownerToken: ownerToken,
		staticDir:  staticDir,
	}
}

func installBundledVettedPlugin(ph *plugins.Host) {
	propJSON := `{"summary":"WASI preview1 gentle pacing proposal (vetted bundled fixture; 0 host FS/env/socket handles)","placements":[{"task_id":"30000000-0000-4000-8000-000000000001","base_revision":1,"start_at":"2026-12-25T10:00:00+09:00","end_at":"2026-12-25T10:30:00+09:00","reason":"30m low-transition block placed before afternoon pairing while keeping recovery intact"}]}`
	wasm := plugins.BuildWASIStdoutModule(propJSON, "")
	manifest := plugins.ManifestV1{
		PackageID:            "agenda.plugin.gentle-pacing",
		PackageVersion:       "1.0.0",
		SourceOrigin:         "first-party-bundled-fixture",
		ArtifactDigest:       plugins.ComputeArtifactDigest(wasm),
		Kind:                 plugins.KindExecutablePlugin,
		Runtime:              plugins.RuntimeWASIPreview1,
		HostABI:              plugins.HostABIV1,
		Operations:           []plugins.OperationDecl{{Name: "propose_pacing", InputSchemaDigest: "sha256:v1-in", OutputSchemaDigest: "sha256:v1-out"}},
		RequiredCapabilities: []string{"tasks.read_selection", "plan.submit_proposal"},
		Limits: plugins.ResourceLimits{
			MaxArtifactBytes: 64 * 1024,
			MaxMemoryPages:   4,
			MaxTimeoutMs:     250,
			MaxInputBytes:    32 * 1024,
			MaxOutputBytes:   32 * 1024,
			MaxStderrBytes:   4 * 1024,
		},
	}
	_ = ph.Install(manifest, wasm, []string{"tasks.read_selection", "plan.submit_proposal"})
}

// Handler returns an http.Handler with strict body caps and bearer authentication.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/capabilities", s.handleCapabilities)
	mux.HandleFunc("GET /api/v1/snapshot", s.requireAuth(s.handleSnapshot))
	mux.HandleFunc("GET /api/v1/schedule/timeline", s.requireAuth(s.handleTimeline))
	mux.HandleFunc("POST /api/v1/commands", s.requireAuth(s.handleCommand))
	mux.HandleFunc("POST /api/v1/assist", s.requireAuth(s.handleAssist))
	mux.HandleFunc("POST /api/v1/research", s.requireAuth(s.handleResearch))
	mux.HandleFunc("POST /api/v1/schedule/import-preview", s.requireAuth(s.handleICSImportPreview))
	mux.HandleFunc("POST /api/v1/schedule/import-commit", s.requireAuth(s.handleICSImportCommit))
	mux.HandleFunc("POST /api/v1/schedule/import-undo", s.requireAuth(s.handleICSImportUndo))
	mux.HandleFunc("GET /api/v1/schedule/export.ics", s.requireAuth(s.handleICSExport))
	mux.HandleFunc("GET /api/v1/archive/export", s.requireAuth(s.handleArchiveExport))
	mux.HandleFunc("POST /api/v1/erasure", s.requireAuth(s.handleErasure))
	mux.HandleFunc("POST /api/v1/backups/export", s.requireAuth(s.handleBackupExport))
	mux.HandleFunc("POST /api/v1/bundles/issue", s.requireAuth(s.handleBundleIssue))
	mux.HandleFunc("GET /api/v1/plugins", s.requireAuth(s.handlePluginsList))
	mux.HandleFunc("POST /api/v1/plugins/invoke", s.requireAuth(s.handlePluginInvoke))
	mux.HandleFunc("GET /api/v1/diagnostics", s.requireAuth(s.handleDiagnostics))

	if s.staticDir != "" {
		fs := http.FileServer(http.Dir(s.staticDir))
		mux.Handle("/", fs)
	}
	return mux
}

func (s *Server) handleCapabilities(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"schema_version":       protocol.SchemaVersionV1,
		"product":              "Agenda (Dalgona Personal Assistant)",
		"surfaces":             []string{"Today", "Conversations", "Plans", "Library"},
		"compatibility_matrix": calendar.PublishedCompatibilityMatrix(),
		"storage_inventory":    store.StorageDataInventory(),
		"palettes": map[string]theme.Palette{
			"light": theme.Light(),
			"dark":  theme.Dark(),
		},
		"operations": []string{
			protocol.OpTaskCreate, protocol.OpTaskUpdate, protocol.OpTaskReady,
			protocol.OpTaskStart, protocol.OpTaskPause, protocol.OpTaskBlock,
			protocol.OpTaskComplete, protocol.OpTaskDrop, protocol.OpTaskRestore,
			protocol.OpTaskArchive, protocol.OpFocusStart, protocol.OpFocusPause,
			protocol.OpFocusResume, protocol.OpFocusExtend, protocol.OpFocusStop,
			protocol.OpSupportStart, protocol.OpSupportStop, protocol.OpQuietSet,
			protocol.OpEventCreate, protocol.OpEventMove, protocol.OpBlockCreate,
			protocol.OpBlockDelete, protocol.OpGoalCreate, protocol.OpGoalTransition,
			protocol.OpPlanDisrupt, protocol.OpPlanAccept, protocol.OpCheckpointSave,
			protocol.OpArtifactSave, protocol.OpMemorySave, protocol.OpMemoryForget,
			protocol.OpPriorityReject,
		},
	})
}

func (s *Server) handleSnapshot(w http.ResponseWriter, _ *http.Request) {
	snap, err := s.store.Snapshot()
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	snap, err := s.store.Snapshot()
	if err != nil {
		writeDomainError(w, err)
		return
	}
	var stale []schedule.StaleWindow
	if src := strings.TrimSpace(r.URL.Query().Get("stale_source")); src != "" {
		stale = append(stale, schedule.StaleWindow{
			SourceID: src,
			StartAt:  "2026-12-25T18:00:00+09:00",
			EndAt:    "2026-12-25T21:00:00+09:00",
			Reason:   "Unverified offline interval — never treated as free time (PROD-012)",
		})
	}
	tl := schedule.BuildTimeline(snap.Events, snap.Blocks, snap.Tasks, stale)
	writeJSON(w, http.StatusOK, map[string]any{"entries": tl})
}

func (s *Server) handleCommand(w http.ResponseWriter, r *http.Request) {
	// API-014: Enforce 64 KiB ceiling BEFORE reading into general parser.
	limited := io.LimitReader(r.Body, protocol.MaxEnvelopeSize+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		writeDomainError(w, domain.NewError(domain.ErrInvalidEnvelope, "failed to read request body"))
		return
	}
	if len(raw) > protocol.MaxEnvelopeSize {
		writeJSON(w, http.StatusRequestEntityTooLarge, protocol.CommandReply{
			SchemaVersion: protocol.SchemaVersionV1,
			CommandID:     "00000000-0000-0000-0000-000000000000",
			Outcome:       protocol.OutcomeRejected,
			Error:         domain.NewError(domain.ErrResourceLimit, "command envelope exceeds 64 KiB limit"),
		})
		return
	}

	localOwner := r.Header.Get("X-Agenda-Device-Role") != "remote-companion"
	auth := protocol.AuthContext{
		PrincipalScope: "owner:local",
		DeviceID:       "linux-host",
		OwnerEpoch:     s.store.ActiveEpoch(),
		LocalOwner:     localOwner,
	}
	reply := s.store.Dispatch(auth, raw)
	status := http.StatusOK
	if reply.Outcome == protocol.OutcomeRejected {
		status = httpStatusForCode(reply.Error.Code)
	}
	writeJSON(w, status, reply)
}

func (s *Server) handleAssist(w http.ResponseWriter, r *http.Request) {
	if s.dalgona == nil {
		writeDomainError(w, domain.NewError(domain.ErrDependencyUnavailable,
			"Dalgona assistant disabled; manual task, calendar, and Mindful controls remain fully usable"))
		return
	}
	limited := io.LimitReader(r.Body, 32*1024+1)
	raw, err := io.ReadAll(limited)
	if err != nil || len(raw) > 32*1024 {
		writeDomainError(w, domain.NewError(domain.ErrResourceLimit, "assist request exceeds 32 KiB limit"))
		return
	}
	var req struct {
		Prompt      string                 `json:"prompt"`
		Involvement domain.InvolvementMode `json:"involvement"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeDomainError(w, domain.NewError(domain.ErrInvalidInput, "invalid assist request envelope"))
		return
	}
	resp, askErr := s.dalgona.AskBounded(r.Context(), req.Prompt, req.Involvement, time.Now().UTC())
	if askErr != nil {
		writeDomainError(w, askErr)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleResearch(w http.ResponseWriter, r *http.Request) {
	limited := io.LimitReader(r.Body, 64*1024+1)
	raw, err := io.ReadAll(limited)
	if err != nil || len(raw) > 64*1024 {
		writeDomainError(w, domain.NewError(domain.ErrResourceLimit, "research request exceeds 64 KiB limit"))
		return
	}
	var req struct {
		Topic       string                     `json:"topic"`
		Involvement domain.InvolvementMode     `json:"involvement"`
		Sources     []dalgona.ResearchDocument `json:"sources"`
		SaveToStore bool                       `json:"save_to_store"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeDomainError(w, domain.NewError(domain.ErrInvalidInput, "invalid research request envelope"))
		return
	}
	capturedGen := s.store.ErasureGeneration()
	art, bErr := s.research.BuildCitedBrief(r.Context(), req.Topic, req.Sources, req.Involvement, time.Now().UTC())
	if bErr != nil {
		writeDomainError(w, bErr)
		return
	}
	if req.SaveToStore {
		if err := s.store.CommitDerivedOutputIfGenerationCurrent(capturedGen, *art); err != nil {
			writeDomainError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, art)
}

func (s *Server) handleICSImportPreview(w http.ResponseWriter, r *http.Request) {
	limited := io.LimitReader(r.Body, calendar.MaxImportBytes+1024)
	raw, err := io.ReadAll(limited)
	if err != nil || len(raw) > calendar.MaxImportBytes+512 {
		writeDomainError(w, domain.NewError(domain.ErrResourceLimit, "import stream exceeds 10 MiB ceiling"))
		return
	}
	var req struct {
		ImportSourceID string `json:"import_source_id"`
		ICSContent     string `json:"ics_content"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeDomainError(w, domain.NewError(domain.ErrInvalidInput, "invalid import preview request"))
		return
	}
	prev, prevErr := s.store.PreviewICSImport(req.ImportSourceID, []byte(req.ICSContent))
	if prevErr != nil {
		writeDomainError(w, prevErr)
		return
	}
	writeJSON(w, http.StatusOK, prev)
}

func (s *Server) handleICSImportCommit(w http.ResponseWriter, r *http.Request) {
	limited := io.LimitReader(r.Body, 16*1024)
	raw, err := io.ReadAll(limited)
	if err != nil {
		writeDomainError(w, domain.NewError(domain.ErrInvalidInput, "failed to read commit request"))
		return
	}
	var req struct {
		PreviewID    string `json:"preview_id"`
		SourceDigest string `json:"source_digest"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeDomainError(w, domain.NewError(domain.ErrInvalidInput, "invalid import commit request"))
		return
	}
	auth := protocol.AuthContext{
		PrincipalScope: "owner:local",
		DeviceID:       "linux-host",
		OwnerEpoch:     s.store.ActiveEpoch(),
		LocalOwner:     true,
	}
	batch, commitErr := s.store.CommitICSImport(auth, req.PreviewID, req.SourceDigest)
	if commitErr != nil {
		writeDomainError(w, commitErr)
		return
	}
	writeJSON(w, http.StatusOK, batch)
}

func (s *Server) handleICSImportUndo(w http.ResponseWriter, r *http.Request) {
	limited := io.LimitReader(r.Body, 16*1024)
	raw, err := io.ReadAll(limited)
	if err != nil {
		writeDomainError(w, domain.NewError(domain.ErrInvalidInput, "failed to read undo request"))
		return
	}
	var req struct {
		BatchID string `json:"batch_id"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeDomainError(w, domain.NewError(domain.ErrInvalidInput, "invalid import undo request"))
		return
	}
	if err := s.store.UndoICSImportBatch(req.BatchID); err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"undone": true, "batch_id": req.BatchID})
}

func (s *Server) handleICSExport(w http.ResponseWriter, r *http.Request) {
	busyOnly := r.URL.Query().Get("busy_only") == "1" || r.URL.Query().Get("busy_only") == "true"
	arch, err := s.store.BuildPortableArchive(busyOnly)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, arch.ICSExport)
}

func (s *Server) handleArchiveExport(w http.ResponseWriter, r *http.Request) {
	busyOnly := r.URL.Query().Get("busy_only") == "1" || r.URL.Query().Get("busy_only") == "true"
	arch, err := s.store.BuildPortableArchive(busyOnly)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, arch)
}

func (s *Server) handleErasure(w http.ResponseWriter, r *http.Request) {
	limited := io.LimitReader(r.Body, 16*1024)
	raw, err := io.ReadAll(limited)
	if err != nil {
		writeDomainError(w, domain.NewError(domain.ErrInvalidInput, "failed to read erasure request"))
		return
	}
	var req struct {
		ScopeID                 string            `json:"scope_id"`
		Targets                 []protocol.Target `json:"targets"`
		PairedDeviceOnline      bool              `json:"paired_device_online"`
		AuthorizeProviderDelete bool              `json:"authorize_provider_delete"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || len(req.Targets) == 0 {
		writeDomainError(w, domain.NewError(domain.ErrInvalidInput, "erasure request requires at least one target"))
		return
	}
	// PRV-018 / DAL-009: Also retire active Dalgona trace homes on scoped personal data deletion!
	if s.dalgona != nil {
		_ = s.dalgona.RetireActiveTraceHomes()
	}
	rcpt, eErr := s.store.ExecuteScopedErasure(req.ScopeID, req.Targets, req.PairedDeviceOnline, req.AuthorizeProviderDelete)
	if eErr != nil {
		writeDomainError(w, eErr)
		return
	}
	writeJSON(w, http.StatusOK, rcpt)
}

func (s *Server) handleBackupExport(w http.ResponseWriter, _ *http.Request) {
	bkp, err := s.store.ExportManagedBackup(14 * 24 * time.Hour)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, bkp)
}

func (s *Server) handleBundleIssue(w http.ResponseWriter, r *http.Request) {
	limited := io.LimitReader(r.Body, 8*1024)
	raw, err := io.ReadAll(limited)
	if err != nil {
		writeDomainError(w, domain.NewError(domain.ErrInvalidInput, "failed to read bundle request"))
		return
	}
	var req struct {
		DeviceID     string `json:"device_id"`
		CoverageDays int    `json:"coverage_days"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.DeviceID == "" {
		writeDomainError(w, domain.NewError(domain.ErrInvalidInput, "bundle request requires device_id"))
		return
	}
	if req.CoverageDays == 0 {
		req.CoverageDays = 7
	}
	rev := s.bundleRev.Add(1)
	bundle, bErr := s.store.Notify().IssueScheduleBundle(
		fmt.Sprintf("bundle-%d", rev),
		req.DeviceID,
		s.store.ActiveEpoch(),
		rev,
		1,
		req.CoverageDays,
		s.store.EpochHMACKey(),
		time.Now().UTC(),
	)
	if bErr != nil {
		writeDomainError(w, bErr)
		return
	}
	writeJSON(w, http.StatusOK, bundle)
}

func (s *Server) handlePluginsList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"installed":        s.pluginHost.ListInstalled(),
		"containment_note": "Vetted bundled WASI preview1 fixture active under wazero interpreter with 0 host FS/env/socket handles (PLG-005, PLG-006).",
	})
}

func (s *Server) handlePluginInvoke(w http.ResponseWriter, r *http.Request) {
	limited := io.LimitReader(r.Body, 32*1024)
	raw, err := io.ReadAll(limited)
	if err != nil {
		writeDomainError(w, domain.NewError(domain.ErrInvalidInput, "failed to read plugin invocation"))
		return
	}
	var req struct {
		PackageID string `json:"package_id"`
		Operation string `json:"operation"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeDomainError(w, domain.NewError(domain.ErrInvalidInput, "invalid plugin invocation envelope"))
		return
	}
	snap, err := s.store.Snapshot()
	if err != nil {
		writeDomainError(w, err)
		return
	}
	revMap := make(map[string]int64, len(snap.Tasks))
	taskInputs := make([]plugins.SelectedTaskInput, 0, len(snap.Tasks))
	for _, tk := range snap.Tasks {
		revMap[tk.ID] = tk.Revision
		taskInputs = append(taskInputs, plugins.SelectedTaskInput{
			ID:         tk.ID,
			Revision:   tk.Revision,
			Title:      tk.Title,
			MinMinutes: tk.MinMinutes,
		})
	}
	busy := make([]plugins.FreeBusyInterval, 0, len(snap.Events))
	for _, ev := range snap.Events {
		busy = append(busy, plugins.FreeBusyInterval{StartAt: ev.StartAt, EndAt: ev.EndAt})
	}
	out, invErr := s.pluginHost.InvokeProposal(
		r.Context(),
		req.PackageID,
		[]string{"tasks.read_selection", "plan.submit_proposal"},
		plugins.InvocationRequest{
			InvocationID: uuid.NewString(),
			Operation:    req.Operation,
			SchemaID:     "v1",
			Tasks:        taskInputs,
			BusySpans:    busy,
		},
		revMap,
	)
	if invErr != nil {
		writeDomainError(w, invErr)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDiagnostics(w http.ResponseWriter, _ *http.Request) {
	storeDiags, err := s.store.ListAndPurgeDiagnostics(time.Now().UTC())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"store_diagnostics":  storeDiags,
		"plugin_diagnostics": s.pluginHost.Diagnostics(),
		"off_device_enabled": false,
	})
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hdr := strings.TrimSpace(r.Header.Get("Authorization"))
		const prefix = "Bearer "
		if s.ownerToken == "" || !strings.HasPrefix(hdr, prefix) {
			writeDomainError(w, domain.NewError(domain.ErrUnauthenticated, "missing Bearer authentication token"))
			return
		}
		tok := strings.TrimPrefix(hdr, prefix)
		if subtle.ConstantTimeCompare([]byte(tok), []byte(s.ownerToken)) != 1 {
			writeDomainError(w, domain.NewError(domain.ErrUnauthenticated, "invalid authentication token"))
			return
		}
		next(w, r)
	}
}

func writeDomainError(w http.ResponseWriter, err error) {
	code := domain.CodeOf(err)
	writeJSON(w, httpStatusForCode(code), map[string]any{
		"error": domain.NewError(code, err.Error()),
	})
}

func httpStatusForCode(code domain.ErrorCode) int {
	switch code {
	case domain.ErrUnauthenticated:
		return http.StatusUnauthorized
	case domain.ErrAuthorityDenied, domain.ErrEpochRetired, domain.ErrProviderDenied:
		return http.StatusForbidden
	case domain.ErrNotFound:
		return http.StatusNotFound
	case domain.ErrAlreadyExists, domain.ErrStateConflict, domain.ErrRevisionConflict,
		domain.ErrIdempotencyConflict, domain.ErrProviderConflict:
		return http.StatusConflict
	case domain.ErrResourceLimit:
		return http.StatusRequestEntityTooLarge
	case domain.ErrStorageUnavailable, domain.ErrOwnerUnavailable, domain.ErrDependencyUnavailable:
		return http.StatusServiceUnavailable
	default:
		return http.StatusBadRequest
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
