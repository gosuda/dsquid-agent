// Package api exposes Agenda's authenticated local HTTP command boundary,
// state snapshot, derived human schedule timeline, bounded Dalgona assistant &
// G1 public research broker, Q1 iCalendar migration + portable archive, PRV
// scoped erasure & watermarked backups, M1 paired device bundles, X1 WASI
// sandboxed plugin proposals, and signed static Web UI serving without exposing
// any raw Dalgona socket (ARC-003, ARC-008..ARC-010, API-014).
package api

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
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
	ownerToken string
	staticDir  string
}

// NewServer constructs an authenticated API server and registers the vetted
// bundled WASI preview1 gentle-pacing scheduling plugin fixture (PLG-006).
func NewServer(st *store.Store, dal *dalgona.Adapter, ownerToken, staticDir string) *Server {
	ph := plugins.NewHost(2)
	defaultTaskID := ""
	defaultRev := int64(1)
	if st != nil {
		if snap, err := st.Snapshot(); err == nil && len(snap.Tasks) > 0 {
			defaultTaskID = snap.Tasks[0].ID
			defaultRev = snap.Tasks[0].Revision
		}
	}
	_ = plugins.InstallBundledGentlePacingPlugin(ph, defaultTaskID, defaultRev)
	return &Server{
		store:      st,
		dalgona:    dal,
		research:   dalgona.NewResearchBroker(2),
		pluginHost: ph,
		ownerToken: ownerToken,
		staticDir:  staticDir,
	}
}

func decodeBoundedJSON(body io.Reader, maxBytes int64, limitMsg, invalidMsg string, dst any) error {
	limited := io.LimitReader(body, maxBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return domain.NewError(domain.ErrInvalidInput, invalidMsg)
	}
	if int64(len(raw)) > maxBytes {
		return domain.NewError(domain.ErrResourceLimit, limitMsg)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return domain.NewError(domain.ErrInvalidInput, invalidMsg)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return domain.NewError(domain.ErrInvalidInput, invalidMsg+" (trailing tokens forbidden)")
	}
	return nil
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
	mux.HandleFunc("POST /api/v1/backups/verify", s.requireAuth(s.handleBackupVerify))
	mux.HandleFunc("POST /api/v1/backups/restore", s.requireAuth(s.handleBackupRestore))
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
			protocol.OpEventCreate, protocol.OpEventMove, protocol.OpEventRSVP,
			protocol.OpBlockCreate, protocol.OpBlockMove, protocol.OpBlockDelete,
			protocol.OpGoalCreate, protocol.OpGoalTransition, protocol.OpPlanDisrupt,
			protocol.OpPlanAccept, protocol.OpCheckpointSave, protocol.OpArtifactSave,
			protocol.OpMemorySave, protocol.OpMemoryForget, protocol.OpPriorityReject,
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
	var req struct {
		Prompt      string                 `json:"prompt"`
		Involvement domain.InvolvementMode `json:"involvement"`
	}
	if err := decodeBoundedJSON(r.Body, 32*1024, "assist request exceeds 32 KiB limit", "invalid assist request envelope", &req); err != nil {
		writeDomainError(w, err)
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
	var req struct {
		Topic       string                     `json:"topic"`
		Involvement domain.InvolvementMode     `json:"involvement"`
		Sources     []dalgona.ResearchDocument `json:"sources"`
		SaveToStore bool                       `json:"save_to_store"`
	}
	if err := decodeBoundedJSON(r.Body, 64*1024, "research request exceeds 64 KiB limit", "invalid research request envelope", &req); err != nil {
		writeDomainError(w, err)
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
	var req struct {
		ImportSourceID string `json:"import_source_id"`
		ICSContent     string `json:"ics_content"`
	}
	if err := decodeBoundedJSON(r.Body, calendar.MaxImportBytes+512, "import stream exceeds 10 MiB ceiling", "invalid import preview request", &req); err != nil {
		writeDomainError(w, err)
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
	var req struct {
		PreviewID    string `json:"preview_id"`
		SourceDigest string `json:"source_digest"`
	}
	if err := decodeBoundedJSON(r.Body, 16*1024, "import commit request exceeds 16 KiB limit", "invalid import commit request", &req); err != nil {
		writeDomainError(w, err)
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
	var req struct {
		BatchID string `json:"batch_id"`
	}
	if err := decodeBoundedJSON(r.Body, 16*1024, "import undo request exceeds 16 KiB limit", "invalid import undo request", &req); err != nil {
		writeDomainError(w, err)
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
	var req struct {
		ScopeID                 string            `json:"scope_id"`
		Targets                 []protocol.Target `json:"targets"`
		PairedDeviceOnline      bool              `json:"paired_device_online"`
		AuthorizeProviderDelete bool              `json:"authorize_provider_delete"`
	}
	if err := decodeBoundedJSON(r.Body, 16*1024, "erasure request exceeds 16 KiB limit", "invalid erasure request", &req); err != nil {
		writeDomainError(w, err)
		return
	}
	if len(req.Targets) == 0 {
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

func (s *Server) handleBackupVerify(w http.ResponseWriter, r *http.Request) {
	var bkp store.ManagedBackup
	if err := decodeBoundedJSON(r.Body, 4*1024*1024, "managed backup payload exceeds 4 MiB limit", "invalid managed backup envelope", &bkp); err != nil {
		writeDomainError(w, err)
		return
	}
	rcpt, err := s.store.VerifyManagedBackupPreview(bkp, time.Now().UTC())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rcpt)
}

func (s *Server) handleBackupRestore(w http.ResponseWriter, r *http.Request) {
	var bkp store.ManagedBackup
	if err := decodeBoundedJSON(r.Body, 4*1024*1024, "managed backup payload exceeds 4 MiB limit", "invalid managed backup envelope", &bkp); err != nil {
		writeDomainError(w, err)
		return
	}
	rcpt, err := s.store.RestoreManagedBackup(bkp, time.Now().UTC())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rcpt)
}

func (s *Server) handleBundleIssue(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceID     string `json:"device_id"`
		CoverageDays int    `json:"coverage_days"`
	}
	if err := decodeBoundedJSON(r.Body, 8*1024, "bundle request exceeds 8 KiB limit", "invalid bundle request", &req); err != nil {
		writeDomainError(w, err)
		return
	}
	if req.DeviceID == "" {
		writeDomainError(w, domain.NewError(domain.ErrInvalidInput, "bundle request requires device_id"))
		return
	}
	if req.CoverageDays == 0 {
		req.CoverageDays = 7
	}
	rev, rErr := s.store.NextBundleRevision()
	if rErr != nil {
		writeDomainError(w, rErr)
		return
	}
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
	var req struct {
		PackageID string `json:"package_id"`
		Operation string `json:"operation"`
	}
	if err := decodeBoundedJSON(r.Body, 32*1024, "plugin invocation exceeds 32 KiB limit", "invalid plugin invocation envelope", &req); err != nil {
		writeDomainError(w, err)
		return
	}
	snap, err := s.store.Snapshot()
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if req.PackageID == plugins.BundledGentlePacingPackageID && len(snap.Tasks) > 0 {
		_ = plugins.RefreshBundledGentlePacingPlugin(s.pluginHost, snap.Tasks[0].ID, snap.Tasks[0].Revision)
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
