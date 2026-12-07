//go:build integration

package evidenceingestion

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidencesupersession"
)

// forgeRegistration signs and inserts a registration row directly, the way a
// writer that bypasses the native API would. Subject and event ID are formed by
// hand so a deliberately invalid contract/binding pair can still be written out.
func (s *sibling) forgeRegistration(review InitialLineageRegistrationReview, contract, subjectPrefix, requestID string, mutate func(*evidencesupersession.RegistrationReviewBinding)) error {
	s.t.Helper()
	b := review.Binding
	if mutate != nil {
		mutate(&b)
	}
	grounding, err := json.Marshal(review.Grounding)
	if err != nil {
		s.t.Fatal(err)
	}
	b.GroundingHash = governanceDigest("sha256:", grounding)
	bindingBody, err := json.Marshal(struct {
		Contract string                                         `json:"contract_version"`
		Binding  evidencesupersession.RegistrationReviewBinding `json:"binding"`
	}{contract, b})
	if err != nil {
		s.t.Fatal(err)
	}
	p := evidencesupersession.InitialRegistrationPayload{ContractVersion: contract, Binding: b, ReviewSubjectID: governanceDigest(subjectPrefix, bindingBody), RequestID: requestID, Reviewer: siblingStub, Reason: siblingStub + ": forged registration"}
	body, err := json.Marshal(p)
	if err != nil {
		s.t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	id := "initial-lineage-registration:v1:sha256:" + hex.EncodeToString(sum[:])
	_, err = s.pool.Exec(s.ctx, `INSERT INTO canonical_initial_lineage_registrations(event_id,request_id,claim_id,lineage_key,body,binding_body,grounding_body) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		id, requestID, b.ClaimID, b.LineageKey, string(body), string(bindingBody), string(grounding))
	return err
}

// T12: the migration-owned trigger rejects invalid v2 registrations written
// directly, and accepts the same row when it is valid (control).
func TestIntegrationSiblingTriggerRejectsInvalidV2Rows(t *testing.T) {
	const v1, v2 = evidencesupersession.InitialRegistrationContractV1, evidencesupersession.InitialRegistrationContractV2
	const p1, p2 = "initial-lineage-review:v1:sha256:", "initial-lineage-review:v2:sha256:"
	s := newSibling(t, "svc-config")
	s.buildClosed()
	s.admitNew("X", "r3")
	s.admitNew("Y", "r4")
	s.register("X", "r3", "retry")
	review, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, s.request("Y", "r4", "limit"))
	if err != nil {
		t.Fatal(err)
	}
	if review.ContractVersion != v2 {
		t.Fatalf("review contract %q", review.ContractVersion)
	}
	reduced := func(b *evidencesupersession.RegistrationReviewBinding) {
		// A list that omits one other admitted claim.
		keyOf := func(node string) string {
			var key string
			_ = s.pool.QueryRow(s.ctx, `SELECT coalesce((SELECT lineage_key FROM canonical_supersession_members WHERE canonical_node_id=$1),'')`, node).Scan(&key)
			return key
		}
		var list []evidencesupersession.ObjectClaimClassification
		for _, name := range []string{"T1", "P1", "L1", "R1", "T2", "P2", "L2", "R2", "X", "Y"} {
			if name == "R1" {
				continue
			}
			list = append(list, evidencesupersession.ObjectClaimClassification{NodeID: s.ids[name], LineageKey: keyOf(s.ids[name])})
		}
		evidencesupersession.SortObjectClaims(list)
		h, err := evidencesupersession.RegistrationObjectManifestHash(b.Basis, b.ClaimID, list)
		if err != nil {
			t.Fatal(err)
		}
		b.CreationObjectManifestHash = h
	}
	usedSlot := func(b *evidencesupersession.RegistrationReviewBinding) {
		b.Basis.SlotID = "retry"
		key, err := b.Basis.Key()
		if err != nil {
			t.Fatal(err)
		}
		b.LineageKey = key
	}
	cases := []struct {
		name, contract, prefix string
		mutate                 func(*evidencesupersession.RegistrationReviewBinding)
		want                   string
	}{
		{"list missing a claim", v2, p2, reduced, "does not match the complete admitted claim list"},
		{"v1 label on a v2 binding", v1, p1, nil, "noncanonical initial registration authority"},
		{"v1 subject under v2", v2, p1, nil, "exact review or anchor mismatch"},
		{"unknown contract", "core-initial-lineage-registration/v3", p2, nil, "unknown initial registration contract version"},
		{"used slot", v2, p2, usedSlot, "requires original unclassified source claim and fresh lineage"},
	}
	before := s.snapshot()
	for i, tc := range cases {
		err := s.forgeRegistration(review, tc.contract, tc.prefix, "t12-"+itoa(i), tc.mutate)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want %q", tc.name, err, tc.want)
		}
	}
	if removed, added := diffSnapshots(before, s.snapshot()); len(removed) != 0 || len(added) != 0 {
		t.Fatalf("rejected rows left writes: removed=%v added=%v", removed, added)
	}
	// Control: the same machinery writes a valid v2 row, so the rejections above are real.
	if err := s.forgeRegistration(review, v2, p2, "t12-control", nil); err != nil {
		t.Fatalf("valid forged v2 row rejected: %v", err)
	}
	s.wantUsable(append(append([]string{}, siblingHeads...), "X", "Y")...)
}

// A v2 row for an object that has only that one claim is rejected: the singleton
// form is v1 only, so the two contracts cannot be mixed.
func TestIntegrationSiblingTriggerRejectsV2OnSingletonObject(t *testing.T) {
	s := newSibling(t, "single-object")
	s.admitNew("X", "r1")
	review, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, s.request("X", "r1", "retry"))
	if err != nil {
		t.Fatal(err)
	}
	if review.ContractVersion != "" {
		t.Fatalf("singleton review contract %q, want v1 (unset)", review.ContractVersion)
	}
	h, err := evidencesupersession.RegistrationObjectManifestHash(review.Binding.Basis, review.Binding.ClaimID, []evidencesupersession.ObjectClaimClassification{{NodeID: review.Binding.ClaimID}})
	if err != nil {
		t.Fatal(err)
	}
	err = s.forgeRegistration(review, evidencesupersession.InitialRegistrationContractV2, "initial-lineage-review:v2:sha256:", "t12-singleton", func(b *evidencesupersession.RegistrationReviewBinding) { b.CreationObjectManifestHash = h })
	if err == nil || !strings.Contains(err.Error(), "requires an object with 2..50000 admitted claims") {
		t.Fatalf("v2 row on a singleton object: %v", err)
	}
}
