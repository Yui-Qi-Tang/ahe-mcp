package evidenceingestion

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidencegraph"
)

func TestReadCanonicalGraphViewLoadsAdmittedNeighborhood(t *testing.T) {
	ctx := context.Background()
	db := newMockSQLDB()
	admission := admitCanonicalReadFixture(t, ctx, db, "canonical-read-view")
	input := CanonicalReadInput{
		RootNodeIDs: []string{" " + admission.CanonicalRef + " ", admission.CanonicalRef},
		MaxDepth:    1,
		MaxNodes:    8,
		MaxEdges:    1,
	}

	first, err := readCanonicalGraphView(ctx, db, input)
	if err != nil {
		t.Fatalf("readCanonicalGraphView() error = %v", err)
	}
	second, err := readCanonicalGraphView(ctx, db, input)
	if err != nil {
		t.Fatalf("second readCanonicalGraphView() error = %v", err)
	}

	if first.Truncated {
		t.Fatalf("Truncated = true, want false")
	}
	if len(first.RootNodeIDs) != 1 || first.RootNodeIDs[0] != admission.CanonicalRef {
		t.Fatalf("root IDs = %v, want %s", first.RootNodeIDs, admission.CanonicalRef)
	}
	if first.MaxDepth != 1 || first.MaxNodes != 8 || first.MaxEdges != 1 {
		t.Fatalf("read scope = depth %d nodes %d edges %d, want 1/8/1", first.MaxDepth, first.MaxNodes, first.MaxEdges)
	}
	if len(first.Artifact.Nodes) != 2 || len(first.Artifact.Edges) != 1 {
		t.Fatalf("artifact topology = %d nodes/%d edges, want 2/1", len(first.Artifact.Nodes), len(first.Artifact.Edges))
	}
	if !strings.HasPrefix(first.Artifact.SnapshotID, "postgres-read-view:") {
		t.Fatalf("snapshot ID = %q, want postgres-read-view prefix", first.Artifact.SnapshotID)
	}
	if err := first.Artifact.Validate(); err != nil {
		t.Fatalf("artifact.Validate() error = %v", err)
	}
	// Evaluation time is deliberately fresh even for an unchanged data cut.
	second.UseState.Assessment.EvaluatedAt = first.UseState.Assessment.EvaluatedAt
	if !reflect.DeepEqual(second, first) {
		a, _ := json.Marshal(first)
		b, _ := json.Marshal(second)
		t.Fatalf("repeatable read differs:\nfirst  %s\nsecond %s", a, b)
	}
}

func TestReadCanonicalGraphViewReportsNodeBudgetTruncation(t *testing.T) {
	ctx := context.Background()
	db := newMockSQLDB()
	admission := admitCanonicalReadFixture(t, ctx, db, "canonical-read-truncated")

	view, err := readCanonicalGraphView(ctx, db, CanonicalReadInput{
		RootNodeIDs: []string{admission.CanonicalRef},
		MaxDepth:    1,
		MaxNodes:    1,
		MaxEdges:    8,
	})
	if err != nil {
		t.Fatalf("readCanonicalGraphView() error = %v", err)
	}

	if !view.Truncated {
		t.Fatalf("Truncated = false, want true")
	}
	if len(view.Artifact.Nodes) != 1 || view.Artifact.Nodes[0].ID != admission.CanonicalRef {
		t.Fatalf("nodes = %+v, want only root %s", view.Artifact.Nodes, admission.CanonicalRef)
	}
	if len(view.Artifact.Edges) != 0 {
		t.Fatalf("edges = %+v, want none without both bounded endpoints", view.Artifact.Edges)
	}
}

func TestReadCanonicalGraphViewAppliesRelationFilter(t *testing.T) {
	ctx := context.Background()
	db := newMockSQLDB()
	admission := admitCanonicalReadFixture(t, ctx, db, "canonical-read-filter")

	view, err := readCanonicalGraphView(ctx, db, CanonicalReadInput{
		RootNodeIDs: []string{admission.CanonicalRef},
		Relations:   []evidencegraph.CanonicalEdgeRelation{evidencegraph.CanonicalContradicts},
		MaxDepth:    1,
		MaxNodes:    8,
		MaxEdges:    8,
	})
	if err != nil {
		t.Fatalf("readCanonicalGraphView() error = %v", err)
	}

	if view.Truncated || len(view.Artifact.Nodes) != 1 || len(view.Artifact.Edges) != 0 {
		t.Fatalf("filtered view = truncated %t, %d nodes/%d edges, want false, 1/0", view.Truncated, len(view.Artifact.Nodes), len(view.Artifact.Edges))
	}
}

func TestReadCanonicalGraphViewRejectsInvalidScope(t *testing.T) {
	valid := CanonicalReadInput{
		RootNodeIDs: []string{"canon-node:root"},
		MaxDepth:    1,
		MaxNodes:    8,
		MaxEdges:    8,
	}
	for _, tc := range []struct {
		name  string
		input CanonicalReadInput
		kind  ErrorKind
	}{
		{name: "missing roots", input: withCanonicalReadRoots(valid, nil), kind: ErrorInvalidInput},
		{name: "bad root ID", input: withCanonicalReadRoots(valid, []string{"node:root"}), kind: ErrorInvalidRecordID},
		{name: "negative depth", input: withCanonicalReadDepth(valid, -1), kind: ErrorInvalidInput},
		{name: "depth too large", input: withCanonicalReadDepth(valid, canonicalReadMaxDepth+1), kind: ErrorInvalidInput},
		{name: "zero nodes", input: withCanonicalReadNodes(valid, 0), kind: ErrorInvalidInput},
		{name: "zero edges with traversal", input: withCanonicalReadEdges(valid, 0), kind: ErrorInvalidInput},
		{name: "unknown relation", input: withCanonicalReadRelations(valid, []evidencegraph.CanonicalEdgeRelation{"unknown"}), kind: ErrorInvalidInput},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := readCanonicalGraphView(context.Background(), newMockSQLDB(), tc.input)
			assertKind(t, err, tc.kind)
		})
	}
}

func TestReadCanonicalGraphViewFailsClosedWithoutDerivationRows(t *testing.T) {
	ctx := context.Background()
	db := newMockSQLDB()
	admission := admitCanonicalReadFixture(t, ctx, db, "canonical-read-derived")
	claim := db.canonicalGraphNodes[admission.CanonicalRef]
	claim.Kind = evidencegraph.CanonicalDerivedClaim
	db.canonicalGraphNodes[admission.CanonicalRef] = claim

	_, err := readCanonicalGraphView(ctx, db, CanonicalReadInput{
		RootNodeIDs: []string{admission.CanonicalRef},
		MaxDepth:    0,
		MaxNodes:    1,
		MaxEdges:    0,
	})
	if err == nil || !strings.Contains(err.Error(), "requires derivation data") {
		t.Fatalf("error = %v, want missing derivation failure", err)
	}
}

func TestReadCanonicalGraphViewRestoresPersistedDerivation(t *testing.T) {
	ctx := context.Background()
	db := newMockSQLDB()
	parent := admitCanonicalReadFixture(t, ctx, db, "canonical-read-derived-parent")
	proposal, err := ingestManualText(ctx, db, testManualInput("canonical-read-derived-proposal"), testFixture())
	if err != nil {
		t.Fatalf("ingestManualText() error = %v", err)
	}
	derived, err := admitPendingProposal(ctx, db, AdmissionInput{
		ProposalOccurrenceID: proposal.ProposalOccurrenceID,
		Derivation: &DerivationAdmissionInput{
			ParentNodeIDs: []string{parent.CanonicalRef},
			Method:        "policy_summary",
			Producer:      "unit-test",
			TraceRef:      "trace:canonical-read-derived",
		},
	})
	if err != nil {
		t.Fatalf("admitPendingProposal() error = %v", err)
	}

	view, err := readCanonicalGraphView(ctx, db, CanonicalReadInput{
		RootNodeIDs: []string{derived.CanonicalRef},
		Relations:   []evidencegraph.CanonicalEdgeRelation{evidencegraph.CanonicalDerivedFrom},
		MaxDepth:    1,
		MaxNodes:    2,
		MaxEdges:    1,
	})
	if err != nil {
		t.Fatalf("readCanonicalGraphView() error = %v", err)
	}
	if view.Truncated || len(view.Artifact.Nodes) != 2 || len(view.Artifact.Edges) != 1 || len(view.Artifact.Derivations) != 1 {
		t.Fatalf("derived view = truncated %t, %d nodes/%d edges/%d derivations", view.Truncated, len(view.Artifact.Nodes), len(view.Artifact.Edges), len(view.Artifact.Derivations))
	}
	derivation := view.Artifact.Derivations[0]
	if derivation.ID != derived.DerivationID || derivation.NodeID != derived.CanonicalRef || !reflect.DeepEqual(derivation.Parents, []string{parent.CanonicalRef}) {
		t.Fatalf("restored derivation = %+v", derivation)
	}
	if err := view.Artifact.Validate(); err != nil {
		t.Fatalf("artifact.Validate() error = %v", err)
	}
}

func TestReadCanonicalGraphViewFailsClosedOnIncompleteDerivationScope(t *testing.T) {
	ctx := context.Background()
	db := newMockSQLDB()
	parent := admitCanonicalReadFixture(t, ctx, db, "canonical-read-incomplete-parent")
	proposal, err := ingestManualText(ctx, db, testManualInput("canonical-read-incomplete-proposal"), testFixture())
	if err != nil {
		t.Fatalf("ingestManualText() error = %v", err)
	}
	derived, err := admitPendingProposal(ctx, db, AdmissionInput{
		ProposalOccurrenceID: proposal.ProposalOccurrenceID,
		Derivation: &DerivationAdmissionInput{
			ParentNodeIDs: []string{parent.CanonicalRef},
			Method:        "policy_summary",
			Producer:      "unit-test",
			TraceRef:      "trace:incomplete-derived",
		},
	})
	if err != nil {
		t.Fatalf("admitPendingProposal() error = %v", err)
	}

	complete := CanonicalReadInput{
		RootNodeIDs: []string{derived.CanonicalRef},
		Relations:   []evidencegraph.CanonicalEdgeRelation{evidencegraph.CanonicalDerivedFrom},
		MaxDepth:    1,
		MaxNodes:    2,
		MaxEdges:    1,
	}
	for _, tc := range []struct {
		name      string
		input     CanonicalReadInput
		wantError string
	}{
		{
			name:      "depth excludes parent",
			input:     withCanonicalReadDepth(complete, 0),
			wantError: "outside the bounded PostgreSQL view",
		},
		{
			name:      "node budget excludes parent",
			input:     withCanonicalReadNodes(complete, 1),
			wantError: "outside the bounded PostgreSQL view",
		},
		{
			name: "both nodes selected without edge traversal",
			input: CanonicalReadInput{
				RootNodeIDs: []string{derived.CanonicalRef, parent.CanonicalRef},
				MaxDepth:    0,
				MaxNodes:    2,
				MaxEdges:    0,
			},
			wantError: "has no matching derived_from edge in the bounded PostgreSQL view",
		},
		{
			name: "relation filter excludes parent edge",
			input: CanonicalReadInput{
				RootNodeIDs: []string{derived.CanonicalRef, parent.CanonicalRef},
				Relations:   []evidencegraph.CanonicalEdgeRelation{evidencegraph.CanonicalContradicts},
				MaxDepth:    1,
				MaxNodes:    2,
				MaxEdges:    1,
			},
			wantError: "has no matching derived_from edge in the bounded PostgreSQL view",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view, err := readCanonicalGraphView(ctx, db, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("error = %v, want %q", err, tc.wantError)
			}
			if !reflect.DeepEqual(view, CanonicalReadView{}) {
				t.Fatalf("incomplete scope returned a usable view: %+v", view)
			}

			// Only query scope changed. The same stored derivation is valid
			// when its parent and edge are included; no repair is necessary.
			recovered, err := readCanonicalGraphView(ctx, db, complete)
			if err != nil {
				t.Fatalf("read complete scope: %v", err)
			}
			if recovered.Truncated || len(recovered.Artifact.Derivations) != 1 ||
				!reflect.DeepEqual(recovered.Artifact.Derivations[0].Parents, []string{parent.CanonicalRef}) ||
				len(recovered.Artifact.Edges) != 1 {
				t.Fatalf("complete scope lost persisted derivation: %+v", recovered)
			}
		})
	}
}

func admitCanonicalReadFixture(t *testing.T, ctx context.Context, db *mockSQLDB, sourceID string) AdmissionResult {
	t.Helper()
	ingested, err := ingestManualText(ctx, db, testManualInput(sourceID), testFixture())
	if err != nil {
		t.Fatalf("ingestManualText() error = %v", err)
	}
	admission, err := admitPendingProposal(ctx, db, AdmissionInput{ProposalOccurrenceID: ingested.ProposalOccurrenceID})
	if err != nil {
		t.Fatalf("admitPendingProposal() error = %v", err)
	}
	return admission
}

func withCanonicalReadRoots(input CanonicalReadInput, roots []string) CanonicalReadInput {
	input.RootNodeIDs = roots
	return input
}

func withCanonicalReadRelations(input CanonicalReadInput, relations []evidencegraph.CanonicalEdgeRelation) CanonicalReadInput {
	input.Relations = relations
	return input
}

func withCanonicalReadDepth(input CanonicalReadInput, depth int) CanonicalReadInput {
	input.MaxDepth = depth
	return input
}

func withCanonicalReadNodes(input CanonicalReadInput, nodes int) CanonicalReadInput {
	input.MaxNodes = nodes
	return input
}

func withCanonicalReadEdges(input CanonicalReadInput, edges int) CanonicalReadInput {
	input.MaxEdges = edges
	return input
}

func TestReadCanonicalGraphViewLoadsEveryEdgeBetweenSelectedNodes(t *testing.T) {
	ctx := context.Background()
	db := newMockSQLDB()
	source := admitCanonicalReadFixture(t, ctx, db, "canonical-read-closing-source")
	derive := func(id string, parents ...string) AdmissionResult {
		t.Helper()
		proposal, err := ingestManualText(ctx, db, testManualInput(id), testFixture())
		if err != nil {
			t.Fatalf("ingestManualText() error = %v", err)
		}
		admission, err := admitPendingProposal(ctx, db, AdmissionInput{
			ProposalOccurrenceID: proposal.ProposalOccurrenceID,
			Derivation: &DerivationAdmissionInput{
				ParentNodeIDs: parents,
				Method:        "policy_summary",
				Producer:      "unit-test",
				TraceRef:      "trace:" + id,
			},
		})
		if err != nil {
			t.Fatalf("admitPendingProposal() error = %v", err)
		}
		return admission
	}
	first := derive("canonical-read-closing-first", source.CanonicalRef)
	second := derive("canonical-read-closing-second", source.CanonicalRef, first.CanonicalRef)
	input := CanonicalReadInput{
		RootNodeIDs: []string{source.CanonicalRef},
		Relations:   []evidencegraph.CanonicalEdgeRelation{evidencegraph.CanonicalDerivedFrom},
		MaxDepth:    1,
		MaxNodes:    8,
		MaxEdges:    8,
	}

	// Both derived nodes are one hop from the root; the first -> second edge
	// joins two nodes selected at the last depth.
	view, err := readCanonicalGraphView(ctx, db, input)
	if err != nil {
		t.Fatalf("readCanonicalGraphView() error = %v", err)
	}
	if view.Truncated || len(view.Artifact.Nodes) != 3 || len(view.Artifact.Edges) != 3 || len(view.Artifact.Derivations) != 2 {
		t.Fatalf("view = truncated %t, %d nodes/%d edges/%d derivations, want false, 3/3/2",
			view.Truncated, len(view.Artifact.Nodes), len(view.Artifact.Edges), len(view.Artifact.Derivations))
	}
	joined := false
	for _, edge := range view.Artifact.Edges {
		joined = joined || edge.From == first.CanonicalRef && edge.To == second.CanonicalRef
	}
	if !joined {
		t.Fatalf("edges = %+v, want the edge between last-depth nodes", view.Artifact.Edges)
	}

	// The closing edges count against the same edge budget.
	_, err = readCanonicalGraphView(ctx, db, withCanonicalReadEdges(input, 2))
	if err == nil || !strings.Contains(err.Error(), "has no matching derived_from edge in the bounded PostgreSQL view") {
		t.Fatalf("budget-limited error = %v, want incomplete derivation scope", err)
	}

	// Depth 0 now shows the edges among the roots themselves.
	roots, err := readCanonicalGraphView(ctx, db, CanonicalReadInput{
		RootNodeIDs: []string{source.CanonicalRef, first.CanonicalRef},
		MaxDepth:    0,
		MaxNodes:    2,
		MaxEdges:    1,
	})
	if err != nil {
		t.Fatalf("depth-0 readCanonicalGraphView() error = %v", err)
	}
	if roots.Truncated || len(roots.Artifact.Nodes) != 2 || len(roots.Artifact.Edges) != 1 {
		t.Fatalf("depth-0 view = truncated %t, %d nodes/%d edges, want false, 2/1", roots.Truncated, len(roots.Artifact.Nodes), len(roots.Artifact.Edges))
	}
}

func TestReadCanonicalGraphViewZeroEdgeBudgetIsNodeOnly(t *testing.T) {
	ctx := context.Background()
	db := newMockSQLDB()
	admission := admitCanonicalReadFixture(t, ctx, db, "canonical-read-node-only")
	// The raw evidence node supports the source claim, so the roots are joined.
	roots := append([]string{admission.CanonicalRef}, admission.RawEvidenceNodeIDs...)
	input := CanonicalReadInput{RootNodeIDs: roots, MaxDepth: 0, MaxNodes: 8, MaxEdges: 0}

	nodeOnly, err := readCanonicalGraphView(ctx, db, input)
	if err != nil {
		t.Fatalf("readCanonicalGraphView() error = %v", err)
	}
	if nodeOnly.Truncated || len(nodeOnly.Artifact.Nodes) != 2 || len(nodeOnly.Artifact.Edges) != 0 {
		t.Fatalf("node-only view = truncated %t, %d nodes/%d edges, want false, 2/0", nodeOnly.Truncated, len(nodeOnly.Artifact.Nodes), len(nodeOnly.Artifact.Edges))
	}

	withEdge, err := readCanonicalGraphView(ctx, db, withCanonicalReadEdges(input, 1))
	if err != nil {
		t.Fatalf("readCanonicalGraphView(max edges 1) error = %v", err)
	}
	if withEdge.Truncated || len(withEdge.Artifact.Nodes) != 2 || len(withEdge.Artifact.Edges) != 1 {
		t.Fatalf("edge view = truncated %t, %d nodes/%d edges, want false, 2/1", withEdge.Truncated, len(withEdge.Artifact.Nodes), len(withEdge.Artifact.Edges))
	}
}
