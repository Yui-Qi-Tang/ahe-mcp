//go:build integration

package mcpintegration

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/dbrole"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidenceingestion"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidenceingestionmcp"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/mcpcontradictions"
)

// TEST APPROVAL STUB: synthetic evidence in a disposable DB, through real
// compiled stdio processes and independently installed/qualified DB roles.
func TestIntegrationContradictionEdgeWithdrawalStandardMCP(t *testing.T) {
	dsn := os.Getenv("AHE_DBROLE_ACCEPTANCE_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AHE_DBROLE_ACCEPTANCE_DATABASE_DSN is not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	defer cancel()
	f := newAuthorityProcessFixture(t, ctx, dsn, dbrole.ProfileSourceClaimReviewer, dbrole.ProfileContradictionReviewer, dbrole.ProfileContradictionWithdrawalReviewer, dbrole.ProfileWithdrawalReviewer)
	intake := startAuthorityProcess(t, ctx, "ahe-ingest-mcp", f.intake, f.schema, "intake")
	reviewer := startAuthorityProcess(t, ctx, "ahe-ingest-mcp", f.reviewer, f.schema, "source-claim-reviewer")
	contradiction := startAuthorityProcess(t, ctx, "ahe-ingest-mcp", f.contradiction, f.schema, "contradiction-reviewer")
	claimWithdrawal := startAuthorityProcess(t, ctx, "ahe-ingest-mcp", f.withdrawal, f.schema, "withdrawal-reviewer")
	edges := startAuthorityProcess(t, ctx, "ahe-ingest-mcp", f.edgeWithdrawal, f.schema, "contradiction-withdrawal-reviewer")
	query := startAuthorityProcess(t, ctx, "ahe-query-mcp", f.query, f.schema, "query")
	const getTool, applyTool = "get_contradiction_withdrawal_review", "apply_reviewed_contradiction_withdrawal"
	edges.assertTools(t, []string{getTool, applyTool})
	for _, name := range []string{mcpcontradictions.ToolApply, "apply_reviewed_withdrawal", "prepare_contradiction_withdrawal_batch", "apply_reviewed_contradiction_withdrawal_batch", "admit_reviewed_source_claim"} {
		edges.assertDenied(t, name, map[string]any{})
	}

	admit := func(label, statement string) (string, evidenceingestion.GovernanceSpanRef) {
		src := relationTool[evidenceingestionmcp.SubmitExternalSourceResponse](t, intake, "submit_external_source", evidenceingestion.ExternalSourceEnvelopeV1{SchemaVersion: evidenceingestion.ExternalSourceEnvelopeSchemaV1, RequestID: "source-" + label, SourceSystem: "lab", SourceNamespace: "edge-withdrawal-synthetic", ObjectType: "document", ObjectID: "policy-" + label, Revision: "v1", SourceLocation: "https://example.invalid/policy-" + label, Title: "Synthetic policy " + label, ContentFormat: evidenceingestion.ExternalSourceContentFormatPlainText, ContentFidelity: evidenceingestion.ExternalSourceContentFidelityVerbatim, Content: statement + "\n", Coverage: evidenceingestion.ExternalSourceCoverageFullDocument, Limitations: []string{}, CollectorID: "synthetic-collector", ConnectorID: "synthetic-connector", ObservedAt: "2026-10-14T00:00:00Z"})
		p := relationTool[evidenceingestionmcp.SubmitExtractorOutputResponse](t, intake, "submit_extractor_output", evidenceingestionmcp.SubmitExtractorOutputRequest{RequestID: "extract-" + label, SourceSnapshotID: src.SourceSnapshotID, ExtractionViewID: src.ExtractionViewID, ExtractorDefinition: evidenceingestion.ExtractorDefinitionInput{Name: "synthetic", Version: "v1"}, ExtractorOutput: evidenceingestion.FrozenExtractorOutput{Proposals: []evidenceingestion.ExtractorProposalOutput{{ProposalLocalID: "claim", StatementText: statement, EvidenceRefs: []string{src.Spans[0].SpanID}}}}})
		r := relationTool[evidenceingestionmcp.GetSourceClaimReviewResponse](t, reviewer, "get_source_claim_review", map[string]any{"extraction_attempt_id": p.ExtractionAttemptID, "proposal_occurrence_id": p.ProposalOccurrenceID})
		id := relationTool[evidenceingestionmcp.AdmitPendingProposalResponse](t, reviewer, "admit_reviewed_source_claim", map[string]any{"extraction_attempt_id": p.ExtractionAttemptID, "expected_subject": r.Subject, "decision": "approved", "decision_reason": "TEST APPROVAL STUB: synthetic source review"}).CanonicalRef
		return id, evidenceingestion.GovernanceSpanRef{ExtractionViewID: src.ExtractionViewID, SpanID: src.Spans[0].SpanID}
	}
	aID, aSpan := admit("a", "The synthetic policy permits operation on weekdays.")
	bID, _ := admit("b", "The synthetic policy forbids operation on weekends.")
	_, otherSpan := admit("c", "An unrelated synthetic statement.")
	r := relationTool[evidenceingestion.ContradictionReview](t, contradiction, mcpcontradictions.ToolReview, evidenceingestion.ContradictionReviewRequest{ProposalRequestID: "pair", NodeAID: aID, NodeBID: bID, Rationale: "TEST APPROVAL STUB: misread as incompatible", Scope: "same synthetic release", Conditions: []string{"same operation"}, ProducerName: "synthetic", ProducerVersion: "v1", Relation: "contradicts"})
	edgeID := relationTool[evidenceingestion.ContradictionReviewReceipt](t, contradiction, mcpcontradictions.ToolApply, evidenceingestion.ReviewedContradictionInput{RequestID: "decision", Review: r.Display.Request, ExpectedSubject: r.Subject, Decision: "approved", DecisionReason: "TEST APPROVAL STUB: mistaken approval"}).Decision.CanonicalEdgeID

	active := func() int {
		return len(authorityProcessTool[evidenceingestion.EvidenceUseProjection](t, query, "get_evidence_use_state", map[string]any{"canonical_ids": []string{aID, bID}, "policy": "current-action/v1"}).Snapshot.Contradictions)
	}
	if active() != 1 {
		t.Fatal("approved pair is not active")
	}
	withdraw := evidenceingestion.GovernanceRequest{Kind: "contradiction_withdrawal", TargetID: edgeID, Operation: "withdraw", BasisSpans: []evidenceingestion.GovernanceSpanRef{aSpan}}
	noBasis, foreign, restoreFirst := withdraw, withdraw, withdraw
	noBasis.BasisSpans = nil
	foreign.BasisSpans = []evidenceingestion.GovernanceSpanRef{otherSpan}
	restoreFirst.Operation, restoreFirst.BasisSpans = "restore", nil
	for _, bad := range []evidenceingestion.GovernanceRequest{noBasis, foreign, restoreFirst} {
		relationRejected(t, edges, getTool, bad)
	}
	// Each reviewer keeps its own kind: neither can act for the other.
	relationRejected(t, edges, getTool, evidenceingestion.GovernanceRequest{Kind: "withdrawal", TargetID: aID, Operation: "withdraw"})
	claimWithdrawal.assertDenied(t, applyTool, map[string]any{})

	review := authorityProcessTool[evidenceingestion.GovernanceReview](t, edges, getTool, withdraw)
	if review.Display.Contradiction == nil || review.Display.Contradiction.EdgeID != edgeID || len(review.Display.Basis) != 1 || review.Display.Basis[0].QuotedText == "" || len(review.Display.Materials) != 2 {
		t.Fatal("display lacks the pair, both sources or the cited text")
	}
	if active() != 1 {
		t.Fatal("review getter wrote")
	}
	decision := evidenceingestion.GovernanceDecision{RequestID: "edge-withdraw", Review: review.Display.Request, ExpectedSubject: review.Subject, Decision: "approved", Reason: "TEST APPROVAL STUB: weekdays and weekends do not conflict"}
	for _, p := range []*authorityProcess{query, contradiction, claimWithdrawal} {
		p.assertDenied(t, applyTool, decision)
	}
	receipt := authorityProcessTool[evidenceingestion.GovernanceReceipt](t, edges, applyTool, decision)
	replay := authorityProcessTool[evidenceingestion.GovernanceReceipt](t, edges, applyTool, decision)
	if !replay.Replayed || replay.EventID != receipt.EventID || receipt.ReviewerID != "mock:ahe-ingest-mcp" {
		t.Fatal("native receipt/reviewer/replay mismatch")
	}
	if active() != 0 {
		t.Fatal("withdrawn edge still blocks")
	}
	restore := evidenceingestion.GovernanceRequest{Kind: "contradiction_withdrawal", TargetID: edgeID, Operation: "restore", ExpectedRevision: receipt.Revision, PreviousEventID: receipt.EventID}
	restoreReview := authorityProcessTool[evidenceingestion.GovernanceReview](t, edges, getTool, restore)
	authorityProcessTool[evidenceingestion.GovernanceReceipt](t, edges, applyTool, evidenceingestion.GovernanceDecision{RequestID: "edge-restore", Review: restoreReview.Display.Request, ExpectedSubject: restoreReview.Subject, Decision: "approved", Reason: "TEST APPROVAL STUB: withdrawal was mistaken"})
	if active() != 1 {
		t.Fatal("restored edge does not block")
	}
	history := authorityProcessTool[[]evidenceingestion.GovernanceReceipt](t, query, "get_evidence_governance_history", map[string]any{"kind": "contradiction_withdrawal", "target_id": edgeID})
	if len(history) != 2 {
		t.Fatal("edge history incomplete")
	}
	// The role appends edge events only through the guard; nothing else widens.
	p := lifecyclePool(t, ctx, f, f.edgeWithdrawal)
	for _, sql := range []string{`INSERT INTO canonical_graph_edges SELECT * FROM canonical_graph_edges WHERE false`, `INSERT INTO canonical_withdrawal_events SELECT * FROM canonical_withdrawal_events WHERE false`, `UPDATE canonical_contradiction_edge_events SET body=body WHERE false`, `DELETE FROM canonical_contradiction_edge_events WHERE false`} {
		if _, err := p.Exec(ctx, sql); err == nil {
			t.Fatal("edge withdrawal authority broadened")
		}
	}
}

// TEST APPROVAL STUB: synthetic evidence in a disposable DB, through real
// compiled stdio processes and independently installed/qualified DB roles.
func TestIntegrationContradictionPairReopeningStandardMCP(t *testing.T) {
	dsn := os.Getenv("AHE_DBROLE_ACCEPTANCE_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AHE_DBROLE_ACCEPTANCE_DATABASE_DSN is not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	defer cancel()
	f := newAuthorityProcessFixture(t, ctx, dsn, dbrole.ProfileSourceClaimReviewer, dbrole.ProfileContradictionReviewer, dbrole.ProfileContradictionWithdrawalReviewer, dbrole.ProfileContradictionReopeningReviewer)
	intake := startAuthorityProcess(t, ctx, "ahe-ingest-mcp", f.intake, f.schema, "intake")
	reviewer := startAuthorityProcess(t, ctx, "ahe-ingest-mcp", f.reviewer, f.schema, "source-claim-reviewer")
	contradiction := startAuthorityProcess(t, ctx, "ahe-ingest-mcp", f.contradiction, f.schema, "contradiction-reviewer")
	edges := startAuthorityProcess(t, ctx, "ahe-ingest-mcp", f.edgeWithdrawal, f.schema, "contradiction-withdrawal-reviewer")
	reopening := startAuthorityProcess(t, ctx, "ahe-ingest-mcp", f.pairReopening, f.schema, "contradiction-reopening-reviewer")
	query := startAuthorityProcess(t, ctx, "ahe-query-mcp", f.query, f.schema, "query")
	const getTool, applyTool = "get_contradiction_reopening_review", "apply_reviewed_contradiction_reopening"
	reopening.assertTools(t, []string{getTool, applyTool})
	for _, name := range []string{mcpcontradictions.ToolApply, "apply_reviewed_contradiction_withdrawal", "prepare_contradiction_reopening_batch", "admit_reviewed_source_claim"} {
		reopening.assertDenied(t, name, map[string]any{})
	}

	admit := func(label, statement string) (string, evidenceingestion.GovernanceSpanRef) {
		src := relationTool[evidenceingestionmcp.SubmitExternalSourceResponse](t, intake, "submit_external_source", evidenceingestion.ExternalSourceEnvelopeV1{SchemaVersion: evidenceingestion.ExternalSourceEnvelopeSchemaV1, RequestID: "source-" + label, SourceSystem: "lab", SourceNamespace: "pair-reopening-synthetic", ObjectType: "document", ObjectID: "policy-" + label, Revision: "v1", SourceLocation: "https://example.invalid/policy-" + label, Title: "Synthetic policy " + label, ContentFormat: evidenceingestion.ExternalSourceContentFormatPlainText, ContentFidelity: evidenceingestion.ExternalSourceContentFidelityVerbatim, Content: statement + "\n", Coverage: evidenceingestion.ExternalSourceCoverageFullDocument, Limitations: []string{}, CollectorID: "synthetic-collector", ConnectorID: "synthetic-connector", ObservedAt: "2026-10-14T00:00:00Z"})
		p := relationTool[evidenceingestionmcp.SubmitExtractorOutputResponse](t, intake, "submit_extractor_output", evidenceingestionmcp.SubmitExtractorOutputRequest{RequestID: "extract-" + label, SourceSnapshotID: src.SourceSnapshotID, ExtractionViewID: src.ExtractionViewID, ExtractorDefinition: evidenceingestion.ExtractorDefinitionInput{Name: "synthetic", Version: "v1"}, ExtractorOutput: evidenceingestion.FrozenExtractorOutput{Proposals: []evidenceingestion.ExtractorProposalOutput{{ProposalLocalID: "claim", StatementText: statement, EvidenceRefs: []string{src.Spans[0].SpanID}}}}})
		r := relationTool[evidenceingestionmcp.GetSourceClaimReviewResponse](t, reviewer, "get_source_claim_review", map[string]any{"extraction_attempt_id": p.ExtractionAttemptID, "proposal_occurrence_id": p.ProposalOccurrenceID})
		id := relationTool[evidenceingestionmcp.AdmitPendingProposalResponse](t, reviewer, "admit_reviewed_source_claim", map[string]any{"extraction_attempt_id": p.ExtractionAttemptID, "expected_subject": r.Subject, "decision": "approved", "decision_reason": "TEST APPROVAL STUB: synthetic source review"}).CanonicalRef
		return id, evidenceingestion.GovernanceSpanRef{ExtractionViewID: src.ExtractionViewID, SpanID: src.Spans[0].SpanID}
	}
	aID, aSpan := admit("a", "The synthetic policy permits operation.")
	bID, _ := admit("b", "The synthetic policy forbids operation.")
	_, otherSpan := admit("c", "An unrelated synthetic statement.")
	pair := func(requestID string) evidenceingestion.ContradictionReviewRequest {
		return evidenceingestion.ContradictionReviewRequest{ProposalRequestID: requestID, NodeAID: aID, NodeBID: bID, Rationale: "TEST APPROVAL STUB: synthetic incompatible policy", Scope: "same synthetic release", Conditions: []string{"same operation"}, ProducerName: "synthetic", ProducerVersion: "v1", Relation: "contradicts"}
	}
	active := func() int {
		return len(authorityProcessTool[evidenceingestion.EvidenceUseProjection](t, query, "get_evidence_use_state", map[string]any{"canonical_ids": []string{aID, bID}, "policy": "current-action/v1"}).Snapshot.Contradictions)
	}
	first := relationTool[evidenceingestion.ContradictionReview](t, contradiction, mcpcontradictions.ToolReview, pair("round-1"))
	rejected := relationTool[evidenceingestion.ContradictionReviewReceipt](t, contradiction, mcpcontradictions.ToolApply, evidenceingestion.ReviewedContradictionInput{RequestID: "decision-1", Review: first.Display.Request, ExpectedSubject: first.Subject, Decision: "reject", DecisionReason: "TEST APPROVAL STUB: mistaken rejection"})
	relationRejected(t, contradiction, mcpcontradictions.ToolReview, pair("round-2"))

	target := rejected.Decision.ProposalID
	reopen := evidenceingestion.GovernanceRequest{Kind: "contradiction_reopening", TargetID: target, Operation: "reopen", BasisSpans: []evidenceingestion.GovernanceSpanRef{aSpan}}
	noBasis, foreign := reopen, reopen
	noBasis.BasisSpans = nil
	foreign.BasisSpans = []evidenceingestion.GovernanceSpanRef{otherSpan}
	for _, bad := range []evidenceingestion.GovernanceRequest{noBasis, foreign} {
		relationRejected(t, reopening, getTool, bad)
	}
	review := authorityProcessTool[evidenceingestion.GovernanceReview](t, reopening, getTool, reopen)
	if review.Display.Contradiction == nil || review.Display.Contradiction.Outcome != "rejected" || review.Display.Contradiction.ReviewReceiptID != rejected.ID || len(review.Display.Basis) != 1 || len(review.Display.Materials) != 2 {
		t.Fatal("display lacks the earlier decision, both sources or the cited text")
	}
	decision := evidenceingestion.GovernanceDecision{RequestID: "pair-reopen", Review: review.Display.Request, ExpectedSubject: review.Subject, Decision: "approved", Reason: "TEST APPROVAL STUB: permits and forbids the same operation"}
	for _, p := range []*authorityProcess{query, contradiction, edges} {
		p.assertDenied(t, applyTool, decision)
	}
	receipt := authorityProcessTool[evidenceingestion.GovernanceReceipt](t, reopening, applyTool, decision)
	replay := authorityProcessTool[evidenceingestion.GovernanceReceipt](t, reopening, applyTool, decision)
	if !replay.Replayed || replay.EventID != receipt.EventID || receipt.ReviewerID != "mock:ahe-ingest-mcp" {
		t.Fatal("native receipt/reviewer/replay mismatch")
	}
	relationRejected(t, reopening, getTool, reopen)
	if active() != 0 {
		t.Fatal("reopening itself created a conflict")
	}
	second := relationTool[evidenceingestion.ContradictionReview](t, contradiction, mcpcontradictions.ToolReview, pair("round-2"))
	if second.Mode != "pending_decision" || second.Display.ReopenedFrom == nil || second.Display.ReopenedFrom.ProposalID != target || second.Display.ReopenedFrom.ReopeningEventID != receipt.EventID {
		t.Fatal("second round does not show what it reopens")
	}
	admitted := relationTool[evidenceingestion.ContradictionReviewReceipt](t, contradiction, mcpcontradictions.ToolApply, evidenceingestion.ReviewedContradictionInput{RequestID: "decision-2", Review: second.Display.Request, ExpectedSubject: second.Subject, Decision: "approved", DecisionReason: "TEST APPROVAL STUB: independent relation approval"})
	if admitted.Decision.CanonicalEdgeID == "" || admitted.Decision.ProposalID == target || active() != 1 {
		t.Fatal("approved second round is not an active contradiction")
	}
	history := authorityProcessTool[[]evidenceingestion.GovernanceReceipt](t, query, "get_evidence_governance_history", map[string]any{"kind": "contradiction_reopening", "target_id": target})
	if len(history) != 1 {
		t.Fatal("reopening history incomplete")
	}
	// The role appends reopenings only through the guard; it cannot write pairs.
	p := lifecyclePool(t, ctx, f, f.pairReopening)
	for _, sql := range []string{`INSERT INTO canonical_contradiction_proposals SELECT * FROM canonical_contradiction_proposals WHERE false`, `INSERT INTO canonical_contradiction_edge_events SELECT * FROM canonical_contradiction_edge_events WHERE false`, `INSERT INTO canonical_graph_edges SELECT * FROM canonical_graph_edges WHERE false`, `UPDATE canonical_contradiction_pair_reopenings SET body=body WHERE false`} {
		if _, err := p.Exec(ctx, sql); err == nil {
			t.Fatal("pair reopening authority broadened")
		}
	}
}
