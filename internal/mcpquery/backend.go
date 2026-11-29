// Package mcpquery exposes read-only AHE query tools over MCP.
package mcpquery

import (
	"context"
	"encoding/json"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/mcpcorerecords"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidencegraph"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidenceingestion"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidencequerymcp"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/mcpstdio"
)

// Backend adapts existing MCP-shaped packages to the generic stdio transport.
type Backend struct {
	tools []mcpstdio.Tool
	call  func(context.Context, string, []byte) ([]byte, error)
}

// NewBackend exposes the external read-only evidence query tools.
func NewBackend(server *evidencequerymcp.Server) *Backend {
	return &Backend{
		tools: queryTools(),
		call:  server.CallTool,
	}
}

// Tools returns the deterministic MCP tool list.
func (b *Backend) Tools() []mcpstdio.Tool {
	return append([]mcpstdio.Tool(nil), b.tools...)
}

// CallTool forwards one JSON tool payload to the underlying evidence adapter.
func (b *Backend) CallTool(ctx context.Context, name string, arguments json.RawMessage) (json.RawMessage, error) {
	data, err := b.call(ctx, name, []byte(arguments))
	if err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}

func queryTools() []mcpstdio.Tool {
	readOnly := true
	destructive := false
	idempotent := true
	return append([]mcpstdio.Tool{
		{
			Name:        evidencequerymcp.ToolGetEvidenceRecord,
			Title:       "Get Evidence Record",
			Description: "Read one proposal or admitted canonical evidence record by exact ID. Explicit use_state_mode=assessment_only omits the governance snapshot while retaining its assessment and this record; full is the default.",
			InputSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"proposal_occurrence_id": stringSchema("Proposal occurrence ID with occ: prefix."),
					"canonical_id":           stringSchema("Canonical evidence node ID with canon-node: prefix."),
					"use_state_mode":         evidencequerymcp.UseStateModeSchema(),
				},
				"oneOf": []map[string]any{
					{"required": []string{"proposal_occurrence_id"}},
					{"required": []string{"canonical_id"}},
				},
			},
			Annotations: mcpstdio.Annotations{
				ReadOnlyHint:    &readOnly,
				DestructiveHint: &destructive,
				IdempotentHint:  &idempotent,
			},
		},
		{
			Name:        evidencequerymcp.ToolListEvidenceRecords,
			Title:       "List Evidence Records",
			Description: "List bounded proposal evidence records by exact source and lifecycle filters. Only records with admitted_evidence=true are admitted evidence; rejected and audit_only records are declined proposals that carry the recorded decision reason. Pending source candidates are excluded unless admission_outcome requests them.",
			InputSchema: listEvidenceRecordsSchema(),
			Annotations: mcpstdio.Annotations{
				ReadOnlyHint:    &readOnly,
				DestructiveHint: &destructive,
				IdempotentHint:  &idempotent,
			},
		},
		{
			Name:        evidencequerymcp.ToolSearchEvidenceRecords,
			Title:       "Search Evidence Records",
			Description: "Run one exact bounded lexical lookup over persisted proposal statements and return complete grounded records. Only records with admitted_evidence=true are admitted evidence; rejected and audit_only records are declined proposals that carry the recorded decision reason. Pending source candidates are excluded unless admission_outcome requests them.",
			InputSchema: searchEvidenceRecordsSchema(),
			Annotations: mcpstdio.Annotations{
				ReadOnlyHint:    &readOnly,
				DestructiveHint: &destructive,
				IdempotentHint:  &idempotent,
			},
		},
		{
			Name:        evidencequerymcp.ToolGetGroundedEvidenceBrief,
			Title:       "Get Grounded Evidence Brief",
			Description: "Compile one information need through bounded deterministic lexical recovery and return a self-contained evidence-only brief with authoritative query provenance. Only records with admitted_evidence=true are admitted evidence; rejected and audit_only records are declined proposals that carry the recorded decision reason. Pending source candidates are excluded unless admission_outcome requests them.",
			InputSchema: groundedEvidenceBriefSchema(),
			Annotations: mcpstdio.Annotations{
				ReadOnlyHint:    &readOnly,
				DestructiveHint: &destructive,
				IdempotentHint:  &idempotent,
			},
		},
		{
			Name:        evidencequerymcp.ToolListEvidenceNeighbors,
			Title:       "List Evidence Neighbors",
			Description: "List one bounded hop around an exact canonical node or repository symbol.",
			InputSchema: listEvidenceNeighborsSchema(),
			Annotations: mcpstdio.Annotations{
				ReadOnlyHint:    &readOnly,
				DestructiveHint: &destructive,
				IdempotentHint:  &idempotent,
			},
		},
		{
			Name:        evidencequerymcp.ToolGetRelationProvenance,
			Title:       "Get Relation Provenance",
			Description: "Read one exact repository typed relation or canonical edge with provenance.",
			InputSchema: getRelationProvenanceSchema(),
			Annotations: mcpstdio.Annotations{
				ReadOnlyHint:    &readOnly,
				DestructiveHint: &destructive,
				IdempotentHint:  &idempotent,
			},
		},
		{
			Name:        evidencequerymcp.ToolGetMCPReadSourceStates,
			Title:       "Get MCP Read Source States",
			Description: "Read latest-observed, exact-revision, history, or explicit compare metadata for one MCP source binding without joining evidence across revisions.",
			InputSchema: getMCPReadSourceStatesSchema(),
			Annotations: mcpstdio.Annotations{
				ReadOnlyHint:    &readOnly,
				DestructiveHint: &destructive,
				IdempotentHint:  &idempotent,
			},
		},
		{
			Name:        evidencequerymcp.ToolOpenCanonicalReadView,
			Title:       "Open Canonical Read View",
			Description: "Materialize one bounded immutable canonical graph view from PostgreSQL and retain it under an instance-local cached handle; the handle can be evicted and is lost on process restart. A derived or candidate node needs every AND parent and its derived_from edge inside the view; otherwise the open fails instead of returning a partial derivation. Explicit use_state_mode=assessment_only omits the returned governance snapshot, not the cached full state or bounded artifact; full is the default.",
			InputSchema: openCanonicalReadViewSchema(),
			Annotations: mcpstdio.Annotations{
				ReadOnlyHint:    &readOnly,
				DestructiveHint: &destructive,
				IdempotentHint:  &idempotent,
			},
		},
		{
			Name:        evidencequerymcp.ToolFindCanonicalPath,
			Title:       "Find Canonical Path",
			Description: "Find one relation-scoped structural path witness inside an explicitly opened bounded view. found_in_view=false is not global absence. contradicts traverses both directions; every other relation follows its stored direction.",
			InputSchema: findCanonicalPathSchema(),
			Annotations: mcpstdio.Annotations{
				ReadOnlyHint:    &readOnly,
				DestructiveHint: &destructive,
				IdempotentHint:  &idempotent,
			},
		},
		{
			Name:        evidencequerymcp.ToolGetCanonicalTopologyDiagnostics,
			Title:       "Get Canonical Topology Diagnostics",
			Description: "Read derived_from and supersedes cycle witnesses plus contradiction connected components inside an opened view. Cluster membership does not imply a contradicts edge between every node pair.",
			InputSchema: getCanonicalTopologyDiagnosticsSchema(),
			Annotations: mcpstdio.Annotations{
				ReadOnlyHint:    &readOnly,
				DestructiveHint: &destructive,
				IdempotentHint:  &idempotent,
			},
		},
		{
			Name:        evidencequerymcp.ToolGetCanonicalContradictionProposal,
			Title:       "Get Canonical Contradiction Proposal",
			Description: "Read one pending or terminal contradiction proposal with both complete grounded canonical nodes, producer rationale, and any human review decision.",
			InputSchema: objectSchema(map[string]any{
				"canonical_contradiction_proposal_id": stringSchema("Contradiction proposal ID with contradiction-proposal: prefix."),
			}, []string{"canonical_contradiction_proposal_id"}),
			Annotations: mcpstdio.Annotations{
				ReadOnlyHint:    &readOnly,
				DestructiveHint: &destructive,
				IdempotentHint:  &idempotent,
			},
		},
		{
			Name:        evidencequerymcp.ToolGetCanonicalSupersessionHead,
			Title:       "Get Canonical Supersession Head",
			Description: "Read the global supersession writer compare-and-swap coordinate (chain key, revision, and head event). This coordinate is for a subsequent governed write; it does not identify a current node or prove source freshness.",
			InputSchema: objectSchema(map[string]any{}, nil),
			Annotations: mcpstdio.Annotations{
				ReadOnlyHint:    &readOnly,
				DestructiveHint: &destructive,
				IdempotentHint:  &idempotent,
			},
		},
		{
			Name:        evidencequerymcp.ToolGetCanonicalSupersessionCurrentness,
			Title:       "Get Canonical Supersession Currentness",
			Description: "Derive snapshot-bound current, superseded, ambiguous, or unknown status for one governed lineage from an authoritative repeatable-read cut. The server derives completeness, membership, frontier, hashes, and witness; callers supply only lineage_key. If closure is unavailable because source-object claims lack reviewed lineage assignments, inspect those claims and docs/CURRENT_USE_GUIDANCE.md. Only justified fresh-v2 replacements can establish assignments through the public flow; no standalone assignment or temporal-status setter exists. Stop dependent use when replacement prerequisites or reviewer authority are missing. Closure still needs a unique frontier for currentness and does not prove provider freshness or full current-use eligibility.",
			InputSchema: objectSchema(map[string]any{
				"lineage_key": stringSchema("Deterministic lineage key returned by an admitted fresh-v2 supersession."),
			}, []string{"lineage_key"}),
			Annotations: mcpstdio.Annotations{
				ReadOnlyHint:    &readOnly,
				DestructiveHint: &destructive,
				IdempotentHint:  &idempotent,
			},
		},
	}, append(mcpcorerecords.ReadTools(), evidencequerymcp.GovernanceTools()...)...)
}

func openCanonicalReadViewSchema() map[string]any {
	return objectSchema(map[string]any{
		"use_state_mode": evidencequerymcp.UseStateModeSchema(),
		"root_node_ids": stringArraySchema(
			"Canonical evidence node IDs with canon-node: prefixes used as traversal roots.",
			1,
			64,
		),
		"relations": canonicalRelationsSchema(
			"Optional canonical relation scope. Empty selects all canonical relations.",
			0,
		),
		"max_depth": boundedIntegerSchema("Maximum traversal depth.", 0, 8),
		"max_nodes": boundedIntegerSchema("Maximum canonical nodes retained in the view.", 1, 1024),
		"max_edges": boundedIntegerSchema("Maximum canonical edges retained in the view; must be positive when max_depth is positive.", 0, 4096),
	}, []string{"root_node_ids", "max_depth", "max_nodes", "max_edges"})
}

func findCanonicalPathSchema() map[string]any {
	return objectSchema(map[string]any{
		"handle":       stringSchema("Handle returned by open_canonical_read_view."),
		"from_node_id": stringSchema("Canonical evidence node ID where the path starts."),
		"to_node_id":   stringSchema("Canonical evidence node ID where the path ends."),
		"relations": canonicalRelationsSchema(
			"Required non-empty canonical relation scope. contradicts traverses both directions; every other relation follows its stored direction.",
			1,
		),
	}, []string{"handle", "from_node_id", "to_node_id", "relations"})
}

func getCanonicalTopologyDiagnosticsSchema() map[string]any {
	return objectSchema(map[string]any{
		"handle": stringSchema("Handle returned by open_canonical_read_view."),
	}, []string{"handle"})
}

func getMCPReadSourceStatesSchema() map[string]any {
	return objectSchema(map[string]any{
		"source_binding_id": stringSchema("Exact MCP source binding ID with workspace-source: prefix."),
		"mode": enumStringSchema(
			"Required source-state selection mode.",
			evidenceingestion.MCPReadSourceStateModeLatestObserved,
			evidenceingestion.MCPReadSourceStateModeExactRevision,
			evidenceingestion.MCPReadSourceStateModeHistory,
			evidenceingestion.MCPReadSourceStateModeCompare,
		),
		"revision":      stringSchema("Exact provider-owned revision, allowed only in exact_revision mode."),
		"from_revision": stringSchema("Exact earlier provider-owned revision, allowed only in compare mode."),
		"to_revision":   stringSchema("Exact later provider-owned revision, allowed only in compare mode."),
		"limit": boundedIntegerSchema(
			"Maximum distinct immutable states returned by history mode.",
			1,
			evidenceingestion.MCPReadSourceStateMaxLimit,
		),
	}, []string{"source_binding_id", "mode"})
}

func listEvidenceRecordsSchema() map[string]any {
	schema := objectSchema(map[string]any{
		"source_snapshot_id":     stringSchema("Optional source snapshot ID with srcsnap: prefix."),
		"repository_snapshot_id": stringSchema("Optional repository snapshot ID with repo-snapshot: prefix."),
		"source_generation_id":   stringSchema("Optional exact repository source generation ID with generation: prefix."),
		"source_id":              stringSchema("Optional exact source ID for source-snapshot records."),
		"source_version":         stringSchema("Optional exact source version for source-snapshot records."),
		"admission_outcome":      stringSchema("Optional admission filter: not_pending, all, pending, rejected, audit_only, or admitted. Omitted means not_pending: unreviewed pending candidates extracted from sources are excluded because they are not evidence; repository proposals remain and follow lifecycle_scope. Request source candidates only with pending or all."),
		"lifecycle_scope":        enumStringSchema("Optional repository lifecycle scope. Defaults to active, or all with an exact source generation.", "active", "historical", "all"),
		"limit":                  integerSchema("Optional result limit. Defaults to 20; maximum 100."),
	}, nil)
	schema["not"] = map[string]any{
		"required": []string{"source_snapshot_id", "repository_snapshot_id"},
	}
	return schema
}

func searchEvidenceRecordsSchema() map[string]any {
	properties := listEvidenceRecordsSchema()["properties"].(map[string]any)
	properties["query"] = stringSchema("Required exact lexical query over persisted proposal statement text; at most 256 characters and 16 terms. No query_mode is accepted. For information needs use get_grounded_evidence_brief; a complete empty result includes query_execution.recovery_options for separate retries.")
	schema := objectSchema(properties, []string{"query"})
	schema["not"] = map[string]any{"required": []string{"source_snapshot_id", "repository_snapshot_id"}}
	return schema
}

func groundedEvidenceBriefSchema() map[string]any {
	properties := listEvidenceRecordsSchema()["properties"].(map[string]any)
	properties["query"] = stringSchema("Required information need; Query Core applies the selected deterministic lexical plan. At most 256 characters and 16 terms.")
	properties["query_mode"] = enumStringSchema(
		"Optional query plan. Defaults to deterministic_lexical_recovery; exact_lexical preserves the low-level all-term mode. experimental_han_lexical_recovery_v1 opts into a statement-only Han fallback after zero baseline results. experimental_multisurface_lexical_v1 requires response_schema grounded-evidence-brief-v6 and supplements even partial results using Han bigrams and English lexical overlap across statements and bounded manual identity source text; it does not translate or establish support. practical_multisurface_lexical_v1 requires v7 and adds one single-English-term recovery only after a complete empty first pass, never after errors or excluded sources.",
		evidenceingestion.EvidenceQueryModeDeterministicLexicalRecovery,
		evidenceingestion.EvidenceQueryModeExactLexical,
		evidenceingestion.EvidenceQueryModeExperimentalHanRecoveryV1,
		evidenceingestion.EvidenceQueryModeExperimentalMultisurfaceV1,
		evidenceingestion.EvidenceQueryModePracticalMultisurfaceV1,
	)
	properties["response_schema"] = enumStringSchema(
		"Optional response contract. Defaults to grounded-evidence-brief-v2; v3 adds bounded post-retrieval manual source context; v4 adds typed repository context while retaining manual source context; v5 adds compact per-match authority, lifecycle, and source revision without hydrated context; v6 requires query_mode experimental_multisurface_lexical_v1, retains compact record state and separates retrieval_basis source matches from original source_refs; v7 requires practical_multisurface_lexical_v1 and adds explicit practical_recovery metadata without changing evidence or citations.",
		evidencequerymcp.GroundedEvidenceBriefSchemaV2,
		evidencequerymcp.GroundedEvidenceBriefSchemaV3,
		evidencequerymcp.GroundedEvidenceBriefSchemaV4,
		evidencequerymcp.GroundedEvidenceBriefSchemaV5,
		evidencequerymcp.GroundedEvidenceBriefSchemaV6,
		evidencequerymcp.GroundedEvidenceBriefSchemaV7,
	)
	schema := objectSchema(properties, []string{"query"})
	schema["not"] = map[string]any{"required": []string{"source_snapshot_id", "repository_snapshot_id"}}
	schema["allOf"] = []map[string]any{
		{
			"if": map[string]any{
				"required":   []string{"query_mode"},
				"properties": map[string]any{"query_mode": map[string]any{"const": evidenceingestion.EvidenceQueryModeExperimentalMultisurfaceV1}},
			},
			"then": map[string]any{
				"required":   []string{"response_schema"},
				"properties": map[string]any{"response_schema": map[string]any{"const": evidencequerymcp.GroundedEvidenceBriefSchemaV6}},
			},
		},
		{
			"if": map[string]any{
				"required":   []string{"response_schema"},
				"properties": map[string]any{"response_schema": map[string]any{"const": evidencequerymcp.GroundedEvidenceBriefSchemaV6}},
			},
			"then": map[string]any{
				"required":   []string{"query_mode"},
				"properties": map[string]any{"query_mode": map[string]any{"const": evidenceingestion.EvidenceQueryModeExperimentalMultisurfaceV1}},
			},
		},
		{
			"if": map[string]any{
				"required":   []string{"query_mode"},
				"properties": map[string]any{"query_mode": map[string]any{"const": evidenceingestion.EvidenceQueryModePracticalMultisurfaceV1}},
			},
			"then": map[string]any{
				"required":   []string{"response_schema"},
				"properties": map[string]any{"response_schema": map[string]any{"const": evidencequerymcp.GroundedEvidenceBriefSchemaV7}},
			},
		},
		{
			"if": map[string]any{
				"required":   []string{"response_schema"},
				"properties": map[string]any{"response_schema": map[string]any{"const": evidencequerymcp.GroundedEvidenceBriefSchemaV7}},
			},
			"then": map[string]any{
				"required":   []string{"query_mode"},
				"properties": map[string]any{"query_mode": map[string]any{"const": evidenceingestion.EvidenceQueryModePracticalMultisurfaceV1}},
			},
		},
	}
	return schema
}

func listEvidenceNeighborsSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"canonical_id":         stringSchema("Canonical evidence node ID with canon-node: prefix."),
			"symbol_ref":           stringSchema("Exact repository symbol identity with symbol: prefix."),
			"direction":            enumStringSchema("Optional relation direction. Defaults to both.", "incoming", "outgoing", "both"),
			"relation":             stringSchema("Optional exact canonical relation or repository relation kind."),
			"lifecycle_scope":      enumStringSchema("Optional repository lifecycle scope.", "active", "historical", "all"),
			"source_generation_id": stringSchema("Optional exact repository source generation ID with generation: prefix."),
			"limit":                integerSchema("Optional result limit. Defaults to 20; maximum 100."),
		},
		"oneOf": []map[string]any{
			{"required": []string{"canonical_id"}},
			{"required": []string{"symbol_ref"}},
		},
	}
}

func getRelationProvenanceSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"proposal_occurrence_id": stringSchema("Typed repository relation proposal ID with occ: prefix."),
			"canonical_edge_id":      stringSchema("Canonical relation ID with canon-edge: prefix."),
		},
		"oneOf": []map[string]any{
			{"required": []string{"proposal_occurrence_id"}},
			{"required": []string{"canonical_edge_id"}},
		},
	}
}

func objectSchema(properties map[string]any, required []string) map[string]any {
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
	}
	if len(properties) > 0 {
		schema["properties"] = properties
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func stringSchema(description string) map[string]any {
	return map[string]any{
		"type":        "string",
		"description": description,
	}
}

func stringArraySchema(description string, minimum, maximum int64) map[string]any {
	return map[string]any{
		"type":        "array",
		"description": description,
		"items": map[string]any{
			"type": "string",
		},
		"minItems": minimum,
		"maxItems": maximum,
	}
}

func canonicalRelationsSchema(description string, minimum int64) map[string]any {
	values := make([]string, 0, len(evidencegraph.CanonicalRelations()))
	for _, relation := range evidencegraph.CanonicalRelations() {
		values = append(values, string(relation))
	}
	return map[string]any{
		"type":        "array",
		"description": description,
		"items": map[string]any{
			"type": "string",
			"enum": values,
		},
		"minItems": minimum,
		"maxItems": int64(len(values)),
	}
}

func enumStringSchema(description string, values ...string) map[string]any {
	schema := stringSchema(description)
	schema["enum"] = append([]string(nil), values...)
	return schema
}

func integerSchema(description string) map[string]any {
	return map[string]any{
		"type":        "integer",
		"description": description,
	}
}

func boundedIntegerSchema(description string, minimum, maximum int64) map[string]any {
	schema := integerSchema(description)
	schema["minimum"] = minimum
	schema["maximum"] = maximum
	return schema
}
