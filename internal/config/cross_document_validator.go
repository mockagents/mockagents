package config

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// ValidateDocuments runs cross-document reference checks across a
// collection of loaded Agent, Pipeline, TestSuite, and MCPServer
// definitions. It is the second pass after the per-document
// validators (ValidateAgent / ValidatePipeline / ValidateTestSuite /
// ValidateMCPServer) — it catches references that are syntactically
// valid within their own document but structurally impossible
// because the referenced peer does not exist in the same directory.
//
// Rules:
//
//   - Every Pipeline's spec.agents[].ref must name a loaded Agent.
//   - Every TestSuite's spec.target.agent must name a loaded Agent.
//   - Every TestSuite's spec.target.pipeline must name a loaded
//     Pipeline.
//   - Every TestSuite assertion with node_id set must target a
//     pipeline AND the node_id must exist in that pipeline's
//     spec.agents[].id list.
//
// Returns nil when the collection is internally consistent.
//
// ValidateDocuments does not modify its input. Errors are keyed on
// the file path + yaml.Node pair of the *referring* document (not
// the missing target), so an operator sees "test-suite.yaml:10:5
// references unknown agent support-agent" rather than a generic
// "unknown reference" message.
func ValidateDocuments(docs *Documents) *ValidationErrorList {
	if docs == nil {
		return nil
	}

	var errs []*ValidationError
	firstSearchProvider := make(map[string]string, len(docs.SearchServices))
	for _, sr := range docs.SearchServices {
		if sr == nil || sr.Definition == nil {
			continue
		}
		provider := sr.Definition.Spec.Provider
		if prev, duplicate := firstSearchProvider[provider]; duplicate {
			ctx := &validationContext{file: sr.FilePath, node: sr.Node}
			ctx.addError("spec.provider", fmt.Sprintf("search provider %q is already defined by %s", provider, prev), "Keep one SearchService per provider.")
			errs = append(errs, ctx.errors...)
		} else {
			firstSearchProvider[provider] = sr.FilePath
		}
	}
	firstVectorFile := make(map[string]string, len(docs.Vectors))
	for _, vr := range docs.Vectors {
		if vr == nil || vr.Definition == nil || vr.Definition.Metadata.Name == "" {
			continue
		}
		key := vr.Definition.Metadata.TenantID + "\x00" + vr.Definition.Metadata.Name
		if prev, duplicate := firstVectorFile[key]; duplicate {
			ctx := &validationContext{file: vr.FilePath, node: vr.Node}
			ctx.addError("metadata.name",
				fmt.Sprintf("vector collection %q is already defined by %s", vr.Definition.Metadata.Name, prev),
				"Rename one collection or assign it to a different tenant.")
			errs = append(errs, ctx.errors...)
			continue
		}
		firstVectorFile[key] = vr.FilePath
	}

	firstClaim := map[string]string{}

	// Build owner/name indexes once. Runtime resolution selects the caller's
	// tenant first and then falls back to an unowned global definition, so static
	// validation must use the same rule instead of accepting any tenant's bare
	// name.
	agentNames := make(map[string]struct{}, len(docs.Agents))
	// firstAgentFile remembers which file claimed each name, so a second claim
	// can name the file it collides with.
	firstAgentFile := make(map[string]string, len(docs.Agents))
	for _, ar := range docs.Agents {
		if ar == nil || ar.Definition == nil {
			continue
		}
		name := ar.Definition.Metadata.Name
		if name == "" {
			continue
		}
		// Two files claiming one metadata.name is not a style problem: the
		// registry keeps whichever registers last and the other agent is gone,
		// unreachable by name and — because its model index entry goes with it —
		// by model too. A request for the lost agent then resolves to whatever
		// comes next rather than 404ing. Recursive scanning made this easy to
		// hit, since organizing agents into subdirectories is the point of it.
		key := ar.Definition.Metadata.TenantID + "\x00" + name
		if prev, dup := firstAgentFile[key]; dup {
			ctx := &validationContext{file: ar.FilePath, node: ar.Node}
			ctx.addError(
				"metadata.name",
				fmt.Sprintf("agent name %q is already used by %s", name, prev),
				fmt.Sprintf("Rename one of them. Only one agent can answer to %s — the other is loaded and then silently replaced.", name),
			)
			errs = append(errs, ctx.errors...)
			continue
		}
		firstAgentFile[key] = ar.FilePath
		agentNames[ownerNameKey(ar.Definition.Metadata.TenantID, name)] = struct{}{}
	}
	// Duplicate names in the other named kinds are the same bug as duplicate
	// agents: the pipeline registry keeps the last one registered, `mcp
	// --server` and `a2a --server` pick the first match, and two suites with
	// one name share runner session keys. None of them used to be reported.
	for _, pr := range docs.Pipelines {
		if pr != nil && pr.Definition != nil {
			errs = append(errs, claimName(firstClaim, "pipeline", pr.Definition.Metadata.TenantID, pr.Definition.Metadata.Name, pr.FilePath, pr.Node)...)
		}
	}
	for _, sr := range docs.TestSuites {
		if sr != nil && sr.Definition != nil {
			errs = append(errs, claimName(firstClaim, "test suite", sr.Definition.Metadata.TenantID, sr.Definition.Metadata.Name, sr.FilePath, sr.Node)...)
		}
	}
	for _, mr := range docs.MCPServers {
		if mr != nil && mr.Definition != nil {
			errs = append(errs, claimName(firstClaim, "MCP server", mr.Definition.Metadata.TenantID, mr.Definition.Metadata.Name, mr.FilePath, mr.Node)...)
		}
	}
	for _, ar := range docs.A2AServers {
		if ar != nil && ar.Definition != nil {
			errs = append(errs, claimName(firstClaim, "A2A server", ar.Definition.Metadata.TenantID, ar.Definition.Metadata.Name, ar.FilePath, ar.Node)...)
		}
	}

	// For pipelines we additionally record the node-id set so
	// assertions that carry a node_id can be checked against the
	// pipeline they target.
	pipelineNodeIDs := make(map[string]map[string]struct{}, len(docs.Pipelines))
	for _, pr := range docs.Pipelines {
		if pr == nil || pr.Definition == nil {
			continue
		}
		name := pr.Definition.Metadata.Name
		if name == "" {
			continue
		}
		nodes := make(map[string]struct{}, len(pr.Definition.Spec.Agents))
		for _, node := range pr.Definition.Spec.Agents {
			if node.ID != "" {
				nodes[node.ID] = struct{}{}
			}
		}
		pipelineNodeIDs[ownerNameKey(pr.Definition.Metadata.TenantID, name)] = nodes
	}

	// Pipeline → agent ref checks.
	for _, pr := range docs.Pipelines {
		if pr == nil || pr.Definition == nil {
			continue
		}
		ctx := &validationContext{file: pr.FilePath, node: pr.Node}
		owner := pr.Definition.Metadata.TenantID
		for i, node := range pr.Definition.Spec.Agents {
			if node.Ref == "" {
				continue // per-doc validator already flagged this
			}
			if _, ok := visibleOwnerName(agentNames, owner, node.Ref); !ok {
				ctx.addError(
					fmt.Sprintf("spec.agents[%d].ref", i),
					fmt.Sprintf("pipeline references unknown agent %q", node.Ref),
					fmt.Sprintf("Add an agent YAML with metadata.name: %s to the same directory, or fix the ref.", node.Ref),
				)
			}
		}
		errs = append(errs, ctx.errors...)
	}

	// TestSuite → agent / pipeline / node_id checks.
	for _, sr := range docs.TestSuites {
		if sr == nil || sr.Definition == nil {
			continue
		}
		ctx := &validationContext{file: sr.FilePath, node: sr.Node}
		target := sr.Definition.Spec.Target
		owner := sr.Definition.Metadata.TenantID

		if target.Agent != "" {
			if _, ok := visibleOwnerName(agentNames, owner, target.Agent); !ok {
				ctx.addError(
					"spec.target.agent",
					fmt.Sprintf("test suite references unknown agent %q", target.Agent),
					fmt.Sprintf("Add an agent YAML with metadata.name: %s to the same directory, or fix the target.", target.Agent),
				)
			}
		}

		var pipelineNodes map[string]struct{}
		if target.Pipeline != "" {
			nodes, ok := visibleOwnerName(pipelineNodeIDs, owner, target.Pipeline)
			if !ok {
				ctx.addError(
					"spec.target.pipeline",
					fmt.Sprintf("test suite references unknown pipeline %q", target.Pipeline),
					fmt.Sprintf("Add a pipeline YAML with metadata.name: %s to the same directory, or fix the target.", target.Pipeline),
				)
			} else {
				pipelineNodes = nodes
			}
		}

		// Assertions with node_id set are only meaningful under a
		// pipeline target AND the node_id must exist in that pipeline.
		// We iterate every case/assertion to collect the errors.
		for ci, tc := range sr.Definition.Spec.Cases {
			for ai, assertion := range tc.Assertions {
				if assertion.NodeID == "" {
					continue
				}
				field := fmt.Sprintf("spec.cases[%d].assertions[%d].node_id", ci, ai)
				if target.Pipeline == "" {
					ctx.addError(
						field,
						"assertion has node_id but the test suite targets an agent, not a pipeline",
						"Remove node_id (it only applies to pipeline targets) or switch the target to spec.target.pipeline.",
					)
					continue
				}
				if pipelineNodes == nil {
					// Pipeline reference was already flagged as
					// unknown above — skip so the report stays
					// focused on root causes.
					continue
				}
				if _, ok := pipelineNodes[assertion.NodeID]; !ok {
					ctx.addError(
						field,
						fmt.Sprintf("assertion node_id %q does not exist in pipeline %q", assertion.NodeID, target.Pipeline),
						"Use one of the node ids declared under the pipeline's spec.agents list, or fix the assertion.",
					)
				}
			}
		}

		errs = append(errs, ctx.errors...)
	}

	if len(errs) == 0 {
		return nil
	}
	return &ValidationErrorList{Errors: errs}
}

// ownerNameKey matches the registry key shape without importing the engine
// package into config. Empty owner denotes an unowned global definition.
func ownerNameKey(owner, name string) string {
	return owner + "\x00" + name
}

// visibleOwnerName resolves a name exactly as the tenant-aware registries do:
// the requested tenant wins, then an unowned global is used as fallback. Empty
// tenant scope sees globals only and a foreign tenant is never considered.
func visibleOwnerName[T any](index map[string]T, owner, name string) (T, bool) {
	if value, ok := index[ownerNameKey(owner, name)]; ok {
		return value, true
	}
	if owner != "" {
		if value, ok := index[ownerNameKey("", name)]; ok {
			return value, true
		}
	}
	var zero T
	return zero, false
}

// claimName records (kind, tenant, name) as claimed by file and returns an
// error when an earlier file already claimed it. Unnamed documents are left to
// the per-document validator.
func claimName(claims map[string]string, kind, tenant, name, file string, node *yaml.Node) []*ValidationError {
	if name == "" {
		return nil
	}
	key := kind + "\x00" + tenant + "\x00" + name
	if prev, dup := claims[key]; dup {
		ctx := &validationContext{file: file, node: node}
		ctx.addError("metadata.name",
			fmt.Sprintf("%s name %q is already used by %s", kind, name, prev),
			"Rename one of them: only one definition can answer to a name, and the other is silently shadowed.")
		return ctx.errors
	}
	claims[key] = file
	return nil
}
