//go:build integration

package evidenceingestion

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidenceuse"
	"github.com/jackc/pgx/v5/pgxpool"
)

// contradictionEdgeTestSpan returns the first catalogued span of a claim's sources.
func contradictionEdgeTestSpan(t *testing.T, ctx context.Context, pool *pgxpool.Pool, claim string) GovernanceSpanRef {
	t.Helper()
	sources, err := governanceClaimSources(ctx, pgxDB{pool: pool}, claim)
	if err != nil || len(sources) == 0 {
		t.Fatal("claim sources", sources, err)
	}
	var ref GovernanceSpanRef
	err = pool.QueryRow(ctx, `SELECT s.extraction_view_id,s.span_id FROM span_catalog_entries s JOIN extraction_views v USING(extraction_view_id)
 WHERE v.source_snapshot_id=ANY($1::text[]) ORDER BY 1,2 LIMIT 1`, sources).Scan(&ref.ExtractionViewID, &ref.SpanID)
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

// contradictionEdgeTestForge inserts an event that bypasses the Go review, as a
// profile holding raw INSERT could. Only the SQL guard stands in its way.
func contradictionEdgeTestForge(ctx context.Context, pool *pgxpool.Pool, d GovernanceDisplay, requestID string) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	body, err := json.Marshal(governanceEventBody{Contract: GovernanceEventV1, RequestID: requestID, Subject: governanceDigest("governance-review:sha256:", raw), Display: string(raw), Decision: "approved", Reason: "TEST APPROVAL STUB: forged", ReviewerID: "TEST APPROVAL STUB"})
	if err != nil {
		return err
	}
	table, err := governanceTable(d.Request.Kind)
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `INSERT INTO `+table+`(event_id,request_id,target_id,revision,previous_event_id,body) VALUES($1,$2,$3,$4,NULLIF($5,''),$6)`,
		governanceDigest("governance:sha256:", body), requestID, d.Request.TargetID, d.Request.ExpectedRevision+1, d.Request.PreviousEventID, string(body))
	return err
}

func TestIntegrationContradictionEdgeWithdrawAndRestore(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	_, current := prepareIntegrationClosurePair(t, ctx, pool, "edge-current")
	a := current.CanonicalRef
	pending := createIntegrationClosureExternalProposal(t, ctx, pool, "edge-derived", "EDGE-DERIVED", "r1", "Synthetic derived conflict peer.")
	endpoint := EndpointReviewRequest{Kind: "derived_spec", ProposalOccurrenceID: pending.ProposalOccurrenceID, Derivation: &EndpointDerivation{UsePolicy: "current-action/v1", ParentNodeIDs: []string{a}, Method: "synthetic inference", Producer: "TEST APPROVAL STUB", TraceRef: "synthetic:edge"}}
	endpointReview, err := LoadEndpointReview(ctx, pool, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	admitted, err := AdmitReviewedEndpoint(ctx, pool, ReviewedEndpointAdmissionInput{RequestID: "edge-derived", Review: endpoint, ExpectedSubject: endpointReview.Subject, Decision: "approved", DecisionReason: "TEST APPROVAL STUB", ReviewerID: "TEST APPROVAL STUB"})
	if err != nil {
		t.Fatal(err)
	}
	b := admitted.Admission.CanonicalRef
	outsider := propositionTestClaim(t, ctx, pool, "edge-unrelated")

	pairReview, err := LoadContradictionReview(ctx, pool, contradictionTestRequest(min(a, b), max(a, b), "edge-pair"))
	if err != nil {
		t.Fatal(err)
	}
	pair, err := ApplyReviewedContradiction(ctx, pool, ReviewedContradictionInput{RequestID: "edge-pair-decision", Review: pairReview.Display.Request, ExpectedSubject: pairReview.Subject, Decision: "approved", DecisionReason: "TEST APPROVAL STUB: synthetic independent relation decision", ReviewerID: "TEST APPROVAL STUB"})
	if err != nil {
		t.Fatal(err)
	}
	edge := pair.Decision.CanonicalEdgeID
	outcomes := func(wantA, wantB evidenceuse.Outcome, wantEdges int) {
		t.Helper()
		p, err := ReadEvidenceUseProjection(ctx, pool, []string{a, b})
		if err != nil {
			t.Fatal(err)
		}
		if governanceOutcome(t, p, a) != wantA || governanceOutcome(t, p, b) != wantB || len(p.Snapshot.Contradictions) != wantEdges {
			t.Fatalf("outcomes a=%s b=%s edges=%d, want %s %s %d", governanceOutcome(t, p, a), governanceOutcome(t, p, b), len(p.Snapshot.Contradictions), wantA, wantB, wantEdges)
		}
	}
	outcomes(evidenceuse.Blocked, evidenceuse.Blocked, 1)

	basis := contradictionEdgeTestSpan(t, ctx, pool, a)
	foreign := contradictionEdgeTestSpan(t, ctx, pool, outsider)
	withdraw := GovernanceRequest{Kind: governanceKindContradictionWithdrawal, TargetID: edge, Operation: "withdraw", BasisSpans: []GovernanceSpanRef{basis}}
	for name, bad := range map[string]GovernanceRequest{
		"no basis":         {Kind: governanceKindContradictionWithdrawal, TargetID: edge, Operation: "withdraw"},
		"foreign span":     {Kind: governanceKindContradictionWithdrawal, TargetID: edge, Operation: "withdraw", BasisSpans: []GovernanceSpanRef{foreign}},
		"unknown span":     {Kind: governanceKindContradictionWithdrawal, TargetID: edge, Operation: "withdraw", BasisSpans: []GovernanceSpanRef{{ExtractionViewID: basis.ExtractionViewID, SpanID: "span:S999"}}},
		"restore first":    {Kind: governanceKindContradictionWithdrawal, TargetID: edge, Operation: "restore"},
		"node as target":   {Kind: governanceKindContradictionWithdrawal, TargetID: a, Operation: "withdraw", BasisSpans: []GovernanceSpanRef{basis}},
		"basis on a claim": {Kind: "withdrawal", TargetID: a, Operation: "withdraw", BasisSpans: []GovernanceSpanRef{basis}},
	} {
		if _, err := LoadGovernanceReview(ctx, pool, bad); err == nil {
			t.Fatal("accepted invalid review:", name)
		}
	}

	review, err := LoadGovernanceReview(ctx, pool, withdraw)
	if err != nil {
		t.Fatal(err)
	}
	d := review.Display
	if d.Contradiction == nil || d.Contradiction.EdgeID != edge || d.Contradiction.ReviewReceiptID != pair.ID || d.Contradiction.ReviewScope == "" || len(d.Contradiction.ReviewConditions) != 1 || d.Contradiction.Rationale == "" {
		t.Fatalf("display omits the original approval: %+v", d.Contradiction)
	}
	if len(d.Basis) != 1 || d.Basis[0].QuotedText != "Policy value is v2." || len(d.Materials) < 2 {
		t.Fatalf("display omits cited text or endpoint sources: %+v", d.Basis)
	}
	// The guard itself must refuse what the Go review refuses.
	noBasis := d
	noBasis.Request.BasisSpans, noBasis.Basis = nil, nil
	foreignBasis := d
	foreignBasis.Request.BasisSpans = []GovernanceSpanRef{foreign}
	foreignBasis.Basis = []GovernanceBasisSpan{{ExtractionViewID: foreign.ExtractionViewID, SpanID: foreign.SpanID, QuotedTextHash: d.Basis[0].QuotedTextHash}}
	wrongHash := d
	wrongHash.Basis = []GovernanceBasisSpan{{ExtractionViewID: basis.ExtractionViewID, SpanID: basis.SpanID, QuotedTextHash: "sha256:forged"}}
	earlyRestore := d
	earlyRestore.Request.Operation, earlyRestore.Request.BasisSpans, earlyRestore.Basis = "restore", nil, nil
	for name, forged := range map[string]struct {
		display GovernanceDisplay
		refusal string
	}{
		"no basis":                {noBasis, "one to 32 basis spans"},
		"foreign basis":           {foreignBasis, "retained span of an endpoint source"},
		"wrong hash":              {wrongHash, "retained span of an endpoint source"},
		"restore before withdraw": {earlyRestore, "restore requires an active edge withdrawal"},
	} {
		if err := contradictionEdgeTestForge(ctx, pool, forged.display, "forged-"+name); err == nil || !strings.Contains(err.Error(), forged.refusal) {
			t.Fatalf("guard on forged %s: %v", name, err)
		}
	}

	in := GovernanceDecision{RequestID: "edge-withdraw-1", Review: d.Request, ExpectedSubject: review.Subject, Decision: "approved", Reason: "TEST APPROVAL STUB: cited line shows a different scope", ReviewerID: "TEST APPROVAL STUB"}
	first, err := ApplyGovernanceDecision(ctx, pool, in)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := ApplyGovernanceDecision(ctx, pool, in)
	if err != nil || !replay.Replayed || replay.EventID != first.EventID {
		t.Fatal("exact replay", replay.Replayed, err)
	}
	changed := in
	changed.Reason = "different"
	if _, err := ApplyGovernanceDecision(ctx, pool, changed); err == nil {
		t.Fatal("changed retry accepted")
	}
	outcomes(evidenceuse.Eligible, evidenceuse.Eligible, 0)

	// The edge and its approval are untouched; only the event chain grew.
	var edges, receipts int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM canonical_graph_edges WHERE canonical_edge_id=$1 AND relation='contradicts'),(SELECT count(*) FROM canonical_contradiction_review_bindings WHERE receipt_id=$2)`, edge, pair.ID).Scan(&edges, &receipts); err != nil || edges != 1 || receipts != 1 {
		t.Fatal("withdrawal rewrote the relation", edges, receipts, err)
	}
	again := withdraw
	again.ExpectedRevision, again.PreviousEventID = 1, first.EventID
	if _, err := LoadGovernanceReview(ctx, pool, again); err == nil || !strings.Contains(err.Error(), "already withdrawn") {
		t.Fatal("double withdrawal", err)
	}
	doubled := d
	doubled.Request.ExpectedRevision, doubled.Request.PreviousEventID = 1, first.EventID
	if err := contradictionEdgeTestForge(ctx, pool, doubled, "forged-double-withdraw"); err == nil || !strings.Contains(err.Error(), "requires an active edge") {
		t.Fatal("guard on double withdrawal:", err)
	}

	restore := GovernanceRequest{Kind: governanceKindContradictionWithdrawal, TargetID: edge, Operation: "restore", ExpectedRevision: 1, PreviousEventID: first.EventID}
	withBasis := restore
	withBasis.BasisSpans = []GovernanceSpanRef{basis}
	if _, err := LoadGovernanceReview(ctx, pool, withBasis); err == nil {
		t.Fatal("restore accepted basis spans")
	}
	second := governanceTestApply(t, ctx, pool, restore, "edge-restore-1")
	if second.Revision != 2 || second.PreviousEventID != first.EventID {
		t.Fatal("restore chain", second.Revision, second.PreviousEventID)
	}
	outcomes(evidenceuse.Blocked, evidenceuse.Blocked, 1)

	history, err := ReadGovernanceHistory(ctx, pool, governanceKindContradictionWithdrawal, edge)
	if err != nil || len(history) != 2 || history[0].Display.Request.Operation != "withdraw" || history[1].Display.Request.Operation != "restore" || len(history[0].Display.Basis) != 1 {
		t.Fatal("history", len(history), err)
	}
	for _, sql := range []string{`UPDATE canonical_contradiction_edge_events SET body=body`, `DELETE FROM canonical_contradiction_edge_events`, `TRUNCATE canonical_contradiction_edge_events`} {
		if _, err := pool.Exec(ctx, sql); err == nil {
			t.Fatal("event history is mutable:", sql)
		}
	}
}

func TestIntegrationContradictionPairReopening(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	a, b := propositionTestClaim(t, ctx, pool, "reopen-a"), propositionTestClaim(t, ctx, pool, "reopen-b")
	a, b = min(a, b), max(a, b)
	outsider := propositionTestClaim(t, ctx, pool, "reopen-unrelated")
	decide := func(requestID, decision string) (ContradictionReview, ContradictionReviewReceipt) {
		t.Helper()
		review, err := LoadContradictionReview(ctx, pool, contradictionTestRequest(a, b, requestID))
		if err != nil {
			t.Fatal(err)
		}
		receipt, err := ApplyReviewedContradiction(ctx, pool, ReviewedContradictionInput{RequestID: requestID + "-decision", Review: review.Display.Request, ExpectedSubject: review.Subject, Decision: decision, DecisionReason: "TEST APPROVAL STUB: synthetic independent relation decision", ReviewerID: "TEST APPROVAL STUB"})
		if err != nil {
			t.Fatal(err)
		}
		return review, receipt
	}
	edges := func() int {
		t.Helper()
		p, err := ReadEvidenceUseProjection(ctx, pool, []string{a, b})
		if err != nil {
			t.Fatal(err)
		}
		return len(p.Snapshot.Contradictions)
	}
	first, rejected := decide("reopen-round-1", "reject")
	if first.Display.ReopenedFrom != nil || rejected.Decision.Outcome != "rejected" {
		t.Fatal("first round", rejected.Decision.Outcome)
	}
	if _, err := LoadContradictionReview(ctx, pool, contradictionTestRequest(a, b, "reopen-round-2")); err == nil {
		t.Fatal("terminal pair reviewed again without a reopening")
	}

	target := rejected.Decision.ProposalID
	basis, foreign := contradictionEdgeTestSpan(t, ctx, pool, a), contradictionEdgeTestSpan(t, ctx, pool, outsider)
	reopen := GovernanceRequest{Kind: governanceKindContradictionReopening, TargetID: target, Operation: "reopen", BasisSpans: []GovernanceSpanRef{basis}}
	for name, bad := range map[string]GovernanceRequest{
		"no basis":        {Kind: governanceKindContradictionReopening, TargetID: target, Operation: "reopen"},
		"foreign span":    {Kind: governanceKindContradictionReopening, TargetID: target, Operation: "reopen", BasisSpans: []GovernanceSpanRef{foreign}},
		"unknown pair":    {Kind: governanceKindContradictionReopening, TargetID: CanonicalContradictionProposalIDPrefix + "missing", Operation: "reopen", BasisSpans: []GovernanceSpanRef{basis}},
		"wrong operation": {Kind: governanceKindContradictionReopening, TargetID: target, Operation: "restore"},
	} {
		if _, err := LoadGovernanceReview(ctx, pool, bad); err == nil {
			t.Fatal("accepted invalid reopening:", name)
		}
	}
	review, err := LoadGovernanceReview(ctx, pool, reopen)
	if err != nil {
		t.Fatal(err)
	}
	d := review.Display
	if d.Contradiction == nil || d.Contradiction.ProposalID != target || d.Contradiction.Outcome != "rejected" || d.Contradiction.EdgeID != "" || d.Contradiction.ReviewReceiptID != rejected.ID || len(d.Basis) != 1 || d.Basis[0].QuotedText == "" || len(d.Materials) != 2 {
		t.Fatalf("display omits the earlier decision, cited text or endpoint sources: %+v", d.Contradiction)
	}
	// Raw inserts meet the same rules in the database guard.
	noBasis, foreignBasis := d, d
	noBasis.Request.BasisSpans, noBasis.Basis = nil, nil
	foreignBasis.Request.BasisSpans = []GovernanceSpanRef{foreign}
	for name, forged := range map[string]GovernanceDisplay{"no basis": noBasis, "foreign basis": foreignBasis} {
		if err := contradictionEdgeTestForge(ctx, pool, forged, "forged-reopen-"+name); err == nil {
			t.Fatal("guard accepted forged reopening:", name)
		}
	}
	decision := GovernanceDecision{RequestID: "reopen-event", Review: d.Request, ExpectedSubject: review.Subject, Decision: "approved", Reason: "TEST APPROVAL STUB: retained text shows the rejection was mistaken", ReviewerID: "TEST APPROVAL STUB"}
	event, err := ApplyGovernanceDecision(ctx, pool, decision)
	if err != nil {
		t.Fatal(err)
	}
	if replay, err := ApplyGovernanceDecision(ctx, pool, decision); err != nil || !replay.Replayed || replay.EventID != event.EventID {
		t.Fatal("exact retry", err)
	}
	if _, err := LoadGovernanceReview(ctx, pool, reopen); err == nil {
		t.Fatal("round reopened twice")
	}
	if edges() != 0 {
		t.Fatal("reopening itself created a conflict")
	}
	// The database alone links rounds, and only for the derived identity.
	for name, sql := range map[string]string{
		"caller-set round":   `INSERT INTO canonical_contradiction_proposals(canonical_contradiction_proposal_id,request_id,request_payload_hash,proposal_fingerprint,node_a_id,node_b_id,relation,rationale,producer_name,producer_version,admission_outcome,reopens_proposal_id) VALUES('contradiction-proposal:forged-1','forged-1','h','f',$1,$2,'contradicts','forged','forged','v1','pending',$3)`,
		"second first round": `INSERT INTO canonical_contradiction_proposals(canonical_contradiction_proposal_id,request_id,request_payload_hash,proposal_fingerprint,node_a_id,node_b_id,relation,rationale,producer_name,producer_version,admission_outcome) SELECT 'contradiction-proposal:forged-2','forged-2','h','f',$1,$2,'contradicts','forged','forged','v1','pending' WHERE $3<>''`,
	} {
		if _, err := pool.Exec(ctx, sql, a, b, target); err == nil {
			t.Fatal("database accepted forged proposal:", name)
		}
	}

	second, admitted := decide("reopen-round-2", "approved")
	from := second.Display.ReopenedFrom
	if second.Mode != "pending_decision" || from == nil || from.ProposalID != target || from.Outcome != "rejected" || from.ReopeningEventID != event.EventID || second.Display.Proposal.ID == target || second.Display.Proposal.ID != reopenedContradictionProposalID(event.EventID) {
		t.Fatalf("second round does not show what it reopens: %+v", from)
	}
	if admitted.Decision.CanonicalEdgeID == "" || edges() != 1 {
		t.Fatal("approved second round is not an active contradiction")
	}
	var linked string
	if err := pool.QueryRow(ctx, `SELECT reopens_proposal_id FROM canonical_contradiction_proposals WHERE canonical_contradiction_proposal_id=$1`, admitted.Decision.ProposalID).Scan(&linked); err != nil || linked != target {
		t.Fatal("round link", linked, err)
	}
	// The earlier decision stays readable and unchanged; an admitted round cannot be reopened.
	if old, err := readContradictionReviewReceipt(ctx, pgxDB{pool: pool}, "request_id", "reopen-round-1-decision"); err != nil || old.ID != rejected.ID || old.Decision.Outcome != "rejected" {
		t.Fatal("first decision changed", err)
	}
	admittedRound := d
	admittedRound.Request.TargetID, admittedRound.Contradiction = admitted.Decision.ProposalID, &GovernanceContradictionEdge{ProposalID: admitted.Decision.ProposalID}
	if err := contradictionEdgeTestForge(ctx, pool, admittedRound, "forged-reopen-admitted"); err == nil || !strings.Contains(err.Error(), "only a rejected or audit-only") {
		t.Fatal("guard reopened an admitted pair:", err)
	}
	if history, err := ReadGovernanceHistory(ctx, pool, governanceKindContradictionReopening, target); err != nil || len(history) != 1 {
		t.Fatal("reopening history", len(history), err)
	}
}

func TestIntegrationContradictionReopeningRequiresClaimEndpoints(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	a := propositionTestClaim(t, ctx, pool, "reopen-kind-a")
	b := propositionTestClaim(t, ctx, pool, "reopen-kind-b")
	var raw string
	if err := pool.QueryRow(ctx, `SELECT from_node_id FROM canonical_graph_edges
		WHERE to_node_id=$1 AND relation='supports_claim' ORDER BY from_node_id LIMIT 1`, a).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	// A pair stored before the endpoint rule. Current writers refuse it, so the
	// pending row is inserted directly, as the schema 54 upgrade test does.
	p, err := prepareCanonicalContradictionProposal(CanonicalContradictionProposalInput{RequestID: "legacy-raw-pair", NodeAID: raw, NodeBID: b, Rationale: "synthetic legacy pair", ProducerName: "fixture", ProducerVersion: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO canonical_contradiction_proposals
 (canonical_contradiction_proposal_id,request_id,request_payload_hash,proposal_fingerprint,node_a_id,node_b_id,relation,rationale,producer_name,producer_version,admission_outcome)
 VALUES($1,$2,$3,$4,$5,$6,'contradicts',$7,$8,$9,'pending')`,
		p.proposalID, p.input.RequestID, p.payloadHash, p.fingerprint, p.input.NodeAID, p.input.NodeBID, p.input.Rationale, p.input.ProducerName, p.input.ProducerVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := RecordPendingCanonicalContradictionDisposition(ctx, pool, CanonicalContradictionDispositionInput{ProposalID: p.proposalID, Outcome: "rejected", DecisionBy: "TEST APPROVAL STUB", DecisionReason: "synthetic legacy rejection"}); err != nil {
		t.Fatal(err)
	}

	basis := contradictionEdgeTestSpan(t, ctx, pool, b)
	reopen := normalizeGovernanceRequest(GovernanceRequest{Kind: governanceKindContradictionReopening, TargetID: p.proposalID, Operation: "reopen", BasisSpans: []GovernanceSpanRef{basis}})
	_, err = LoadGovernanceReview(ctx, pool, reopen)
	assertKind(t, err, ErrorUnsupportedAdmission)

	// The display the getter refuses, as a build without the rule recorded it.
	d := GovernanceDisplay{Contract: GovernanceReviewV1, Request: reopen, Contradiction: &GovernanceContradictionEdge{ProposalID: p.proposalID}, Basis: []GovernanceBasisSpan{{ExtractionViewID: basis.ExtractionViewID, SpanID: basis.SpanID}}}
	if err := pool.QueryRow(ctx, `SELECT store_id FROM evidence_governance_head WHERE singleton`).Scan(&d.StoreID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT quoted_text_hash FROM span_catalog_entries WHERE extraction_view_id=$1 AND span_id=$2`, basis.ExtractionViewID, basis.SpanID).Scan(&d.Basis[0].QuotedTextHash); err != nil {
		t.Fatal(err)
	}
	display, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	decision := GovernanceDecision{RequestID: "legacy-raw-reopen", Review: reopen, ExpectedSubject: governanceDigest("governance-review:sha256:", display), Decision: "approved", Reason: "TEST APPROVAL STUB: forged", ReviewerID: "TEST APPROVAL STUB"}
	_, err = ApplyGovernanceDecision(ctx, pool, decision)
	assertKind(t, err, ErrorUnsupportedAdmission)
	var events int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM canonical_contradiction_pair_reopenings`).Scan(&events); err != nil || events != 0 {
		t.Fatalf("refused reopening left %d events, error=%v", events, err)
	}

	// A reopening already recorded for such a pair stays readable and replays.
	if err := contradictionEdgeTestForge(ctx, pool, d, decision.RequestID); err != nil {
		t.Fatal(err)
	}
	replay, err := ApplyGovernanceDecision(ctx, pool, decision)
	if err != nil || !replay.Replayed {
		t.Fatal("recorded reopening did not replay", err)
	}
	if history, err := ReadGovernanceHistory(ctx, pool, governanceKindContradictionReopening, p.proposalID); err != nil || len(history) != 1 || history[0].EventID != replay.EventID {
		t.Fatal("recorded reopening history", len(history), err)
	}
	_, err = LoadContradictionReview(ctx, pool, contradictionTestRequest(raw, b, "legacy-raw-round-2"))
	assertKind(t, err, ErrorUnsupportedAdmission)
}
