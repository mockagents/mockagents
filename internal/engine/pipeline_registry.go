package engine

import (
	"sort"
	"sync"

	"github.com/mockagents/mockagents/internal/types"
)

// PipelineRegistry is a thread-safe in-memory store of pipeline definitions.
//
// Pipelines are keyed by (owner tenant id, name): the outer map is the owner
// tenant ("" = global/unowned), and the inner map is name -> definition. A
// tenant-owned definition is visible only to its owner and shadows a global
// definition with the same name. This matches AgentRegistry's tenant boundary
// and lets different tenants safely use the same pipeline name.
//
// The registry also records the on-disk source file each pipeline was loaded
// from (when known) so the GUI editor can write an edited definition back to
// the exact file it came from rather than guessing (REF-07).
type PipelineRegistry struct {
	mu        sync.RWMutex
	pipelines map[string]map[string]*types.PipelineDefinition // owner tenant -> name -> def
	sources   map[string]map[string]string                    // owner tenant -> name -> source path
}

// NewPipelineRegistry creates an empty pipeline registry.
func NewPipelineRegistry() *PipelineRegistry {
	return &PipelineRegistry{
		pipelines: make(map[string]map[string]*types.PipelineDefinition),
		sources:   make(map[string]map[string]string),
	}
}

// Register adds or replaces a pipeline definition, keyed by (owner tenant,
// name). A nil def or one with an empty Metadata.Name is ignored (F-PR-002):
// callers validate first, so these checks only guard programmatic misuse.
// Register leaves any previously recorded source path for the same owner and
// name intact; use RegisterWithSource to set or clear it.
func (r *PipelineRegistry) Register(def *types.PipelineDefinition) {
	if def == nil || def.Metadata.Name == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	owner := def.Metadata.TenantID
	if r.pipelines[owner] == nil {
		r.pipelines[owner] = make(map[string]*types.PipelineDefinition)
	}
	r.pipelines[owner][def.Metadata.Name] = def
}

// RegisterWithSource adds or replaces a pipeline definition and records the
// on-disk file it was loaded from (or written to), keyed by the same owner and
// name. An empty sourcePath clears only that pipeline's recorded source.
func (r *PipelineRegistry) RegisterWithSource(def *types.PipelineDefinition, sourcePath string) {
	if def == nil || def.Metadata.Name == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	owner := def.Metadata.TenantID
	name := def.Metadata.Name
	if r.pipelines[owner] == nil {
		r.pipelines[owner] = make(map[string]*types.PipelineDefinition)
	}
	r.pipelines[owner][name] = def
	if sourcePath == "" {
		if byName := r.sources[owner]; byName != nil {
			delete(byName, name)
			if len(byName) == 0 {
				delete(r.sources, owner)
			}
		}
		return
	}
	if r.sources[owner] == nil {
		r.sources[owner] = make(map[string]string)
	}
	r.sources[owner][name] = sourcePath
}

// Source returns the on-disk file backing the global pipeline named name, or
// "" when it is unknown. Tenant-aware callers should use SourceForTenant with
// the selected definition's owner.
func (r *PipelineRegistry) Source(name string) string {
	return r.SourceForTenant(name, "")
}

// SourceForTenant returns the on-disk file backing the exact (tenantID, name)
// pipeline. It deliberately has no global fallback: callers first resolve a
// visible definition with GetForTenant, then use that definition's owner here.
func (r *PipelineRegistry) SourceForTenant(name, tenantID string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if byName := r.sources[tenantID]; byName != nil {
		return byName[name]
	}
	return ""
}

// GetPipeline retrieves a global pipeline by name. It preserves the
// single-tenant and runner interface while ensuring a tenant-agnostic caller
// cannot accidentally select a tenant-owned definition.
func (r *PipelineRegistry) GetPipeline(name string) *types.PipelineDefinition {
	return r.GetOwnedForTenant(name, "")
}

// GetOwnedForTenant returns the pipeline named name owned by tenantID itself,
// with no global fallback.
func (r *PipelineRegistry) GetOwnedForTenant(name, tenantID string) *types.PipelineDefinition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if byName := r.pipelines[tenantID]; byName != nil {
		return byName[name]
	}
	return nil
}

// GetForTenant returns the named pipeline visible to tenantID: the tenant's
// own definition if present, otherwise the global definition, otherwise nil.
// An empty tenant ID resolves global pipelines only.
func (r *PipelineRegistry) GetForTenant(name, tenantID string) *types.PipelineDefinition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if byName := r.pipelines[tenantID]; byName != nil {
		if def := byName[name]; def != nil {
			return def
		}
	}
	if tenantID != "" {
		if globals := r.pipelines[""]; globals != nil {
			return globals[name]
		}
	}
	return nil
}

// List returns global pipelines sorted by name. Tenant-aware management
// surfaces must use ListForTenant so tenant-owned definitions cannot leak.
func (r *PipelineRegistry) List() []*types.PipelineDefinition {
	return r.ListForTenant("")
}

// ListForTenant returns all pipelines visible to tenantID: globals plus the
// tenant's own definitions, with an owned definition shadowing a same-named
// global, sorted by name.
func (r *PipelineRegistry) ListForTenant(tenantID string) []*types.PipelineDefinition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	merged := make(map[string]*types.PipelineDefinition)
	for name, def := range r.pipelines[""] {
		merged[name] = def
	}
	if tenantID != "" {
		for name, def := range r.pipelines[tenantID] {
			merged[name] = def
		}
	}
	out := make([]*types.PipelineDefinition, 0, len(merged))
	for _, def := range merged {
		out = append(out, def)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Metadata.Name < out[j].Metadata.Name })
	return out
}

// Count returns the number of registered pipelines across all tenants.
func (r *PipelineRegistry) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	n := 0
	for _, byName := range r.pipelines {
		n += len(byName)
	}
	return n
}
