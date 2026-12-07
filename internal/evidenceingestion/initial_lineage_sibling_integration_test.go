//go:build integration

package evidenceingestion

import (
	"os"
	"strings"
	"testing"
)

// T1 reproduces issue #38 as it is: svc-config with eight closed claims (four
// slots, each r1 natively superseded by r2) and a fifth sentence X admitted the
// ordinary way. The four r2 heads lose current use and the review for X is
// refused. AHE_I38_PRECHANGE=1 asserts the refusal that existed on
// develop@8b25bb8; without it the test only asserts what holds before and after
// the change (the heads are blocked until X is registered).
func TestIntegrationSiblingIssue38AsIs(t *testing.T) {
	s := newSibling(t, "svc-config")
	s.buildClosed()
	s.wantUsable(siblingHeads...)
	s.wantSuperseded(siblingOlds...)

	s.admitNew("X", "r3")
	s.wantBlocked(siblingHeads...)
	s.wantBlocked("X")

	_, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, s.request("X", "r3", "retry"))
	t.Logf("review of X: err=%v", err)
	if os.Getenv("AHE_I38_PRECHANGE") == "1" {
		if err == nil || !strings.Contains(err.Error(), "singleton") {
			t.Fatalf("pre-change review of X should be refused as non-singleton, got %v", err)
		}
	}
}

// T2 is the same state after the change: one review and one approval place X in
// the new slot "retry"; the four heads and X become usable.
func TestIntegrationSiblingIssue38NewSlot(t *testing.T) {
	s := newSibling(t, "svc-config")
	s.buildClosed()
	s.admitNew("X", "r3")
	s.wantBlocked(siblingHeads...)

	review, receipt := s.register("X", "r3", "retry")
	if receipt.Replayed || review.Binding.ClaimID != s.ids["X"] {
		t.Fatalf("unexpected receipt %+v", receipt.Record.ID)
	}
	s.wantUsable(append(append([]string{}, siblingHeads...), "X")...)
	s.wantSuperseded(siblingOlds...)
}

// T3: registering X changes no existing row except the store-wide governance
// counter; the new rows appear only in the registration, lineage and member tables.
func TestIntegrationSiblingRegistrationWritesOnlyItsOwnTables(t *testing.T) {
	s := newSibling(t, "svc-config")
	s.buildClosed()
	s.admitNew("X", "r3")
	req := s.request("X", "r3", "retry")
	review, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, req)
	if err != nil {
		t.Fatal(err)
	}
	before := s.snapshot()
	if _, err := ApplyInitialLineageRegistration(s.ctx, s.pool, s.decision(req, review.Subject, "t3-registration")); err != nil {
		t.Fatal(err)
	}
	removed, added := diffSnapshots(before, s.snapshot())
	t.Logf("rows removed or changed per table: %v", removed)
	t.Logf("rows added per table: %v", added)
	if len(removed) != 1 || removed["evidence_governance_head"] != 1 {
		t.Fatalf("existing rows changed beyond the governance counter: %v", removed)
	}
	want := map[string]int{"evidence_governance_head": 1, "canonical_initial_lineage_registrations": 1, "canonical_supersession_lineages": 1, "canonical_supersession_members": 1}
	for table, n := range added {
		if want[table] != n {
			t.Errorf("table %s gained %d rows, want %d", table, n, want[table])
		}
		delete(want, table)
	}
	if len(want) != 0 {
		t.Errorf("expected new rows missing: %v", want)
	}
}

// T6: two unclassified siblings need two registrations; the object stays
// incomplete (heads still blocked) until the second one is placed.
func TestIntegrationSiblingTwoUnclassifiedClaims(t *testing.T) {
	s := newSibling(t, "svc-config")
	s.buildClosed()
	s.admitNew("X", "r3")
	s.admitNew("Y", "r4")
	s.wantBlocked(siblingHeads...)

	s.register("X", "r3", "retry")
	s.wantBlocked(siblingHeads...)
	s.wantBlocked("X")

	review, _ := s.register("Y", "r4", "limit")
	if review.ContractVersion != "core-initial-lineage-registration/v2" {
		t.Fatalf("review contract %q", review.ContractVersion)
	}
	s.wantUsable(append(append([]string{}, siblingHeads...), "X", "Y")...)
}

// T7: a slot that already has a lineage is refused with zero writes and a message
// that names the slot and points to the supersession flow.
func TestIntegrationSiblingUsedSlotIsRefused(t *testing.T) {
	s := newSibling(t, "svc-config")
	s.buildClosed()
	s.admitNew("X", "r3")
	s.admitNew("Y", "r4")
	s.register("X", "r3", "retry")

	for _, slot := range []string{"retry", "timeout"} {
		req := s.request("Y", "r4", slot)
		before := s.snapshot()
		_, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, req)
		if err == nil || !hasAll(err.Error(), "slot field/"+slot, "already used", "get_supersession_review") {
			t.Fatalf("slot %s review error = %v", slot, err)
		}
		_, err = ApplyInitialLineageRegistration(s.ctx, s.pool, s.decision(req, "initial-lineage-review:v2:sha256:"+strings.Repeat("0", 64), "t7-"+slot))
		if err == nil || !strings.Contains(err.Error(), "already used") {
			t.Fatalf("slot %s apply error = %v", slot, err)
		}
		removed, added := diffSnapshots(before, s.snapshot())
		if len(removed) != 0 || len(added) != 0 {
			t.Fatalf("refused registration wrote rows: removed=%v added=%v", removed, added)
		}
	}
}

// T8: a claim that already has membership, is withdrawn, is not a source claim
// or does not belong to the named object is refused, each with zero writes.
func TestIntegrationSiblingIneligibleTargetsAreRefused(t *testing.T) {
	s := newSibling(t, "svc-config")
	s.buildClosed()
	s.admitNew("X", "r3")
	s.admitNew("Y", "r4")
	s.register("X", "r3", "retry")

	var raw string
	if err := s.pool.QueryRow(s.ctx, `SELECT canonical_node_id FROM canonical_graph_nodes WHERE node_kind<>'source_claim' LIMIT 1`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		req  InitialLineageRegistrationRequest
		want string
	}{
		{"already a member", s.request("X", "r3", "other"), "already belongs to a lineage"},
		{"superseded member", InitialLineageRegistrationRequest{ClaimID: s.ids["T1"], ObservationReceiptID: s.observe("r1", siblingOlds...), Basis: s.regBasis("other")}, "already belongs to a lineage"},
		{"not a source claim", InitialLineageRegistrationRequest{ClaimID: raw, ObservationReceiptID: s.observe("r4", "Y"), Basis: s.regBasis("other")}, "original admitted external source claim required"},
		{"other object", func() InitialLineageRegistrationRequest {
			r := s.request("Y", "r4", "other")
			r.Basis.ObjectID = "other-object"
			return r
		}(), "does not match"},
	}
	for _, tc := range cases {
		before := s.snapshot()
		if _, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, tc.req); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: review error = %v, want %q", tc.name, err, tc.want)
		}
		if _, err := ApplyInitialLineageRegistration(s.ctx, s.pool, s.decision(tc.req, "initial-lineage-review:v2:sha256:"+strings.Repeat("0", 64), "t8-"+strings.ReplaceAll(tc.name, " ", "-"))); err == nil {
			t.Errorf("%s: approval accepted", tc.name)
		}
		if removed, added := diffSnapshots(before, s.snapshot()); len(removed) != 0 || len(added) != 0 {
			t.Errorf("%s wrote rows: removed=%v added=%v", tc.name, removed, added)
		}
	}

	// Withdrawn: the claim is excluded from new current use, so it cannot be placed.
	d := governanceTestDecision(t, s.ctx, s.pool, GovernanceRequest{Kind: "withdrawal", TargetID: s.ids["Y"], Operation: "withdraw"}, "t8-withdraw")
	if _, err := ApplyGovernanceDecision(s.ctx, s.pool, d); err != nil {
		t.Fatal(err)
	}
	before := s.snapshot()
	if _, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, s.request("Y", "r4", "limit")); err == nil || !strings.Contains(err.Error(), "withdrawn claim cannot register") {
		t.Errorf("withdrawn review error = %v", err)
	}
	// request() recorded a new observation; only that receipt may differ.
	removed, added := diffSnapshots(before, s.snapshot())
	if len(removed) > 1 || (len(removed) == 1 && removed["evidence_governance_head"] != 1) {
		t.Errorf("withdrawn review changed existing rows: %v %v", removed, added)
	}
}

// T9: a claim admitted to the object after the review makes the approval fail;
// a new review then succeeds.
func TestIntegrationSiblingListChangeAfterReviewRequiresNewReview(t *testing.T) {
	s := newSibling(t, "svc-config")
	s.buildClosed()
	s.admitNew("X", "r3")
	req := s.request("X", "r3", "retry")
	review, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, req)
	if err != nil {
		t.Fatal(err)
	}
	s.admitNew("Y", "r4")

	before := s.snapshot()
	_, err = ApplyInitialLineageRegistration(s.ctx, s.pool, s.decision(req, review.Subject, "t9-stale"))
	if err == nil || !strings.Contains(err.Error(), "review changed") {
		t.Fatalf("stale approval error = %v", err)
	}
	if removed, added := diffSnapshots(before, s.snapshot()); len(removed) != 0 || len(added) != 0 {
		t.Fatalf("stale approval wrote rows: %v %v", removed, added)
	}
	fresh, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, req)
	if err != nil || fresh.Subject == review.Subject {
		t.Fatalf("new review: subject unchanged=%v err=%v", fresh.Subject == review.Subject, err)
	}
	if _, err := ApplyInitialLineageRegistration(s.ctx, s.pool, s.decision(req, fresh.Subject, "t9-fresh")); err != nil {
		t.Fatal(err)
	}
}

// T10: a claim registered by v2 is replaced later by the ordinary fresh-v2
// supersession, without re-registering, and both replays stay exact.
func TestIntegrationSiblingRegisteredClaimCanBeSupersededNatively(t *testing.T) {
	s := newSibling(t, "svc-config")
	s.buildClosed()
	s.admitNew("X", "r3")
	req := s.request("X", "r3", "retry")
	review, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, req)
	if err != nil {
		t.Fatal(err)
	}
	in := s.decision(req, review.Subject, "t10-registration")
	first, err := ApplyInitialLineageRegistration(s.ctx, s.pool, in)
	if err != nil {
		t.Fatal(err)
	}
	s.source("r5", "X2")
	rep := s.replace("X2", "X", "retry")
	if len(rep.Admission.BootstrappedTargetNodeIDs) != 0 {
		t.Fatal("replacement bootstrapped the registered claim again")
	}
	s.wantSuperseded("X")
	s.wantUsable(append(append([]string{}, siblingHeads...), "X2")...)

	again, err := ApplyInitialLineageRegistration(s.ctx, s.pool, in)
	if err != nil || !again.Replayed || again.Record.ID != first.Record.ID {
		t.Fatalf("registration replay after supersession: %v", err)
	}
	projection, err := GetJointLineageCurrentness(s.ctx, s.pool, review.Binding.LineageKey)
	if err != nil || len(projection.FrontierNodeIDs) != 1 || projection.FrontierNodeIDs[0] != s.ids["X2"] {
		t.Fatalf("frontier after supersession: %v %v", projection.FrontierNodeIDs, err)
	}
}

// T16: exact retry replays; the same request ID with any changed input is refused.
func TestIntegrationSiblingRetryAndChangedReuse(t *testing.T) {
	s := newSibling(t, "svc-config")
	s.buildClosed()
	s.admitNew("X", "r3")
	req := s.request("X", "r3", "retry")
	review, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, req)
	if err != nil {
		t.Fatal(err)
	}
	in := s.decision(req, review.Subject, "t16-registration")
	first, err := ApplyInitialLineageRegistration(s.ctx, s.pool, in)
	if err != nil || first.Replayed {
		t.Fatalf("first apply: replayed=%v err=%v", first.Replayed, err)
	}
	again, err := ApplyInitialLineageRegistration(s.ctx, s.pool, in)
	if err != nil || !again.Replayed || again.Record.ID != first.Record.ID {
		t.Fatalf("exact retry: replayed=%v err=%v", again.Replayed, err)
	}
	for name, mutate := range map[string]func(*InitialLineageRegistrationDecision){
		"reason":   func(d *InitialLineageRegistrationDecision) { d.Reason += " changed" },
		"reviewer": func(d *InitialLineageRegistrationDecision) { d.ReviewerID = "someone else" },
		"subject": func(d *InitialLineageRegistrationDecision) {
			d.ExpectedSubject = "initial-lineage-review:v2:sha256:" + strings.Repeat("1", 64)
		},
		"slot": func(d *InitialLineageRegistrationDecision) { d.Review.Basis.SlotID = "elsewhere" },
	} {
		changed := in
		mutate(&changed)
		if _, err := ApplyInitialLineageRegistration(s.ctx, s.pool, changed); err == nil || !strings.Contains(err.Error(), "reused with changed decision") {
			t.Errorf("changed %s: %v", name, err)
		}
	}
}

// T14: two approvals racing for one slot leave exactly one registration; two
// racing for different slots of the same object are ordered by the review
// subject rule: one commits, the other needs a new review, and no state is corrupted.
func TestIntegrationSiblingConcurrentApprovals(t *testing.T) {
	for _, sameSlot := range []bool{true, false} {
		name := map[bool]string{true: "same slot", false: "different slots"}[sameSlot]
		t.Run(name, func(t *testing.T) {
			s := newSibling(t, "svc-config")
			s.buildClosed()
			s.admitNew("X", "r3")
			s.admitNew("Y", "r4")
			slotY := "limit"
			if sameSlot {
				slotY = "retry"
			}
			reqX, reqY := s.request("X", "r3", "retry"), s.request("Y", "r4", slotY)
			rx, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, reqX)
			if err != nil {
				t.Fatal(err)
			}
			ry, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, reqY)
			if err != nil {
				t.Fatal(err)
			}
			decisions := []InitialLineageRegistrationDecision{s.decision(reqX, rx.Subject, "t14-x"), s.decision(reqY, ry.Subject, "t14-y")}
			errs := make(chan error, 2)
			start := make(chan struct{})
			for _, d := range decisions {
				go func() {
					<-start
					_, err := ApplyInitialLineageRegistration(s.ctx, s.pool, d)
					errs <- err
				}()
			}
			close(start)
			var failed []error
			for range decisions {
				if err := <-errs; err != nil {
					failed = append(failed, err)
				}
			}
			if len(failed) != 1 {
				t.Fatalf("want exactly one refusal, got %v", failed)
			}
			var count int
			if err := s.pool.QueryRow(s.ctx, `SELECT count(*) FROM canonical_initial_lineage_registrations`).Scan(&count); err != nil || count != 1 {
				t.Fatalf("registrations = %d, %v", count, err)
			}
			if !sameSlot {
				// The loser needs a fresh review (subject rule), then succeeds.
				loser := decisions[0]
				var winner string
				_ = s.pool.QueryRow(s.ctx, `SELECT claim_id FROM canonical_initial_lineage_registrations`).Scan(&winner)
				if winner == s.ids["X"] {
					loser = decisions[1]
				}
				if !strings.Contains(failed[0].Error(), "review changed") {
					t.Fatalf("loser refusal = %v", failed[0])
				}
				fresh, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, loser.Review)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := ApplyInitialLineageRegistration(s.ctx, s.pool, s.decision(loser.Review, fresh.Subject, loser.RequestID+"-again")); err != nil {
					t.Fatal(err)
				}
				s.wantUsable(append(append([]string{}, siblingHeads...), "X", "Y")...)
			}
		})
	}
}
