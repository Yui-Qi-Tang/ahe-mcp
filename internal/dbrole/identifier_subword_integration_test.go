//go:build integration

package dbrole

import (
	"testing"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidenceingestion"
)

// T11: the identifier subword route uses only built-in functions and an expression
// index, so no profile needs a policy change. Every standard profile runs the search
// through its own restricted runtime pool and gets the candidate.
func TestIntegrationEveryProfileCanRunIdentifierSubwordSearch(t *testing.T) {
	profiles := []Profile{
		ProfileQuery, ProfileInitialLineageReviewer, ProfileIntake, ProfileSourceClaimReviewer,
		ProfileContradictionReviewer, ProfileRelationReviewer, ProfileEndpointReviewer,
		ProfileHistoricalDerivationReviewer, ProfileWithdrawalReviewer, ProfileSourceAssessmentReviewer,
		ProfileContradictionWithdrawalReviewer, ProfileContradictionReopeningReviewer,
		ProfileSupersessionReviewer, ProfileRepositoryIntake, ProfileCoreRecords,
	}
	ctx, pools := roleTestPoolsFor(t, profiles)
	intake := pools[ProfileIntake]
	source, err := evidenceingestion.CaptureManualSource(ctx, intake, evidenceingestion.ManualTextInput{SourceID: "role-ident", SourceVersion: "v1", RequestID: "role-ident-capture", Raw: []byte("Synthetic identifier line.\n")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := evidenceingestion.SubmitExtractorOutput(ctx, intake, evidenceingestion.ExtractorOutputInput{
		RequestID: "role-ident-extract", SourceSnapshotID: source.SourceSnapshotID, ExtractionViewID: source.ExtractionViewID,
		ExtractorDefinition: evidenceingestion.ExtractorDefinitionInput{Name: "synthetic-role-fixture", Version: "v1"},
		Output: evidenceingestion.FrozenExtractorOutput{Proposals: []evidenceingestion.ExtractorProposalOutput{
			{ProposalLocalID: "p1", StatementText: "Call getAaaBbbCcc before every refund.", EvidenceRefs: []string{"span:S1"}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, profile := range profiles {
		t.Run(string(profile), func(t *testing.T) {
			result, err := evidenceingestion.SearchProposalRecordsPage(ctx, pools[profile], evidenceingestion.ProposalSearchInput{
				Query: "AaaBbbCcc", ProposalListInput: evidenceingestion.ProposalListInput{AdmissionOutcome: "pending", Limit: 10},
			})
			if err != nil {
				t.Fatalf("search as %s: %v", profile, err)
			}
			if len(result.Matches) != 0 || len(result.IdentifierCandidates.Candidates) != 1 {
				t.Fatalf("matches=%d candidates=%d, want 0 and 1", len(result.Matches), len(result.IdentifierCandidates.Candidates))
			}
		})
	}
}
