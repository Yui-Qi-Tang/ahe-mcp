//go:build integration

package evidenceingestion

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/dbrole"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidencesupersession"
	"github.com/Yui-Qi-Tang/ahe-mcp/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TEST APPROVAL STUB: a withdrawn claim may register (issue #37), but even a
// bounded writer cannot record a grounding whose withdrawal history differs from
// the claim's current one by forging a structurally valid request with the
// newest cut revision.
func TestIntegrationInitialRegistrationSQLRejectsStaleWithdrawalHistory(t *testing.T) {
	for _, tc := range []struct {
		name string
		// before runs after the review is taken and before the forged insert.
		before func(t *testing.T, ctx context.Context, owner *pgxpool.Pool, claim string)
		// prior runs before the review is taken.
		prior func(t *testing.T, ctx context.Context, owner *pgxpool.Pool, claim string)
	}{
		{name: "withdrawn but empty history", before: func(t *testing.T, ctx context.Context, owner *pgxpool.Pool, claim string) {
			governanceTestApply(t, ctx, owner, GovernanceRequest{Kind: "withdrawal", TargetID: claim, Operation: "withdraw"}, "sql-withdrawal")
		}},
		{name: "restored but history misses the restore", prior: func(t *testing.T, ctx context.Context, owner *pgxpool.Pool, claim string) {
			governanceTestApply(t, ctx, owner, GovernanceRequest{Kind: "withdrawal", TargetID: claim, Operation: "withdraw"}, "sql-withdrawal")
		}, before: func(t *testing.T, ctx context.Context, owner *pgxpool.Pool, claim string) {
			w, err := loadWithdrawalReceiptsForTest(ctx, owner, claim)
			if err != nil || len(w) != 1 {
				t.Fatal("withdrawal history", len(w), err)
			}
			governanceTestApply(t, ctx, owner, GovernanceRequest{Kind: "withdrawal", TargetID: claim, Operation: "restore", ExpectedRevision: w[0].Revision, PreviousEventID: w[0].EventID}, "sql-restore")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, owner := initialRegistrationRoleDatabase(t)
			if _, err := migrations.ApplyUp(ctx, owner); err != nil {
				t.Fatal(err)
			}
			in := registrationNativeFixture(t, ctx, owner, "sql-withdrawal", "AHE-42")
			if tc.prior != nil {
				tc.prior(t, ctx, owner, in.Review.ClaimID)
			}
			review, err := LoadInitialLineageRegistrationReview(ctx, owner, in.Review)
			if err != nil {
				t.Fatal(err)
			}
			reviewer := initialRegistrationBoundedPool(t, ctx, owner, dbrole.ProfileInitialLineageReviewer)
			tc.before(t, ctx, owner, in.Review.ClaimID)
			if err := owner.QueryRow(ctx, `SELECT revision FROM evidence_governance_head`).Scan(&review.Grounding.GovernanceRevision); err != nil {
				t.Fatal(err)
			}
			grounding, err := json.Marshal(review.Grounding)
			if err != nil {
				t.Fatal(err)
			}
			review.Binding.GroundingHash = governanceDigest("sha256:", grounding)
			subject, err := review.Binding.SubjectID()
			if err != nil {
				t.Fatal(err)
			}
			p := evidencesupersession.InitialRegistrationPayload{ContractVersion: evidencesupersession.InitialRegistrationContractV1, Binding: review.Binding, ReviewSubjectID: subject, RequestID: in.RequestID, Reviewer: in.ReviewerID, Reason: in.Reason}
			id, err := p.ID()
			if err != nil {
				t.Fatal(err)
			}
			body, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			binding, err := json.Marshal(struct {
				Contract string                                         `json:"contract_version"`
				Binding  evidencesupersession.RegistrationReviewBinding `json:"binding"`
			}{p.ContractVersion, p.Binding})
			if err != nil {
				t.Fatal(err)
			}
			_, err = reviewer.Exec(ctx, `INSERT INTO canonical_initial_lineage_registrations(event_id,request_id,claim_id,lineage_key,body,binding_body,grounding_body) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, in.RequestID, in.Review.ClaimID, p.Binding.LineageKey, string(body), string(binding), string(grounding))
			t.Logf("forged insert: %v", err)
			if err == nil || !strings.Contains(err.Error(), "initial registration grounding does not carry the claim's current withdrawal history") {
				t.Fatal("bounded SQL bypassed withdrawal history guard", err)
			}
			var count int
			if err := owner.QueryRow(ctx, `SELECT (SELECT count(*) FROM canonical_initial_lineage_registrations)+(SELECT count(*) FROM canonical_supersession_members)+(SELECT count(*) FROM canonical_supersession_lineages)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("failed SQL left membership authority", count, err)
			}
		})
	}
}

func loadWithdrawalReceiptsForTest(ctx context.Context, pool *pgxpool.Pool, claim string) ([]GovernanceReceipt, error) {
	var out []GovernanceReceipt
	err := withReadOnlyTx(ctx, pgxDB{pool: pool}, func(tx sqlTx) error {
		var err error
		out, err = loadGovernanceEvents(ctx, tx, "withdrawal", claim)
		return err
	})
	return out, err
}
