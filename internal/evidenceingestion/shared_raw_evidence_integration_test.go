//go:build integration

package evidenceingestion

import (
	"context"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

const sharedRawExtractor = "shared-raw-span-extractor"

// sharedRawSource captures one three-line external revision. Every line is its
// own span, so two proposals can overlap on the middle line only.
func sharedRawSource(t *testing.T, ctx context.Context, pool *pgxpool.Pool, revision string) ExternalSourceIntakeResult {
	t.Helper()
	envelope := validExternalSourceEnvelope("shared-raw-span-" + revision)
	envelope.Revision = revision
	envelope.Content = "Alpha limit is 10.\nBoth limits apply per tenant.\nBeta limit is 20.\n"
	envelope.ObservedAt = "2026-12-04T02:03:04Z"
	envelope.SourceUpdatedAt = ""
	source, err := CaptureExternalSource(ctx, pool, envelope)
	if err != nil {
		t.Fatalf("CaptureExternalSource(%s) error = %v", revision, err)
	}
	return source
}

func sharedRawProposal(
	t *testing.T,
	ctx context.Context,
	pool *pgxpool.Pool,
	source ExternalSourceIntakeResult,
	requestID, extractor, statement string,
	refs ...string,
) IngestResult {
	t.Helper()
	result, err := SubmitExtractorOutput(ctx, pool, ExtractorOutputInput{
		RequestID:           requestID,
		SourceSnapshotID:    source.SourceSnapshotID,
		ExtractionViewID:    source.ExtractionViewID,
		ExtractorDefinition: ExtractorDefinitionInput{Name: extractor, Version: "v1"},
		Output: FrozenExtractorOutput{Proposals: []ExtractorProposalOutput{{
			ProposalLocalID: "claim",
			StatementText:   statement,
			EvidenceRefs:    refs,
		}}},
	})
	if err != nil {
		t.Fatalf("SubmitExtractorOutput(%s) error = %v", requestID, err)
	}
	return result
}

// Issue #36: a second claim may quote a span an earlier admission already
// materialized even when the two claims quote different span sets.
func TestIntegrationOrdinaryAdmissionSharesRawSpanAcrossSpanSets(t *testing.T) {
	ctx, pool := integrationPool(t)
	source := sharedRawSource(t, ctx, pool, "r1")
	alpha := sharedRawProposal(t, ctx, pool, source, "shared-raw-alpha", sharedRawExtractor,
		"Alpha limit is 10 per tenant.", "span:S1", "span:S2")
	beta := sharedRawProposal(t, ctx, pool, source, "shared-raw-beta", sharedRawExtractor,
		"Beta limit is 20 per tenant.", "span:S2", "span:S3")

	alphaInput := AdmissionInput{ProposalOccurrenceID: alpha.ProposalOccurrenceID}
	first, err := AdmitPendingProposal(ctx, pool, alphaInput)
	if err != nil {
		t.Fatalf("AdmitPendingProposal(alpha) error = %v", err)
	}
	betaInput := AdmissionInput{ProposalOccurrenceID: beta.ProposalOccurrenceID}
	second, err := AdmitPendingProposal(ctx, pool, betaInput)
	if err != nil {
		t.Fatalf("AdmitPendingProposal(beta sharing one span) error = %v", err)
	}
	if len(first.RawEvidenceNodeIDs) != 2 || len(second.RawEvidenceNodeIDs) != 2 ||
		first.RawEvidenceNodeIDs[1] != second.RawEvidenceNodeIDs[0] {
		t.Fatalf("shared span node: first=%v second=%v", first.RawEvidenceNodeIDs, second.RawEvidenceNodeIDs)
	}
	var materialized, reused int
	if err := pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE materialization='materialized'),
		count(*) FILTER (WHERE materialization='reused')
		FROM canonical_ordinary_admission_node_bindings WHERE admission_decision_id=$1`,
		second.AdmissionDecisionID).Scan(&materialized, &reused); err != nil {
		t.Fatal(err)
	}
	if materialized != 2 || reused != 1 {
		t.Fatalf("beta bindings materialized=%d reused=%d, want 2 and 1", materialized, reused)
	}
	// The shared node keeps its first materializer's provenance untouched.
	var owner string
	var refs []string
	if err := pool.QueryRow(ctx, `SELECT origin_proposal_occurrence_id,
		ARRAY(SELECT jsonb_array_elements_text(provenance->'origin_refs'))
		FROM canonical_graph_nodes WHERE canonical_node_id=$1`,
		second.RawEvidenceNodeIDs[0]).Scan(&owner, &refs); err != nil {
		t.Fatal(err)
	}
	if owner != alpha.ProposalOccurrenceID || len(refs) != 4 {
		t.Fatalf("shared node owner=%q origin_refs=%v", owner, refs)
	}
	for name, input := range map[string]AdmissionInput{"alpha": alphaInput, "beta": betaInput} {
		replay, err := AdmitPendingProposal(ctx, pool, input)
		if err != nil || !replay.Replayed {
			t.Fatalf("exact replay of %s: result=%+v error=%v", name, replay, err)
		}
	}
	assertTableCount(t, ctx, pool, "canonical_graph_nodes", 5)
}

// A different producer on a shared span stays a conflict; only the span list
// of the first materializer is ignored.
func TestIntegrationOrdinaryAdmissionSharedRawSpanKeepsProducerConflict(t *testing.T) {
	ctx, pool := integrationPool(t)
	source := sharedRawSource(t, ctx, pool, "r1")
	alpha := sharedRawProposal(t, ctx, pool, source, "shared-raw-alpha", sharedRawExtractor,
		"Alpha limit is 10 per tenant.", "span:S1", "span:S2")
	beta := sharedRawProposal(t, ctx, pool, source, "shared-raw-beta", sharedRawExtractor+"-other",
		"Beta limit is 20 per tenant.", "span:S2", "span:S3")
	if _, err := AdmitPendingProposal(ctx, pool, AdmissionInput{ProposalOccurrenceID: alpha.ProposalOccurrenceID}); err != nil {
		t.Fatal(err)
	}
	_, err := AdmitPendingProposal(ctx, pool, AdmissionInput{ProposalOccurrenceID: beta.ProposalOccurrenceID})
	assertKind(t, err, ErrorCanonicalAdmissionInvariant)
	assertTableCount(t, ctx, pool, "admission_decisions", 1)
}

// Issue #35: sibling replacements from one fresh snapshot may share a span.
func TestIntegrationSupersessionSharesRawSpanAcrossSiblingReplacements(t *testing.T) {
	ctx, pool := integrationPool(t)
	oldSource := sharedRawSource(t, ctx, pool, "r1")
	newSource := sharedRawSource(t, ctx, pool, "r2")
	admitOld := func(requestID, statement, ref string) string {
		t.Helper()
		proposal := sharedRawProposal(t, ctx, pool, oldSource, requestID, sharedRawExtractor, statement, ref)
		result, err := AdmitPendingProposal(ctx, pool, AdmissionInput{ProposalOccurrenceID: proposal.ProposalOccurrenceID})
		if err != nil {
			t.Fatalf("AdmitPendingProposal(%s) error = %v", requestID, err)
		}
		return result.CanonicalRef
	}
	oldAlpha := admitOld("shared-raw-old-alpha", "Alpha limit is 10.", "span:S1")
	oldBeta := admitOld("shared-raw-old-beta", "Beta limit is 20.", "span:S3")

	alpha := sharedRawProposal(t, ctx, pool, newSource, "shared-raw-new-alpha", sharedRawExtractor,
		"Alpha limit is 10 per tenant.", "span:S1", "span:S2")
	beta := sharedRawProposal(t, ctx, pool, newSource, "shared-raw-new-beta", sharedRawExtractor,
		"Beta limit is 20 per tenant.", "span:S2", "span:S3")

	alphaBasis := supersessionIntegrationBasis()
	alphaBasis.SlotID = "alpha-limit"
	alphaInput := SupersessionAdmissionInput{
		ProposalOccurrenceID: alpha.ProposalOccurrenceID,
		DecisionBy:           "yuki", DecisionReason: "alpha replacement reviewed",
		Basis: alphaBasis, TargetNodeIDs: []string{oldAlpha},
	}
	first, err := AdmitPendingSupersession(ctx, pool, alphaInput)
	if err != nil {
		t.Fatalf("AdmitPendingSupersession(alpha) error = %v", err)
	}
	head, err := GetCanonicalSupersessionHead(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	betaBasis := supersessionIntegrationBasis()
	betaBasis.SlotID = "beta-limit"
	betaInput := SupersessionAdmissionInput{
		ProposalOccurrenceID: beta.ProposalOccurrenceID,
		DecisionBy:           "yuki", DecisionReason: "beta replacement reviewed",
		Basis: betaBasis, TargetNodeIDs: []string{oldBeta},
		ExpectedRevision: head.Revision, ExpectedHeadEventID: head.HeadEventID,
	}
	second, err := AdmitPendingSupersession(ctx, pool, betaInput)
	if err != nil {
		t.Fatalf("AdmitPendingSupersession(beta sharing one span) error = %v", err)
	}
	if !slices.Contains(second.RawEvidenceNodeIDs, first.RawEvidenceNodeIDs[1]) {
		t.Fatalf("shared span node: first=%v second=%v", first.RawEvidenceNodeIDs, second.RawEvidenceNodeIDs)
	}
	for name, input := range map[string]SupersessionAdmissionInput{"alpha": alphaInput, "beta": betaInput} {
		replay, err := AdmitPendingSupersession(ctx, pool, input)
		if err != nil || !replay.Replayed {
			t.Fatalf("exact replay of %s: result=%+v error=%v", name, replay, err)
		}
	}
	assertTableCount(t, ctx, pool, "canonical_supersession_admission_events", 2)
}
