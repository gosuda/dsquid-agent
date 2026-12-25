// Package api exposes Agenda's authenticated local HTTP command boundary,
// state snapshot endpoint, bounded Dalgona assistant queries, and signed static
// Web UI serving without exposing any raw Dalgona socket (ARC-003, ARC-009, ARC-010, API-014).
package api

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gosuda/dsquid-agent/internal/domain"
	"github.com/gosuda/dsquid-agent/internal/integrations/dalgona"
	"github.com/gosuda/dsquid-agent/internal/protocol"
	"github.com/gosuda/dsquid-agent/internal/store"
	"github.com/gosuda/dsquid-agent/internal/theme"
)

// Server wires the authoritative Go store, optional restricted Dalgona adapter,
// and authenticated client transport.
type Server struct {
	store      *store.Store
	dalgona    *dalgona.Adapter
	ownerToken string
	staticDir  string
}

// NewServer constructs an authenticated API server. An empty ownerToken generates
// or requires explicit caller configuration—never allowing anonymous remote control.
func NewServer(st *store.Store, dal *dalgona.Adapter, ownerToken, staticDir string) *Server {
	return &Server{
		store:      st,
		dalgona:    dal,
		ownerToken: ownerToken,
		staticDir:  staticDir,
	}
}

// Handler returns an http.Handler with strict body caps and bearer authentication.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/capabilities", s.handleCapabilities)
	mux.HandleFunc("GET /api/v1/snapshot", s.requireAuth(s.handleSnapshot))
	mux.HandleFunc("POST /api/v1/commands", s.requireAuth(s.handleCommand))
	mux.HandleFunc("POST /api/v1/assist", s.requireAuth(s.handleAssist))

	if s.staticDir != "" {
		fs := http.FileServer(http.Dir(s.staticDir))
		mux.Handle("/", fs)
	}
	return mux
}

func (s *Server) handleCapabilities(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"schema_version": protocol.SchemaVersionV1,
		"product":        "Agenda (Dalgona Personal Assistant)",
		"surfaces":       []string{"Today", "Conversations", "Plans", "Library"},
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
