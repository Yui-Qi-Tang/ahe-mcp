//go:build integration

package evidenceingestion

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TEST APPROVAL STUB: every approval here is simulated on synthetic sentences in
// one disposable schema (see siblingStub).

// withdrawnUse records outcome and reason codes of named claims under current-action/v1.
func (s *sibling) withdrawnUse(names ...string) map[string][]string {
	s.t.Helper()
	ids := make([]string, len(names))
	for i, n := range names {
		ids[i] = s.ids[n]
	}
	p, err := ReadEvidenceUseProjection(s.ctx, s.pool, ids)
	if err != nil {
		s.t.Fatal(err)
	}
	out := map[string][]string{}
	for _, n := range p.Assessment.Nodes {
		for name, id := range s.ids {
			if id == n.NodeID && slices.Contains(names, name) {
				codes := []string{string(n.Outcome)}
				for _, r := range n.Reasons {
					codes = append(codes, r.Code)
				}
				out[name] = codes
			}
		}
	}
	return out
}

func (s *sibling) setWithdrawal(name, op, id string, rev int64, prev string) GovernanceReceipt {
	s.t.Helper()
	d := governanceTestDecision(s.t, s.ctx, s.pool, GovernanceRequest{Kind: "withdrawal", TargetID: s.ids[name], Operation: op, ExpectedRevision: rev, PreviousEventID: prev}, id)
	r, err := ApplyGovernanceDecision(s.ctx, s.pool, d)
	if err != nil {
		s.t.Fatal(err)
	}
	return r
}

// Issue #37: X has no lineage, the T2..R2 heads share its object. After X is
// withdrawn the heads stay incomplete; X must still be able to get its first
// lineage membership through an exact reviewed registration.
func TestIntegrationWithdrawnClaimRegistration(t *testing.T) {
	s := newSibling(t, "svc-config")
	s.buildClosed()
	s.admitNew("X", "r3")
	withdrawal := s.setWithdrawal("X", "withdraw", "i37-withdraw", 0, "")
	before := s.withdrawnUse("X", "T2")
	t.Logf("after withdrawing X, before registration: %v", before)
	if !slices.Contains(before["T2"], "incomplete_currentness") {
		t.Fatalf("T2 should be incomplete before registration: %v", before["T2"])
	}
	var payloadBefore, admissionBefore string
	if err := s.pool.QueryRow(s.ctx, `SELECT n.payload::text, d.admission_decision_id FROM canonical_graph_nodes n JOIN admission_decisions d ON d.canonical_ref=n.canonical_node_id AND d.outcome='admitted' WHERE n.canonical_node_id=$1`, s.ids["X"]).Scan(&payloadBefore, &admissionBefore); err != nil {
		t.Fatal(err)
	}

	req := s.request("X", "r3", "retry")
	review, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, req)
	if err != nil {
		t.Fatalf("review of withdrawn X: %v", err)
	}
	related, _ := json.Marshal(review.Grounding.RelatedGovernance)
	t.Logf("review contract=%s subject=%s", review.ContractVersion, review.Subject)
	t.Logf("review grounding.related_governance (raw): %s", related)
	t.Logf("review limitations (raw): %s", review.Limitations)
	receipt, err := ApplyInitialLineageRegistration(s.ctx, s.pool, s.decision(req, review.Subject, "i37-register"))
	if err != nil {
		t.Fatalf("registration of withdrawn X: %v", err)
	}
	t.Logf("registration event=%s replayed=%t", receipt.Record.ID, receipt.Replayed)

	after := s.withdrawnUse("X", "T2", "P2", "L2", "R2")
	t.Logf("after registration: %v", after)
	if after["X"][0] != "excluded" || !slices.Contains(after["X"], "withdrawn") || slices.Contains(after["X"], "unclassified_currentness") {
		t.Errorf("X after registration: %v", after["X"])
	}
	for _, h := range siblingHeads {
		if slices.Contains(after[h], "incomplete_currentness") {
			t.Errorf("%s still incomplete: %v", h, after[h])
		}
	}
	var payloadAfter, admissionAfter, lastEvent, lastOp string
	if err := s.pool.QueryRow(s.ctx, `SELECT n.payload::text, d.admission_decision_id FROM canonical_graph_nodes n JOIN admission_decisions d ON d.canonical_ref=n.canonical_node_id AND d.outcome='admitted' WHERE n.canonical_node_id=$1`, s.ids["X"]).Scan(&payloadAfter, &admissionAfter); err != nil {
		t.Fatal(err)
	}
	if err := s.pool.QueryRow(s.ctx, `SELECT event_id, (body::jsonb->>'display')::jsonb #>> '{request,operation}' FROM canonical_withdrawal_events WHERE target_id=$1 ORDER BY revision DESC LIMIT 1`, s.ids["X"]).Scan(&lastEvent, &lastOp); err != nil {
		t.Fatal(err)
	}
	if payloadAfter != payloadBefore || admissionAfter != admissionBefore || lastEvent != withdrawal.EventID || lastOp != "withdraw" {
		t.Errorf("registration changed X: payload same=%t admission same=%t withdrawal %s/%s want %s/withdraw", payloadAfter == payloadBefore, admissionAfter == admissionBefore, lastEvent, lastOp, withdrawal.EventID)
	}

	// Section 5.3: restore X afterwards; record only.
	s.setWithdrawal("X", "restore", "i37-restore", withdrawal.Revision, withdrawal.EventID)
	t.Logf("after restoring X: %v", s.withdrawnUse("X", "T2", "P2", "L2", "R2"))
}

// Before the change the review was refused; keep the exact old message out of
// the new behaviour so a reintroduced guard fails loudly.
func TestIntegrationWithdrawnClaimReviewNotRefused(t *testing.T) {
	s := newSibling(t, "svc-config")
	s.buildClosed()
	s.admitNew("X", "r3")
	s.setWithdrawal("X", "withdraw", "i37b-withdraw", 0, "")
	if _, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, s.request("X", "r3", "retry")); err != nil && strings.Contains(err.Error(), "withdrawn claim cannot register") {
		t.Fatalf("withdrawn claim still refused: %v", err)
	} else if err != nil {
		t.Fatal(err)
	}
}

// The ordinary Go review-then-apply path succeeds for a claim never withdrawn,
// currently withdrawn and withdrawn then restored; only the withdrawn review
// carries current_withdrawal.
func TestIntegrationRegistrationAcrossWithdrawalStates(t *testing.T) {
	for _, state := range []string{"never", "withdrawn", "restored"} {
		t.Run(state, func(t *testing.T) {
			s := newSibling(t, "svc-config")
			s.buildClosed()
			s.admitNew("X", "r3")
			switch state {
			case "withdrawn":
				s.setWithdrawal("X", "withdraw", "st-withdraw", 0, "")
			case "restored":
				w := s.setWithdrawal("X", "withdraw", "st-withdraw", 0, "")
				s.setWithdrawal("X", "restore", "st-restore", w.Revision, w.EventID)
			}
			review, _ := s.register("X", "r3", "retry")
			raw, err := json.Marshal(review)
			if err != nil {
				t.Fatal(err)
			}
			has := strings.Contains(string(raw), `"current_withdrawal"`)
			t.Logf("%s: current_withdrawal=%q", state, review.CurrentWithdrawal)
			if has != (state == "withdrawn") {
				t.Fatalf("%s: current_withdrawal present=%t", state, has)
			}
			t.Logf("%s: after registration %v", state, s.withdrawnUse("X", "T2"))
		})
	}
}
