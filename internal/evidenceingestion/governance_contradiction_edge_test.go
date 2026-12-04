package evidenceingestion

import "testing"

func TestValidateContradictionWithdrawalRequest(t *testing.T) {
	span := GovernanceSpanRef{ExtractionViewID: "view:1", SpanID: "span:S1"}
	base := GovernanceRequest{Kind: governanceKindContradictionWithdrawal, TargetID: "canon-edge:1"}
	many := make([]GovernanceSpanRef, 33)
	for i := range many {
		many[i] = GovernanceSpanRef{ExtractionViewID: "view:1", SpanID: "span:S" + string(rune('a'+i))}
	}
	for name, tc := range map[string]struct {
		mutate func(*GovernanceRequest)
		valid  bool
	}{
		"withdraw with basis":    {func(r *GovernanceRequest) { r.Operation, r.BasisSpans = "withdraw", []GovernanceSpanRef{span} }, true},
		"restore without basis":  {func(r *GovernanceRequest) { r.Operation = "restore" }, true},
		"withdraw without basis": {func(r *GovernanceRequest) { r.Operation = "withdraw" }, false},
		"restore with basis":     {func(r *GovernanceRequest) { r.Operation, r.BasisSpans = "restore", []GovernanceSpanRef{span} }, false},
		"duplicate basis":        {func(r *GovernanceRequest) { r.Operation, r.BasisSpans = "withdraw", []GovernanceSpanRef{span, span} }, false},
		"empty span": {func(r *GovernanceRequest) {
			r.Operation, r.BasisSpans = "withdraw", []GovernanceSpanRef{{ExtractionViewID: "view:1"}}
		}, false},
		"too many spans":    {func(r *GovernanceRequest) { r.Operation, r.BasisSpans = "withdraw", many }, false},
		"unknown operation": {func(r *GovernanceRequest) { r.Operation, r.BasisSpans = "assess", []GovernanceSpanRef{span} }, false},
		"correction reference": {func(r *GovernanceRequest) {
			r.Operation, r.BasisSpans, r.CorrectionIDs = "withdraw", []GovernanceSpanRef{span}, []string{"canon-node:1"}
		}, false},
	} {
		r := base
		tc.mutate(&r)
		if err := validateGovernanceRequest(r); (err == nil) != tc.valid {
			t.Errorf("%s: err = %v, want valid = %v", name, err, tc.valid)
		}
	}
	reopen := GovernanceRequest{Kind: governanceKindContradictionReopening, TargetID: "contradiction-proposal:1", Operation: "reopen", BasisSpans: []GovernanceSpanRef{span}}
	if err := validateGovernanceRequest(reopen); err != nil {
		t.Error("reopen with basis:", err)
	}
	for name, mutate := range map[string]func(*GovernanceRequest){
		"reopen without basis":  func(r *GovernanceRequest) { r.BasisSpans = nil },
		"second reopening":      func(r *GovernanceRequest) { r.ExpectedRevision, r.PreviousEventID = 1, "governance:sha256:x" },
		"withdraw as reopening": func(r *GovernanceRequest) { r.Operation = "withdraw" },
	} {
		r := reopen
		mutate(&r)
		if err := validateGovernanceRequest(r); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// Other kinds keep their request shape: basis spans are refused, not ignored.
	claim := GovernanceRequest{Kind: "withdrawal", TargetID: "canon-node:1", Operation: "withdraw", BasisSpans: []GovernanceSpanRef{span}}
	if err := validateGovernanceRequest(claim); err == nil {
		t.Error("claim withdrawal accepted basis spans")
	}
}
