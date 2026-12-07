//go:build integration

package evidenceingestion

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/dbrole"
)

// TEST APPROVAL STUB: every approval and relation decision in this file is a
// simulated decision on synthetic sentences in one disposable schema.

// lineageReviewCandidates decodes conflict_candidates from an encoded review, or
// returns nil when the key is absent.
func lineageReviewCandidates(t *testing.T, review any) (json.RawMessage, *ReviewConflictCandidates) {
	t.Helper()
	raw, err := json.Marshal(review)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	block, ok := top["conflict_candidates"]
	if !ok {
		return nil, nil
	}
	var out ReviewConflictCandidates
	if err := json.Unmarshal(block, &out); err != nil {
		t.Fatal(err)
	}
	return block, &out
}

// Issue #29, section 4.1: an unclassified claim that already has a contradicts
// edge; the registration review must show the peer as existing_direct_relation.
func TestIntegrationRegistrationReviewCarriesConflictCandidates(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	c := registrationNativeFixture(t, ctx, pool, "i29-c", "I29-C")
	peer := registrationNativeFixture(t, ctx, pool, "i29-peer", "I29-PEER")
	cr, err := LoadContradictionReview(ctx, pool, contradictionTestRequest(c.Review.ClaimID, peer.Review.ClaimID, "i29-contradiction"))
	if err != nil {
		t.Fatal(err)
	}
	relation, err := ApplyReviewedContradiction(ctx, pool, ReviewedContradictionInput{RequestID: "i29-contradiction-decision", Review: cr.Display.Request, ExpectedSubject: cr.Subject, Decision: "approved", DecisionReason: "TEST APPROVAL STUB: synthetic formal conflict", ReviewerID: "TEST APPROVAL STUB"})
	if err != nil {
		t.Fatal(err)
	}
	reader := externalRecordRolePool(t, ctx, pool, dbrole.ProfileInitialLineageReviewer)
	review, err := LoadInitialLineageRegistrationReview(ctx, reader, c.Review)
	if err != nil {
		t.Fatal(err)
	}
	block, got := lineageReviewCandidates(t, review)
	t.Logf("registration review conflict_candidates (raw): %s", block)
	if got == nil {
		t.Fatal("registration review has no conflict_candidates")
	}
	origin := review.Grounding.Node.OriginProposalOccurrenceID
	if got.Status != "observed" || len(got.Targets) != 1 || got.Targets[0].ProposalOccurrenceID != origin {
		t.Fatalf("targets: %+v", got.Targets)
	}
	found := false
	for _, s := range got.Targets[0].Suggestions {
		for _, m := range s.Matches {
			if m.Kind == "existing_direct_relation" && s.CanonicalID == peer.Review.ClaimID && m.Edge != nil && m.Edge.ID == relation.Decision.CanonicalEdgeID {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("contradicts peer not delivered as existing_direct_relation")
	}
}

// Section 4.2: the replacement sentence overlaps lexically with a claim of
// another object; the supersession review must list that claim.
func TestIntegrationSupersessionReviewCarriesConflictCandidates(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	old := registrationNativeFixture(t, ctx, pool, "i29-old", "AHE-42")
	other := createIntegrationClosureExternalProposal(t, ctx, pool, "i29-other", "I29-OTHER", "r1", "The refund approval window is thirty days.")
	otherNode, err := AdmitPendingProposal(ctx, pool, AdmissionInput{ProposalOccurrenceID: other.ProposalOccurrenceID, DecisionBy: "TEST APPROVAL STUB", DecisionReason: "synthetic overlapping claim"})
	if err != nil {
		t.Fatal(err)
	}
	p := createSupersessionExternalProposal(t, ctx, pool, "i29-replacement", "r2", "The refund approval window is forty-five days.")
	reader := externalRecordRolePool(t, ctx, pool, dbrole.ProfileSupersessionReviewer)
	review, err := LoadSupersessionReview(ctx, reader, SupersessionReviewRequest{ProposalOccurrenceID: p.ProposalOccurrenceID, Basis: supersessionIntegrationBasis(), TargetNodeIDs: []string{old.Review.ClaimID}})
	if err != nil {
		t.Fatal(err)
	}
	block, got := lineageReviewCandidates(t, review)
	t.Logf("supersession review conflict_candidates (raw): %s", block)
	if got == nil {
		t.Fatal("supersession review has no conflict_candidates")
	}
	if got.Status != "observed" || len(got.Targets) != 1 || got.Targets[0].ProposalOccurrenceID != p.ProposalOccurrenceID {
		t.Fatalf("targets: %+v", got.Targets)
	}
	found := false
	for _, s := range got.Targets[0].Suggestions {
		found = found || s.CanonicalID == otherNode.CanonicalRef
	}
	if !found {
		t.Fatal("lexically overlapping claim not listed")
	}
	if strings.Contains(string(block), old.Review.ClaimID) {
		t.Logf("note: the replaced claim appears as a candidate of the new sentence")
	}
}

// withoutCandidates returns the encoded review with conflict_candidates removed
// from the top level and the remaining keys in their original order.
func withoutCandidates(t *testing.T, review any) []byte {
	t.Helper()
	raw, err := json.Marshal(review)
	if err != nil {
		t.Fatal(err)
	}
	start := bytes.Index(raw, []byte(`,"conflict_candidates":`))
	if start < 0 {
		t.Fatal("conflict_candidates key missing")
	}
	block, _ := lineageReviewCandidates(t, review)
	end := start + len(`,"conflict_candidates":`) + len(block)
	return append(append([]byte{}, raw[:start]...), raw[end:]...)
}

// suggests reports whether the delivered candidates list the canonical claim.
func suggests(c *ReviewConflictCandidates, canonicalID string) bool {
	for _, target := range c.Targets {
		for _, s := range target.Suggestions {
			if s.CanonicalID == canonicalID {
				return true
			}
		}
	}
	return false
}

// Sections 4.3, 4.4 and 4.6 for the registration review: the advisory is not
// bound, the rest of the reply is byte-identical to the inner (pre-change) reply,
// and neither the inner reader nor the receipt carries candidates.
func TestIntegrationRegistrationReviewCandidatesUnbound(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	in := registrationNativeFixture(t, ctx, pool, "i29-unbound", "I29-UNBOUND")
	reader := externalRecordRolePool(t, ctx, pool, dbrole.ProfileInitialLineageReviewer)
	review, err := LoadInitialLineageRegistrationReview(ctx, reader, in.Review)
	if err != nil {
		t.Fatal(err)
	}
	var bare InitialLineageRegistrationReview
	if err := withReadOnlyTx(ctx, pgxDB{pool: reader}, func(tx sqlTx) error {
		var e error
		bare, e = loadInitialLineageRegistrationReview(ctx, tx, in.Review)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	bareRaw, _ := json.Marshal(bare)
	if bare.ConflictCandidates != nil || !bytes.Equal(withoutCandidates(t, review), bareRaw) || review.Subject != bare.Subject || review.Subject != in.ExpectedSubject {
		t.Fatal("candidate advisory changed the registration reply or subject")
	}
	t.Logf("registration v1 review bytes: total=%d without_candidates=%d", len(mustJSON(t, review)), len(bareRaw))

	// A newly admitted overlapping claim on another object becomes a candidate.
	peer := createIntegrationClosureExternalProposal(t, ctx, pool, "i29-unbound-peer", "I29-UNBOUND-PEER", "r1", "Synthetic initial registration claim.")
	peerNode, err := AdmitPendingProposal(ctx, pool, AdmissionInput{ProposalOccurrenceID: peer.ProposalOccurrenceID, DecisionBy: "TEST APPROVAL STUB", DecisionReason: "synthetic new candidate"})
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := LoadInitialLineageRegistrationReview(ctx, reader, in.Review)
	if err != nil {
		t.Fatal(err)
	}
	if suggests(review.ConflictCandidates, peerNode.CanonicalRef) || !suggests(fresh.ConflictCandidates, peerNode.CanonicalRef) {
		t.Fatal("new candidate not observed by the fresh read only")
	}
	// Pre-existing behaviour, not caused by the advisory: the registration
	// grounding binds governance_revision, so any admission (here the new
	// candidate) changes the subject, and the inner reader shows the same change.
	// Spec 4.3 expected the original subject to stay valid; this is reported for
	// decision rather than asserted either way.
	var bareFresh InitialLineageRegistrationReview
	if err := withReadOnlyTx(ctx, pgxDB{pool: reader}, func(tx sqlTx) error {
		var e error
		bareFresh, e = loadInitialLineageRegistrationReview(ctx, tx, in.Review)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if fresh.Subject != bareFresh.Subject || !bytes.Equal(withoutCandidates(t, fresh), mustJSON(t, bareFresh)) {
		t.Fatal("candidate advisory changed the fresh registration reply or subject")
	}
	t.Logf("subject after unrelated admission unchanged: %v (inner reader agrees: %v)", fresh.Subject == review.Subject, bareFresh.Subject == fresh.Subject)
	if _, err := ApplyInitialLineageRegistration(ctx, pool, in); err != nil {
		t.Logf("apply with the original subject after the new admission: %v", err)
	}
	in.ExpectedSubject = fresh.Subject
	in.RequestID += "-refreshed"
	receipt, err := ApplyInitialLineageRegistration(ctx, pool, in)
	if err != nil {
		t.Fatal("refreshed approval rejected: ", err)
	}
	if bytes.Contains(mustJSON(t, receipt), []byte(`"conflict_candidates"`)) {
		t.Fatal("live advisory persisted in registration receipt")
	}
	// The registration getter has no terminal replay review: once registered,
	// the claim is refused (pre-existing behaviour), so there is no advisory to
	// deliver for it.
	if _, err := LoadInitialLineageRegistrationReview(ctx, reader, in.Review); err == nil {
		t.Fatal("registered claim still produced a registration review")
	}
}

// Sections 4.3, 4.4 and 4.6 for the supersession review.
func TestIntegrationSupersessionReviewCandidatesUnbound(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	old := registrationNativeFixture(t, ctx, pool, "i29-sunbound-old", "AHE-42")
	p := createSupersessionExternalProposal(t, ctx, pool, "i29-sunbound-new", "r2", "The settlement cutoff moves to Friday noon.")
	req := SupersessionReviewRequest{ProposalOccurrenceID: p.ProposalOccurrenceID, Basis: supersessionIntegrationBasis(), TargetNodeIDs: []string{old.Review.ClaimID}}
	reader := externalRecordRolePool(t, ctx, pool, dbrole.ProfileSupersessionReviewer)
	review, err := LoadSupersessionReview(ctx, reader, req)
	if err != nil {
		t.Fatal(err)
	}
	var bare SupersessionReview
	if err := withReadOnlyTx(ctx, pgxDB{pool: reader}, func(tx sqlTx) error {
		head, e := loadCanonicalSupersessionHead(ctx, tx, false)
		if e != nil {
			return e
		}
		r := req
		r.ExpectedRevision, r.ExpectedHeadEventID = head.Revision, head.HeadEventID
		bare, e = loadSupersessionReview(ctx, tx, r)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	bareRaw, _ := json.Marshal(bare)
	if bare.ConflictCandidates != nil || !bytes.Equal(withoutCandidates(t, review), bareRaw) || review.Subject != bare.Subject {
		t.Fatal("candidate advisory changed the supersession reply or subject")
	}
	t.Logf("supersession review bytes: total=%d without_candidates=%d", len(mustJSON(t, review)), len(bareRaw))

	peer := createIntegrationClosureExternalProposal(t, ctx, pool, "i29-sunbound-peer", "I29-SUNBOUND-PEER", "r1", "The settlement cutoff moves to Monday noon.")
	peerNode, err := AdmitPendingProposal(ctx, pool, AdmissionInput{ProposalOccurrenceID: peer.ProposalOccurrenceID, DecisionBy: "TEST APPROVAL STUB", DecisionReason: "synthetic new candidate"})
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := LoadSupersessionReview(ctx, reader, req)
	if err != nil {
		t.Fatal(err)
	}
	if suggests(review.ConflictCandidates, peerNode.CanonicalRef) || !suggests(fresh.ConflictCandidates, peerNode.CanonicalRef) {
		t.Fatal("new candidate not observed by the fresh read only")
	}
	t.Logf("subject after unrelated admission unchanged: %v", fresh.Subject == review.Subject)
	input := ReviewedSupersessionInput{RequestID: "i29-sunbound-decision", Review: review.Display.Request, ExpectedSubject: review.Subject, Decision: "approved", ReviewerID: "TEST APPROVAL STUB", DecisionReason: "TEST APPROVAL STUB: synthetic replacement"}
	receipt, err := AdmitReviewedSupersession(ctx, pool, input)
	if err != nil {
		t.Fatal("unchanged approval rejected after a new candidate appeared: ", err)
	}
	if bytes.Contains(mustJSON(t, receipt), []byte(`"conflict_candidates"`)) {
		t.Fatal("live advisory persisted in supersession receipt")
	}
	// Terminal replay keeps the recorded display and delivers a live advisory,
	// as the three existing getters do in their terminal states.
	after, err := LoadSupersessionReview(ctx, reader, req)
	if err != nil || after.ConflictCandidates == nil || after.Subject != review.Subject || !reflect.DeepEqual(after.Display, review.Display) {
		t.Fatal("supersession replay review lost the display or advisory", err)
	}
	t.Logf("supersession review after admission: mode=%s", after.Lifecycle.Mode)
}

// Section 4.5, limited scope: under this injection neither getter returns a
// review with an empty advisory. It does not isolate a failure of the candidate
// lookup alone: the same injection also fails the inner review reader, so a
// candidate-only failure is not demonstrated here.
func TestIntegrationLineageReviewCandidateFailureIsNotEmpty(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	in := registrationNativeFixture(t, ctx, pool, "i29-fail", "I29-FAIL")
	p := createSupersessionExternalProposal(t, ctx, pool, "i29-fail-new", "r2", "Synthetic replacement for the failure check.")
	sreq := SupersessionReviewRequest{ProposalOccurrenceID: p.ProposalOccurrenceID, Basis: supersessionIntegrationBasis(), TargetNodeIDs: []string{in.Review.ClaimID}}
	regReader := externalRecordRolePool(t, ctx, pool, dbrole.ProfileInitialLineageReviewer)
	supReader := externalRecordRolePool(t, ctx, pool, dbrole.ProfileSupersessionReviewer)
	// Same injection as the existing three getters' test: RLS without policies.
	if _, err := pool.Exec(ctx, `ALTER TABLE canonical_graph_nodes ENABLE ROW LEVEL SECURITY`); err != nil {
		t.Fatal(err)
	}
	regReview, regErr := LoadInitialLineageRegistrationReview(ctx, regReader, in.Review)
	supReview, supErr := LoadSupersessionReview(ctx, supReader, sreq)
	t.Logf("registration error: %v", regErr)
	t.Logf("supersession error: %v", supErr)
	if regErr == nil || supErr == nil {
		t.Fatal("candidate failure became a successful review", regReview.Subject, supReview.Subject)
	}
	// Whether the inner reader alone also fails under this injection (isolation).
	innerReg := withReadOnlyTx(ctx, pgxDB{pool: regReader}, func(tx sqlTx) error {
		_, e := loadInitialLineageRegistrationReview(ctx, tx, in.Review)
		return e
	})
	t.Logf("inner registration reader under the same injection: %v", innerReg)
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Section 4.7: the v2 review keeps its 1 MiB check on the review without the
// advisory; this logs the actual byte counts with and without candidates.
func TestIntegrationRegistrationV2ReviewBytes(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	in := registrationNativeFixture(t, ctx, pool, "i29-v2", "I29-V2")
	sibling := createIntegrationClosureExternalProposal(t, ctx, pool, "i29-v2-sibling", "I29-V2", "r3", "Synthetic sibling claim of the same object.")
	if _, err := AdmitPendingProposal(ctx, pool, AdmissionInput{ProposalOccurrenceID: sibling.ProposalOccurrenceID, DecisionBy: "TEST APPROVAL STUB", DecisionReason: "synthetic sibling"}); err != nil {
		t.Fatal(err)
	}
	reader := externalRecordRolePool(t, ctx, pool, dbrole.ProfileInitialLineageReviewer)
	review, err := LoadInitialLineageRegistrationReview(ctx, reader, in.Review)
	if err != nil {
		t.Fatal(err)
	}
	if review.ContractVersion != "core-initial-lineage-registration/v2" || review.ConflictCandidates == nil {
		t.Fatalf("expected a v2 review with candidates, got %q", review.ContractVersion)
	}
	block, _ := lineageReviewCandidates(t, review)
	t.Logf("registration v2 review bytes: total=%d without_candidates=%d candidates=%d (limit %d)", len(mustJSON(t, review)), len(withoutCandidates(t, review)), len(block), endpointReviewMaxBytes)
}
