package evidenceingestion

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
)

// governanceKindContradictionWithdrawal stops or restores current-use effect
// of one admitted contradicts edge. The edge and its approval are not rewritten.
const governanceKindContradictionWithdrawal = "contradiction_withdrawal"

// governanceKindContradictionReopening lets one rejected or audit-only pair be
// reviewed again. The terminal proposal and its decision are not rewritten.
const governanceKindContradictionReopening = "contradiction_reopening"

// GovernanceSpanRef selects one persisted span of an extraction view.
type GovernanceSpanRef struct {
	ExtractionViewID string `json:"extraction_view_id"`
	SpanID           string `json:"span_id"`
}

// GovernanceBasisSpan is the exact retained text a withdrawal argument cites.
type GovernanceBasisSpan struct {
	ExtractionViewID string `json:"extraction_view_id"`
	SpanID           string `json:"span_id"`
	SourceSnapshotID string `json:"source_snapshot_id"`
	StartByte        int    `json:"start_byte"`
	EndByte          int    `json:"end_byte"`
	DisplayLine      int    `json:"display_line"`
	QuotedTextHash   string `json:"quoted_text_hash"`
	QuotedText       string `json:"quoted_text"`
}

// GovernanceContradictionEdge shows the reviewed pair and its original
// decision. EdgeID is set for a withdrawal, Outcome for a reopening. Scope,
// conditions and receipt are absent for a pair decided without a native review
// receipt.
type GovernanceContradictionEdge struct {
	EdgeID           string               `json:"edge_id,omitempty"`
	Outcome          string               `json:"outcome,omitempty"`
	NodeA            CanonicalQueryResult `json:"node_a"`
	NodeB            CanonicalQueryResult `json:"node_b"`
	ProposalID       string               `json:"proposal_id"`
	Rationale        string               `json:"rationale"`
	DecisionBy       string               `json:"decision_by"`
	DecisionReason   string               `json:"decision_reason"`
	ReviewReceiptID  string               `json:"review_receipt_id,omitempty"`
	ReviewScope      string               `json:"review_scope,omitempty"`
	ReviewConditions []string             `json:"review_conditions,omitempty"`
}

func validateContradictionCorrectionRequest(r GovernanceRequest) error {
	if len(r.CorrectionIDs)+len(r.Checks)+len(r.MaterialIDs)+len(r.ResolvesEventIDs) > 0 || r.Method != "" || r.CheckerName != "" || r.CheckerVersion != "" || r.CheckedAt != "" {
		return fmt.Errorf("contradiction correction only permits an operation and basis spans")
	}
	if r.Kind == governanceKindContradictionReopening {
		if r.Operation != "reopen" || r.ExpectedRevision != 0 || r.PreviousEventID != "" {
			return fmt.Errorf("a contradiction pair round can only be reopened once")
		}
	} else if r.Operation != "withdraw" && r.Operation != "restore" {
		return fmt.Errorf("contradiction withdrawal only permits withdraw/restore")
	}
	if r.Operation == "restore" {
		if len(r.BasisSpans) > 0 {
			return fmt.Errorf("restore takes no basis spans")
		}
		return nil
	}
	if len(r.BasisSpans) < 1 || len(r.BasisSpans) > 32 {
		return fmt.Errorf("contradiction correction requires one to 32 basis spans")
	}
	seen := map[GovernanceSpanRef]bool{}
	for _, ref := range r.BasisSpans {
		if !consistencyText(ref.ExtractionViewID) || !consistencyText(ref.SpanID) || seen[ref] {
			return fmt.Errorf("empty or duplicate basis span")
		}
		seen[ref] = true
	}
	return nil
}

// loadContradictionCorrectionDisplay fills the pair, both endpoints' complete
// retained sources and the cited spans. lastOperation is the operation of the
// newest event on this target, or empty when there is none.
func loadContradictionCorrectionDisplay(ctx context.Context, tx sqlQueryer, req GovernanceRequest, lastOperation string, d *GovernanceDisplay) error {
	var edge GovernanceContradictionEdge
	var nodeA, nodeB string
	var err error
	if req.Kind == governanceKindContradictionReopening {
		edge.ProposalID = req.TargetID
		err = tx.queryRow(ctx, `SELECT p.node_a_id,p.node_b_id,p.rationale,p.admission_outcome,coalesce(d.decision_by,''),coalesce(d.decision_reason,'')
 FROM canonical_contradiction_proposals p LEFT JOIN canonical_contradiction_admission_decisions d USING(canonical_contradiction_proposal_id)
 WHERE p.canonical_contradiction_proposal_id=$1 AND p.admission_outcome IN ('rejected','audit_only')`, req.TargetID).Scan(&nodeA, &nodeB, &edge.Rationale, &edge.Outcome, &edge.DecisionBy, &edge.DecisionReason)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("only a rejected or audit-only contradiction pair can be reopened")
		}
	} else {
		withdrawn := lastOperation == "withdraw"
		if req.Operation == "restore" && !withdrawn {
			return fmt.Errorf("restore requires an active edge withdrawal")
		}
		if req.Operation == "withdraw" && withdrawn {
			return fmt.Errorf("contradiction edge is already withdrawn")
		}
		edge.EdgeID = req.TargetID
		err = tx.queryRow(ctx, `SELECT g.from_node_id,g.to_node_id,p.canonical_contradiction_proposal_id,p.rationale,d.decision_by,d.decision_reason
 FROM canonical_graph_edges g JOIN canonical_contradiction_admission_decisions d ON d.canonical_edge_id=g.canonical_edge_id
 JOIN canonical_contradiction_proposals p USING(canonical_contradiction_proposal_id)
 WHERE g.canonical_edge_id=$1 AND g.relation='contradicts'`, req.TargetID).Scan(&nodeA, &nodeB, &edge.ProposalID, &edge.Rationale, &edge.DecisionBy, &edge.DecisionReason)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("only an admitted contradiction edge can be withdrawn")
		}
	}
	if err != nil {
		return err
	}
	if edge.NodeA, err = getCanonicalEvidenceByID(ctx, tx, nodeA); err != nil {
		return err
	}
	if edge.NodeB, err = getCanonicalEvidenceByID(ctx, tx, nodeB); err != nil {
		return err
	}
	// A reopened round needs a new contradiction review, which refuses other
	// kinds, so reopening such a pair would only consume its one reopening.
	if req.Kind == governanceKindContradictionReopening {
		for _, node := range []CanonicalQueryResult{edge.NodeA, edge.NodeB} {
			if err := requireContradictionEndpointKind(node.CanonicalID, node.NodeKind); err != nil {
				return err
			}
		}
	}
	receipt, err := readContradictionReviewReceipt(ctx, tx, "proposal_id", edge.ProposalID)
	switch {
	case err == nil:
		edge.ReviewReceiptID, edge.ReviewScope, edge.ReviewConditions = receipt.ID, receipt.Display.Request.Scope, receipt.Display.Request.Conditions
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	d.Contradiction = &edge

	sourceIDs := []string{}
	for _, id := range []string{nodeA, nodeB} {
		ids, err := governanceClaimSources(ctx, tx, id)
		if err != nil {
			return err
		}
		sourceIDs = append(sourceIDs, ids...)
	}
	slices.Sort(sourceIDs)
	sourceIDs = slices.Compact(sourceIDs)
	for _, id := range sourceIDs {
		s, err := loadGovernanceSource(ctx, tx, id)
		if err != nil {
			return err
		}
		d.Materials = append(d.Materials, s)
	}
	for _, ref := range req.BasisSpans {
		span := GovernanceBasisSpan{ExtractionViewID: ref.ExtractionViewID, SpanID: ref.SpanID}
		var quoted []byte
		err := tx.queryRow(ctx, `SELECT v.source_snapshot_id,s.start_byte,s.end_byte,s.display_line,s.quoted_text_hash,s.quoted_text
 FROM span_catalog_entries s JOIN extraction_views v USING(extraction_view_id) WHERE s.extraction_view_id=$1 AND s.span_id=$2`, ref.ExtractionViewID, ref.SpanID).Scan(&span.SourceSnapshotID, &span.StartByte, &span.EndByte, &span.DisplayLine, &span.QuotedTextHash, &quoted)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !slices.Contains(sourceIDs, span.SourceSnapshotID)) {
			return fmt.Errorf("basis must cite a retained span of an endpoint source")
		}
		if err != nil {
			return err
		}
		span.QuotedText = string(quoted)
		d.Basis = append(d.Basis, span)
	}
	if req.Kind == governanceKindContradictionReopening {
		d.Limitations = []string{"Reopening only lets this pair be reviewed once more: it creates no edge, blocks nothing and decides nothing about either endpoint. The earlier decision, its receipt and both endpoints are unchanged, and the new round needs its own complete contradiction review and decision.", "Basis spans are exact retained text of the two endpoints' sources, including their AND ancestry. The system checks that they exist and match their hashes; whether they show the earlier decision was mistaken is the reviewer's judgment."}
		return nil
	}
	d.Limitations = []string{"Withdrawing this edge only stops the recorded pair from blocking current use; restoring it makes the same edge effective again. Neither decides which endpoint is true, nor changes the endpoints, their admission, the original contradiction approval or any other relation.", "Basis spans are exact retained text of the two endpoints' sources, including their AND ancestry. The system checks that they exist and match their hashes; whether they show the original approval was mistaken is the reviewer's judgment. Earlier admissions refused while this pair was active are not revisited."}
	return nil
}
