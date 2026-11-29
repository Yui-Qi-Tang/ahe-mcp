//go:build integration

package evidenceingestion

import (
	"context"
	"slices"
	"testing"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidencegraph"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestIntegrationReadCanonicalGraphViewReturnsBoundedArtifact(t *testing.T) {
	ctx, pool := integrationPool(t)
	input, fixture := integrationInputFixture(t, "canonical-read-view")
	ingested, err := IngestManualText(ctx, pool, input, fixture)
	if err != nil {
		t.Fatalf("IngestManualText() error = %v", err)
	}
	admission, err := AdmitPendingProposal(ctx, pool, AdmissionInput{
		ProposalOccurrenceID: ingested.ProposalOccurrenceID,
		DecisionBy:           "integration-test",
		DecisionReason:       "exercise PostgreSQL canonical read view",
	})
	if err != nil {
		t.Fatalf("AdmitPendingProposal() error = %v", err)
	}

	view, err := ReadCanonicalGraphView(ctx, pool, CanonicalReadInput{
		RootNodeIDs: []string{admission.CanonicalRef},
		MaxDepth:    1,
		MaxNodes:    8,
		MaxEdges:    8,
	})
	if err != nil {
		t.Fatalf("ReadCanonicalGraphView() error = %v", err)
	}
	if view.Truncated || len(view.Artifact.Nodes) != 2 || len(view.Artifact.Edges) != 1 {
		t.Fatalf("canonical read view = truncated %t, %d nodes/%d edges, want false, 2/1", view.Truncated, len(view.Artifact.Nodes), len(view.Artifact.Edges))
	}
}

func TestIntegrationDerivedAdmissionRoundTripsThroughPostgres(t *testing.T) {
	ctx, pool := integrationPool(t)
	parentInputA, parentFixtureA := integrationInputFixture(t, "derived-parent-a")
	parentInputA.SourceID = "fixture-refund-policy-a"
	parentIngestA, err := IngestManualText(ctx, pool, parentInputA, parentFixtureA)
	if err != nil {
		t.Fatalf("IngestManualText(parent A) error = %v", err)
	}
	parentA, err := AdmitPendingProposal(ctx, pool, AdmissionInput{ProposalOccurrenceID: parentIngestA.ProposalOccurrenceID})
	if err != nil {
		t.Fatalf("AdmitPendingProposal(parent A) error = %v", err)
	}

	parentInputB, parentFixtureB := integrationInputFixture(t, "derived-parent-b")
	parentInputB.SourceID = "fixture-refund-policy-b"
	parentIngestB, err := IngestManualText(ctx, pool, parentInputB, parentFixtureB)
	if err != nil {
		t.Fatalf("IngestManualText(parent B) error = %v", err)
	}
	parentB, err := AdmitPendingProposal(ctx, pool, AdmissionInput{ProposalOccurrenceID: parentIngestB.ProposalOccurrenceID})
	if err != nil {
		t.Fatalf("AdmitPendingProposal(parent B) error = %v", err)
	}

	derivedInput, derivedFixture := integrationInputFixture(t, "derived-target")
	derivedInput.SourceID = "fixture-refund-policy-derived-proposal"
	derivedIngest, err := IngestManualText(ctx, pool, derivedInput, derivedFixture)
	if err != nil {
		t.Fatalf("IngestManualText(derived) error = %v", err)
	}
	admissionInput := AdmissionInput{
		ProposalOccurrenceID: derivedIngest.ProposalOccurrenceID,
		DecisionBy:           "integration-test",
		DecisionReason:       "persist exact AND derivation parents",
		Derivation: &DerivationAdmissionInput{
			ParentNodeIDs: []string{parentB.CanonicalRef, parentA.CanonicalRef},
			Method:        "policy_summary",
			Producer:      "integration-test",
			TraceRef:      "trace:postgres-derived-admission",
		},
	}
	derived, err := AdmitPendingProposal(ctx, pool, admissionInput)
	if err != nil {
		t.Fatalf("AdmitPendingProposal(derived) error = %v", err)
	}
	wantParents := []string{parentA.CanonicalRef, parentB.CanonicalRef}
	slices.Sort(wantParents)
	if derived.DerivationID == "" || !slices.Equal(derived.ParentNodeIDs, wantParents) || len(derived.CanonicalEdgeIDs) != 2 || len(derived.RawEvidenceNodeIDs) != 0 {
		t.Fatalf("derived admission = %+v, want two normalized parents and no raw evidence nodes", derived)
	}

	view, err := ReadCanonicalGraphView(ctx, pool, CanonicalReadInput{
		RootNodeIDs: []string{derived.CanonicalRef},
		Relations:   []evidencegraph.CanonicalEdgeRelation{evidencegraph.CanonicalDerivedFrom},
		MaxDepth:    1,
		MaxNodes:    3,
		MaxEdges:    2,
	})
	if err != nil {
		t.Fatalf("ReadCanonicalGraphView(derived) error = %v", err)
	}
	if view.Truncated || len(view.Artifact.Nodes) != 3 || len(view.Artifact.Edges) != 2 || len(view.Artifact.Derivations) != 1 {
		t.Fatalf("derived read view = truncated %t, %d nodes/%d edges/%d derivations", view.Truncated, len(view.Artifact.Nodes), len(view.Artifact.Edges), len(view.Artifact.Derivations))
	}
	if !slices.Equal(view.Artifact.Derivations[0].Parents, wantParents) {
		t.Fatalf("persisted derivation parents = %v, want %v", view.Artifact.Derivations[0].Parents, wantParents)
	}

	replay, err := AdmitPendingProposal(ctx, pool, admissionInput)
	if err != nil {
		t.Fatalf("replay AdmitPendingProposal(derived) error = %v", err)
	}
	if !replay.Replayed || replay.DerivationID != derived.DerivationID || !slices.Equal(replay.ParentNodeIDs, wantParents) {
		t.Fatalf("derived replay = %+v, want persisted derivation %+v", replay, derived)
	}
	assertTableCount(t, ctx, pool, "canonical_derivations", 1)
	assertTableCount(t, ctx, pool, "canonical_derivation_parents", 2)
}

func TestIntegrationDerivedAdmissionRejectsMissingParentAtomically(t *testing.T) {
	ctx, pool := integrationPool(t)
	input, fixture := integrationInputFixture(t, "derived-missing-parent")
	input.SourceID = "fixture-derived-missing-parent"
	ingested, err := IngestManualText(ctx, pool, input, fixture)
	if err != nil {
		t.Fatalf("IngestManualText() error = %v", err)
	}

	_, err = AdmitPendingProposal(ctx, pool, AdmissionInput{
		ProposalOccurrenceID: ingested.ProposalOccurrenceID,
		Derivation: &DerivationAdmissionInput{
			ParentNodeIDs: []string{"canon-node:missing"},
			Method:        "policy_summary",
			Producer:      "integration-test",
			TraceRef:      "trace:missing-parent",
		},
	})
	assertKind(t, err, ErrorDerivationInvariant)
	assertTableCount(t, ctx, pool, "canonical_graph_nodes", 0)
	assertTableCount(t, ctx, pool, "canonical_graph_edges", 0)
	assertTableCount(t, ctx, pool, "canonical_derivations", 0)
	assertTableCount(t, ctx, pool, "canonical_derivation_parents", 0)
	assertTableCount(t, ctx, pool, "admission_decisions", 0)
	proposal, err := TraceProposalProvenance(ctx, pool, ingested.ProposalOccurrenceID)
	if err != nil {
		t.Fatalf("TraceProposalProvenance() error = %v", err)
	}
	if proposal.AdmissionOutcome != admissionOutcomePending || proposal.CanonicalRef != "" {
		t.Fatalf("failed derived proposal state = %s/%s, want pending/empty", proposal.AdmissionOutcome, proposal.CanonicalRef)
	}
}

// admitReadViewNode admits one manual-text claim, derived when parents are given.
func admitReadViewNode(t *testing.T, ctx context.Context, pool *pgxpool.Pool, name string, parents ...string) AdmissionResult {
	t.Helper()
	input, fixture := integrationInputFixture(t, name)
	input.SourceID = "fixture-" + name
	ingested, err := IngestManualText(ctx, pool, input, fixture)
	if err != nil {
		t.Fatalf("IngestManualText(%s) error = %v", name, err)
	}
	admission := AdmissionInput{ProposalOccurrenceID: ingested.ProposalOccurrenceID}
	if len(parents) > 0 {
		admission.Derivation = &DerivationAdmissionInput{
			ParentNodeIDs: parents,
			Method:        "policy_summary",
			Producer:      "integration-test",
			TraceRef:      "trace:" + name,
		}
	}
	result, err := AdmitPendingProposal(ctx, pool, admission)
	if err != nil {
		t.Fatalf("AdmitPendingProposal(%s) error = %v", name, err)
	}
	return result
}

func assertReadViewShape(t *testing.T, view CanonicalReadView, truncated bool, nodes, edges int) {
	t.Helper()
	if view.Truncated != truncated || len(view.Artifact.Nodes) != nodes || len(view.Artifact.Edges) != edges {
		t.Fatalf("view = truncated %t, %d nodes/%d edges, want %t, %d/%d",
			view.Truncated, len(view.Artifact.Nodes), len(view.Artifact.Edges), truncated, nodes, edges)
	}
}

func hasReadViewEdge(view CanonicalReadView, from, to string, relation evidencegraph.CanonicalEdgeRelation) bool {
	return slices.ContainsFunc(view.Artifact.Edges, func(edge evidencegraph.CanonicalEdge) bool {
		return edge.From == from && edge.To == to && edge.Relation == relation
	})
}

func TestIntegrationReadCanonicalGraphViewLoadsEveryEdgeBetweenSelectedNodes(t *testing.T) {
	ctx, pool := integrationPool(t)
	source := admitReadViewNode(t, ctx, pool, "closing-source")
	first := admitReadViewNode(t, ctx, pool, "closing-first", source.CanonicalRef)
	second := admitReadViewNode(t, ctx, pool, "closing-second", source.CanonicalRef, first.CanonicalRef)

	view, err := ReadCanonicalGraphView(ctx, pool, CanonicalReadInput{
		RootNodeIDs: []string{source.CanonicalRef},
		Relations:   []evidencegraph.CanonicalEdgeRelation{evidencegraph.CanonicalDerivedFrom},
		MaxDepth:    1,
		MaxNodes:    8,
		MaxEdges:    8,
	})
	if err != nil {
		t.Fatalf("ReadCanonicalGraphView() error = %v", err)
	}
	assertReadViewShape(t, view, false, 3, 3)
	if len(view.Artifact.Derivations) != 2 || !hasReadViewEdge(view, first.CanonicalRef, second.CanonicalRef, evidencegraph.CanonicalDerivedFrom) {
		t.Fatalf("view = %d derivations, edges %+v, want 2 and the edge between last-depth nodes", len(view.Artifact.Derivations), view.Artifact.Edges)
	}
}

// An edge from a last-depth node to an unselected node must neither enter the
// view nor use the edge budget.
func TestIntegrationReadCanonicalGraphViewSkipsEdgesLeavingSelection(t *testing.T) {
	ctx, pool := integrationPool(t)
	source := admitReadViewNode(t, ctx, pool, "leaving-source")
	first := admitReadViewNode(t, ctx, pool, "leaving-first", source.CanonicalRef)
	admitReadViewNode(t, ctx, pool, "leaving-second", first.CanonicalRef)

	view, err := ReadCanonicalGraphView(ctx, pool, CanonicalReadInput{
		RootNodeIDs: []string{source.CanonicalRef},
		Relations:   []evidencegraph.CanonicalEdgeRelation{evidencegraph.CanonicalDerivedFrom},
		MaxDepth:    1,
		MaxNodes:    8,
		MaxEdges:    1,
	})
	if err != nil {
		t.Fatalf("ReadCanonicalGraphView() error = %v", err)
	}
	assertReadViewShape(t, view, false, 2, 1)
}

// max_edges 0 is a node-only read: connected roots are returned without edges
// and without truncation. A positive budget returns the edge between them.
func TestIntegrationReadCanonicalGraphViewZeroEdgeBudgetIsNodeOnly(t *testing.T) {
	ctx, pool := integrationPool(t)
	admission := admitReadViewNode(t, ctx, pool, "node-only-source")
	if len(admission.RawEvidenceNodeIDs) == 0 {
		t.Fatal("fixture has no raw evidence node")
	}
	input := CanonicalReadInput{
		RootNodeIDs: append([]string{admission.CanonicalRef}, admission.RawEvidenceNodeIDs[0]),
		MaxDepth:    0,
		MaxNodes:    8,
		MaxEdges:    0,
	}
	nodeOnly, err := ReadCanonicalGraphView(ctx, pool, input)
	if err != nil {
		t.Fatalf("ReadCanonicalGraphView(node only) error = %v", err)
	}
	assertReadViewShape(t, nodeOnly, false, 2, 0)

	input.MaxEdges = 1
	withEdge, err := ReadCanonicalGraphView(ctx, pool, input)
	if err != nil {
		t.Fatalf("ReadCanonicalGraphView(max edges 1) error = %v", err)
	}
	assertReadViewShape(t, withEdge, false, 2, 1)
	if !hasReadViewEdge(withEdge, admission.RawEvidenceNodeIDs[0], admission.CanonicalRef, evidencegraph.CanonicalSupportsClaim) {
		t.Fatalf("edges = %+v, want the supports_claim edge between roots", withEdge.Artifact.Edges)
	}
}

// A non-derived edge between last-depth nodes is loaded rather than silently
// omitted; no derivation check would otherwise notice its absence.
func TestIntegrationReadCanonicalGraphViewLoadsContradictionBetweenLastDepthNodes(t *testing.T) {
	ctx, pool := integrationPool(t)
	left := admitReadViewNode(t, ctx, pool, "last-depth-left")
	right := admitReadViewNode(t, ctx, pool, "last-depth-right")
	derived := admitReadViewNode(t, ctx, pool, "last-depth-derived", left.CanonicalRef, right.CanonicalRef)
	proposal, err := SubmitCanonicalContradictionProposal(ctx, pool, CanonicalContradictionProposalInput{
		RequestID:       "last-depth-contradiction",
		NodeAID:         left.CanonicalRef,
		NodeBID:         right.CanonicalRef,
		Rationale:       "Synthetic incompatible parents for the read-view boundary test.",
		ProducerName:    "integration-test",
		ProducerVersion: "v1",
	})
	if err != nil {
		t.Fatalf("SubmitCanonicalContradictionProposal() error = %v", err)
	}
	if _, err := AdmitPendingCanonicalContradiction(ctx, pool, CanonicalContradictionAdmissionInput{
		ProposalID:     proposal.Proposal.ID,
		DecisionBy:     "integration-test",
		DecisionReason: "TEST APPROVAL STUB: synthetic read-view fixture",
	}); err != nil {
		t.Fatalf("AdmitPendingCanonicalContradiction() error = %v", err)
	}

	view, err := ReadCanonicalGraphView(ctx, pool, CanonicalReadInput{
		RootNodeIDs: []string{derived.CanonicalRef},
		Relations: []evidencegraph.CanonicalEdgeRelation{
			evidencegraph.CanonicalContradicts,
			evidencegraph.CanonicalDerivedFrom,
		},
		MaxDepth: 1,
		MaxNodes: 8,
		MaxEdges: 8,
	})
	if err != nil {
		t.Fatalf("ReadCanonicalGraphView() error = %v", err)
	}
	assertReadViewShape(t, view, false, 3, 3)
	if !slices.ContainsFunc(view.Artifact.Edges, func(edge evidencegraph.CanonicalEdge) bool {
		return edge.Relation == evidencegraph.CanonicalContradicts
	}) {
		t.Fatalf("edges = %+v, want the contradicts edge between the parents", view.Artifact.Edges)
	}
}
