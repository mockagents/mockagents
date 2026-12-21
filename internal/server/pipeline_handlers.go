package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/mockagents/mockagents/internal/audit"
	"github.com/mockagents/mockagents/internal/config"
	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/tenancy"
	"github.com/mockagents/mockagents/internal/types"
)

// maxPipelineBodyBytes caps the JSON a caller may PUT to the pipeline write
// endpoint. Pipeline definitions are small; 1 MiB stops an unbounded ReadAll
// from OOMing the process (mirrors the validate handler's cap).
const maxPipelineBodyBytes = 1 << 20

const pipelineOwnerQuery = "owner"

var errPipelineSourceConflict = errors.New("pipeline source identity conflict")

// PipelineRunRequest is the wire contract for executing a registered pipeline.
// SessionID is optional; when omitted the HTTP request id becomes the run's
// session id so independent calls cannot accidentally share agent turn state.
type PipelineRunRequest struct {
	Input     string `json:"input"`
	SessionID string `json:"session_id,omitempty"`
}

// pipelineRunError preserves completed nodes when a later node fails. This is
// particularly useful for parallel pipelines and trajectory assertions: the
// caller can see what ran instead of receiving an opaque error only.
type pipelineRunError struct {
	Error string `json:"error"`
	// Code classifies the failure so a caller can react without parsing Error.
	// A pipeline that references an agent nobody loaded needs a different
	// response from a scenario that failed to match — the first is fixed by
	// loading a definition, the second by editing one — and telling them apart
	// by substring is the kind of coupling that breaks on a reworded message.
	Code   string                 `json:"code,omitempty"`
	Result *engine.PipelineResult `json:"result,omitempty"`
}

// Run failure codes. Stable wire values: a client may switch on them.
const (
	// runErrMissingDependency: a node names an agent that is not loaded for
	// this caller. Note that the run DID start — refs resolve at node-execution
	// time, so nodes before the missing one have already run and advanced their
	// session state.
	runErrMissingDependency = "missing_dependency"
	// runErrInvalidPipeline: the definition itself cannot be executed (unknown
	// topology, a cycle). No node ran.
	runErrInvalidPipeline = "invalid_pipeline"
	// runErrNodeFailed: a node executed and failed. The default.
	runErrNodeFailed = "node_failed"
)

// pipelineRunErrorCode classifies a run failure. errors.Is sees through
// errors.Join, so a parallel run whose failures include a missing agent is
// still reported as a missing dependency.
func pipelineRunErrorCode(err error) string {
	switch {
	case errors.Is(err, engine.ErrAgentNotFound):
		return runErrMissingDependency
	case errors.Is(err, engine.ErrUnknownTopology), errors.Is(err, engine.ErrPipelineCycle):
		return runErrInvalidPipeline
	default:
		return runErrNodeFailed
	}
}

// PipelineHandlers serves the /api/v1/pipelines endpoints. Reads (list +
// detail) are a thin façade over the registry; the write path (PUT, REF-07)
// validates an edited definition, persists it atomically to its source file,
// re-registers it, and audits the change.
type PipelineHandlers struct {
	Registry *engine.PipelineRegistry
	// Executor runs registered definitions through the same Engine used by the
	// provider adapters. Nil means execution is not configured (read/edit
	// endpoints can still be used independently in focused tests).
	Executor *engine.PipelineExecutor
	// AgentRegistry resolves pipeline agent refs during write validation.
	// Nil skips the cross-document ref check.
	AgentRegistry *engine.AgentRegistry
	// AgentsDir is where a newly-named pipeline (no known source file) is
	// written. Empty disables writing pipelines that have no source.
	AgentsDir string
	// Recorder records pipeline.saved events. Nil = audit disabled.
	Recorder *audit.Recorder
	Logger   *slog.Logger
	// writeMu serializes the read-version → write → re-register sequence so
	// two concurrent saves can't interleave.
	writeMu sync.Mutex
}

// RunPipeline handles POST /api/v1/pipelines/{name}/run.
func (h *PipelineHandlers) RunPipeline(w http.ResponseWriter, r *http.Request) {
	if h.Registry == nil || h.Executor == nil {
		writeError(w, http.StatusServiceUnavailable, "pipeline execution not configured")
		return
	}
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "missing pipeline name")
		return
	}
	def := h.Registry.GetForTenant(name, engine.TenantIDFromContext(r.Context()))
	if def == nil {
		writeError(w, http.StatusNotFound, "pipeline not found")
		return
	}

	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, maxPipelineBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req PipelineRunRequest
	if err := dec.Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if err := ensureJSONEOF(dec); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.Input) == "" {
		writeError(w, http.StatusBadRequest, "input is required")
		return
	}
	if req.SessionID == "" {
		req.SessionID = requestIDFromContext(r.Context())
		if req.SessionID == "" { // bare handler tests or custom embedding
			req.SessionID = generateRequestID()
		}
	}

	result, err := h.Executor.RunContext(r.Context(), def, req.Input, req.SessionID)
	var denied *quotaDenial
	if errors.As(err, &denied) {
		// A node was refused by the tenant's quota: report it like the
		// provider call that node stands for (429/402), not as a broken
		// pipeline.
		writeQuotaDenial(w, denied)
		return
	}
	if err != nil {
		// The definition exists, but one or more nodes could not execute. 422
		// distinguishes a valid HTTP request from a runnable pipeline and keeps
		// any completed node trajectory available to the caller.
		writeJSON(w, http.StatusUnprocessableEntity, pipelineRunError{
			Error:  err.Error(),
			Code:   pipelineRunErrorCode(err),
			Result: result,
		})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// ensureJSONEOF rejects concatenated JSON values while allowing trailing
// whitespace. Decoder.Decode alone would silently accept the first value.
func ensureJSONEOF(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("request body must contain exactly one JSON object")
		}
		return fmt.Errorf("invalid JSON: %w", err)
	}
	return nil
}

// PipelineSummary is the row shape returned by ListPipelines. It
// mirrors AgentSummary so the GUI can reuse its card layout.
type PipelineSummary struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Topology    string `json:"topology"`
	AgentCount  int    `json:"agent_count"`
	EdgeCount   int    `json:"edge_count"`
}

// ListPipelines handles GET /api/v1/pipelines.
func (h *PipelineHandlers) ListPipelines(w http.ResponseWriter, r *http.Request) {
	if h.Registry == nil {
		writeJSON(w, http.StatusOK, []PipelineSummary{})
		return
	}
	defs := h.Registry.ListForTenant(engine.TenantIDFromContext(r.Context()))
	out := make([]PipelineSummary, 0, len(defs))
	for _, def := range defs {
		out = append(out, summarizePipeline(def))
	}
	writeJSON(w, http.StatusOK, out)
}

// GetPipeline handles GET /api/v1/pipelines/{name}. Returns the full
// PipelineDefinition — the GUI DAG viewer consumes nodes + edges
// directly from this shape — and sets an ETag the editor echoes back as
// If-Match on PUT for optimistic concurrency.
func (h *PipelineHandlers) GetPipeline(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "missing pipeline name")
		return
	}
	if h.Registry == nil {
		writeError(w, http.StatusNotFound, "pipeline registry not configured")
		return
	}
	def, ok := h.pipelineForRequest(w, r, name)
	if !ok {
		return
	}
	if def == nil {
		writeError(w, http.StatusNotFound, "pipeline not found")
		return
	}
	if ver, err := h.pipelineVersion(name, def.Metadata.TenantID); err == nil && ver != "" {
		w.Header().Set("ETag", `"`+ver+`"`)
	}
	writeJSON(w, http.StatusOK, def)
}

// pipelineForRequest resolves the ordinary caller-visible pipeline unless an
// explicit owner query is present. Explicit owner selection is a cross-tenant
// management operation, so it requires a resolved platform principal even
// though ordinary GET remains available to viewers. A present but empty owner
// selects the unowned global definition, which makes a shadowed global
// inspectable and editable. Exact selection never applies global fallback.
func (h *PipelineHandlers) pipelineForRequest(w http.ResponseWriter, r *http.Request, name string) (*types.PipelineDefinition, bool) {
	owners, explicit := r.URL.Query()[pipelineOwnerQuery]
	if !explicit {
		return h.Registry.GetForTenant(name, engine.TenantIDFromContext(r.Context())), true
	}
	if len(owners) != 1 {
		writeError(w, http.StatusBadRequest, "owner query parameter must be specified exactly once")
		return nil, false
	}
	principal := tenancy.PrincipalFrom(r.Context())
	if principal == nil {
		writeError(w, http.StatusUnauthorized, "explicit pipeline owner selection requires authentication")
		return nil, false
	}
	if principal.Role != tenancy.RolePlatform {
		writeError(w, http.StatusForbidden, "explicit pipeline owner selection requires the platform role")
		return nil, false
	}
	return h.Registry.GetOwnedForTenant(name, owners[0]), true
}

// UpdatePipeline handles PUT /api/v1/pipelines/{name}: validate an edited
// definition, then persist it atomically to its source file and re-register it
// so the change is live immediately (REF-07).
func (h *PipelineHandlers) UpdatePipeline(w http.ResponseWriter, r *http.Request) {
	if h.Registry == nil {
		writeError(w, http.StatusNotFound, "pipeline registry not configured")
		return
	}
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "missing pipeline name")
		return
	}
	// Without an owner selector, PUT updates the caller-visible pipeline and
	// preserves tenant-first/global-fallback behavior. A platform operator may
	// explicitly select one exact owner (including owner= for the global); exact
	// selection never falls back to another owner.
	existing, ok := h.pipelineForRequest(w, r, name)
	if !ok {
		return
	}
	if existing == nil {
		writeError(w, http.StatusNotFound, "pipeline not found")
		return
	}

	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, maxPipelineBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		writeError(w, http.StatusBadRequest, "reading body: "+err.Error())
		return
	}

	var def types.PipelineDefinition
	if err := json.Unmarshal(body, &def); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}

	// The path name is authoritative: the body must agree, and the name must be
	// a single safe path segment (the structural kebab-case rule is re-checked
	// by ValidateBytes below; this guards the filesystem path directly).
	if def.Metadata.Name != name {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("metadata.name %q does not match path %q", def.Metadata.Name, name))
		return
	}
	if !safePipelineName(name) {
		writeError(w, http.StatusBadRequest, "invalid pipeline name")
		return
	}
	// Ownership is an authorization boundary selected from the authenticated
	// request context, not a mutable request-body field. Require the body to
	// preserve the owner returned by GET so an edit cannot move a definition
	// into another tenant or into the global namespace.
	if def.Metadata.TenantID != existing.Metadata.TenantID {
		writeError(w, http.StatusBadRequest, "metadata.tenant_id does not match the existing pipeline owner")
		return
	}

	// Marshal to YAML and run it through the same validator the CLI/editor use,
	// plus the cross-document agent-ref check. Never write on invalid input.
	yamlBytes, err := yaml.Marshal(&def)
	if err != nil {
		writeServerError(w, fmt.Errorf("marshaling pipeline: %w", err))
		return
	}
	report := config.ValidateBytes(yamlBytes)
	refErrs := h.validateAgentRefs(&def, existing.Metadata.TenantID)
	if len(report.Errors) > 0 || len(refErrs) > 0 {
		writeJSON(w, http.StatusUnprocessableEntity, ValidateResponse{
			OK:     false,
			Kind:   report.Kind,
			Errors: append(report.Errors, refErrs...),
		})
		return
	}

	// Serialize the read-version → write → re-register sequence.
	h.writeMu.Lock()
	defer h.writeMu.Unlock()

	// Resolve and inspect the target while holding the write lock. If a recorded
	// source changed identity, or an otherwise synthesized destination is already
	// occupied by a different document, never overwrite it. The ETag comparison
	// uses the same bytes whose identity was checked.
	owner := existing.Metadata.TenantID
	target, current, err := h.currentPipelineWriteTarget(name, owner)
	if err != nil {
		if errors.Is(err, errPipelineSourceConflict) {
			writeError(w, http.StatusConflict, "pipeline source no longer matches the selected owner and name; reload configuration before retrying")
			return
		}
		writeServerError(w, fmt.Errorf("inspecting pipeline source: %w", err))
		return
	}
	ifMatch := strings.Trim(r.Header.Get("If-Match"), `"`)
	if ifMatch == "" {
		writeError(w, http.StatusPreconditionRequired, "If-Match header required (echo the ETag from GET)")
		return
	}
	if ifMatch != current {
		writeError(w, http.StatusPreconditionFailed, "pipeline changed since it was loaded; reload and re-apply")
		return
	}

	// Keep the source's framing: a pipeline loaded from a .json file must stay
	// JSON, or the next start fails to parse it and silently drops the
	// pipeline (the agent and MCP write paths already do this — review P-10).
	data, err := config.EncodeForPath(target, yamlBytes)
	if err != nil {
		writeServerError(w, fmt.Errorf("encoding pipeline: %w", err))
		return
	}
	if err := atomicWriteFile(target, data); err != nil {
		writeServerError(w, fmt.Errorf("writing pipeline: %w", err))
		return
	}

	// Re-register so the edit is live immediately, retaining the source path.
	h.Registry.RegisterWithSource(&def, target)

	if h.Recorder != nil {
		h.Recorder.RecordHTTP(r, audit.EventPipelineSaved, name,
			audit.MarshalDetails(map[string]any{"file": filepath.Base(target)}))
	}
	if h.Logger != nil {
		h.Logger.Info("pipeline saved", "name", name, "file", filepath.Base(target))
	}

	// We wrote data to target, so the new file hash is hashHex(data).
	w.Header().Set("ETag", `"`+hashHex(data)+`"`)
	writeJSON(w, http.StatusOK, &def)
}

// validateAgentRefs checks every pipeline agent ref in the selected OWNER's
// scope, returning per-ref validation errors (the same shape the validator
// emits). Tenant-owned agents win, with the established global fallback.
//
// Owner scope matters for explicit platform edits: the operator's own tenant
// must neither satisfy nor reject a dependency belonging to the selected
// owner. Empty ownership resolves global agents only.
func (h *PipelineHandlers) validateAgentRefs(def *types.PipelineDefinition, owner string) []*config.ValidationError {
	if h.AgentRegistry == nil {
		return nil
	}
	var errs []*config.ValidationError
	for i, node := range def.Spec.Agents {
		if node.Ref == "" {
			continue // the per-document validator already flags empty refs
		}
		if h.AgentRegistry.GetForTenant(node.Ref, owner) == nil {
			errs = append(errs, &config.ValidationError{
				Field:      fmt.Sprintf("spec.agents[%d].ref", i),
				Message:    fmt.Sprintf("pipeline references unknown agent %q", node.Ref),
				Suggestion: fmt.Sprintf("Add an agent with metadata.name: %s, or fix the ref.", node.Ref),
			})
		}
	}
	return errs
}

// pipelineVersion returns an opaque content hash used as an ETag for optimistic
// concurrency. It hashes the source file bytes when a source path is known (so
// an out-of-band edit on disk is detected), otherwise the canonical marshaled
// definition.
func (h *PipelineHandlers) pipelineVersion(name, owner string) (string, error) {
	// A definition without a recorded source can still have an occupied
	// synthesized destination. Hash those bytes too so GET's ETag and PUT's
	// serialized source check observe the same version.
	if target, err := h.resolveTargetFile(name, owner); err == nil {
		if data, err := os.ReadFile(target); err == nil {
			return hashHex(data), nil
		}
		// File vanished or cannot currently be read: preserve the historical
		// in-memory fallback. PUT performs the authoritative read and reports an
		// actual I/O error before writing.
	}
	def := h.Registry.GetOwnedForTenant(name, owner)
	if def == nil {
		return "", nil
	}
	data, err := yaml.Marshal(def)
	if err != nil {
		return "", err
	}
	return hashHex(data), nil
}

// currentPipelineWriteTarget resolves the exact path for an update and returns
// the version of the current bytes after proving those bytes are one valid
// Pipeline document with the selected owner and name. Missing files retain the
// established in-memory ETag behavior and may be created; occupied paths are
// never treated as free destinations.
func (h *PipelineHandlers) currentPipelineWriteTarget(name, owner string) (string, string, error) {
	target, err := h.resolveTargetFile(name, owner)
	if err != nil {
		return "", "", err
	}
	data, err := os.ReadFile(target)
	if err == nil {
		if err := validatePipelineSourceIdentity(data, name, owner); err != nil {
			return "", "", err
		}
		return target, hashHex(data), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", "", err
	}

	def := h.Registry.GetOwnedForTenant(name, owner)
	if def == nil {
		return "", "", fmt.Errorf("%w: selected definition is no longer registered", errPipelineSourceConflict)
	}
	canonical, err := yaml.Marshal(def)
	if err != nil {
		return "", "", err
	}
	return target, hashHex(canonical), nil
}

// validatePipelineSourceIdentity rejects malformed, multi-document, wrong-kind,
// renamed, or re-owned files before the write path can replace them. Structural
// validation and identity decoding both operate on the same bytes used for the
// ETag comparison.
func validatePipelineSourceIdentity(data []byte, name, owner string) error {
	report := config.ValidateBytes(data)
	if report.Kind != types.PipelineKind || len(report.Errors) != 0 {
		return fmt.Errorf("%w: target is not one valid Pipeline document", errPipelineSourceConflict)
	}

	var current types.PipelineDefinition
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if err := yaml.Unmarshal(data, &current); err != nil {
		return fmt.Errorf("%w: decoding target: %v", errPipelineSourceConflict, err)
	}
	if current.Kind != types.PipelineKind || current.Metadata.Name != name || current.Metadata.TenantID != owner {
		return fmt.Errorf("%w: target identity does not match selected pipeline", errPipelineSourceConflict)
	}
	return nil
}

// resolveTargetFile returns the file to write the pipeline to: its recorded
// source when known, otherwise a tenant-prefixed name under AgentsDir for an
// owned pipeline or <AgentsDir>/<name>.yaml for a global one. The synthesized
// path is confined to AgentsDir as defense in depth.
func (h *PipelineHandlers) resolveTargetFile(name, owner string) (string, error) {
	if src := h.Registry.SourceForTenant(name, owner); src != "" {
		return src, nil
	}
	if h.AgentsDir == "" {
		return "", fmt.Errorf("no agents directory configured; cannot persist a new pipeline file")
	}
	filename := name
	if owner != "" {
		filename = sanitizeFilenamePart(owner) + "." + name
	}
	target := filepath.Join(h.AgentsDir, filename+".yaml")
	absDir, err := filepath.Abs(h.AgentsDir)
	if err != nil {
		return "", err
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	if absTarget != absDir && !strings.HasPrefix(absTarget, absDir+string(os.PathSeparator)) {
		return "", fmt.Errorf("resolved pipeline path escapes the agents directory")
	}
	return target, nil
}

// atomicWriteFile writes data to path via a temp file in the same directory
// plus a rename, so a crash mid-write can't truncate a live config.
func atomicWriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".pipeline-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op once the rename has consumed it
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func hashHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// safePipelineName rejects names that aren't a single safe path segment.
func safePipelineName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsAny(name, `/\`) && !strings.Contains(name, "..")
}

func summarizePipeline(def *types.PipelineDefinition) PipelineSummary {
	return PipelineSummary{
		Name:        def.Metadata.Name,
		Description: def.Metadata.Description,
		Topology:    def.Spec.Topology,
		AgentCount:  len(def.Spec.Agents),
		EdgeCount:   len(def.Spec.Edges),
	}
}
