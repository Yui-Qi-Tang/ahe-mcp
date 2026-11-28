//go:build integration

package evidencequerymcp

import (
	"slices"
	"testing"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidenceingestion"
)

// The English stages keep claim-shaping words that PostgreSQL's english
// configuration drops, so "not", "only", "after" and "should" must match.
func TestIntegrationEnglishStagesKeepClaimShapingWords(t *testing.T) {
	ctx, pool := integrationPool(t)
	statements := map[string]string{
		"positive":  "Refunds must be completed within 7 days.",
		"negative":  "Refunds must not be completed within 7 days.",
		"after":     "Clients retry after 30 seconds.",
		"before":    "Clients retry before 30 seconds.",
		"may":       "Clients may retry failed jobs.",
		"should":    "Clients should retry failed jobs.",
		"exclusive": "The rule applies only to overseas orders.",
		"general":   "The rule applies to overseas orders.",
		"policy":    "Refund policies apply globally.",
	}
	ids := map[string]string{}
	for name, statement := range statements {
		got, err := evidenceingestion.IngestManualText(ctx, pool, evidenceingestion.ManualTextInput{SourceID: name, SourceVersion: "1", Raw: []byte(statement), RequestID: name},
			evidenceingestion.FrozenExtractorOutput{Proposals: []evidenceingestion.ExtractorProposalOutput{{ProposalLocalID: "claim", StatementText: statement, EvidenceRefs: []string{"span:S1"}}}})
		if err != nil {
			t.Fatal(err)
		}
		ids[got.ProposalOccurrenceID] = name
	}
	server, err := NewServer(pool)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query, completion string
		want              []string
	}{
		{"refunds must not be completed", evidenceingestion.EvidenceQueryCompletionMorphologyCandidates, []string{"negative"}},
		{"clients retry after 30 seconds", evidenceingestion.EvidenceQueryCompletionMorphologyCandidates, []string{"after"}},
		{"clients should retry failed jobs", evidenceingestion.EvidenceQueryCompletionMorphologyCandidates, []string{"should"}},
		{"rule applies only to overseas orders", evidenceingestion.EvidenceQueryCompletionMorphologyCandidates, []string{"exclusive"}},
		// A query word missing from the statement demotes it to a related candidate.
		{"the refund policy", evidenceingestion.EvidenceQueryCompletionRelatedCandidates, []string{"policy"}},
	} {
		brief, err := server.GetGroundedEvidenceBrief(ctx, GetGroundedEvidenceBriefRequest{Query: tc.query, AdmissionOutcome: "all"})
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, m := range brief.Matches {
			got = append(got, ids[m.RecordRef.ID])
		}
		slices.Sort(got)
		execution := brief.QueryExecution
		if !slices.Equal(got, tc.want) || execution.CompletionReason != tc.completion || execution.NormalizerVersion != evidenceingestion.EvidenceQueryNormalizerRecoveryV2 {
			t.Fatalf("%q: got %v (%s, %s), want %v (%s)", tc.query, got, execution.CompletionReason, execution.NormalizerVersion, tc.want, tc.completion)
		}
		for _, attempt := range execution.Attempts[1:] {
			if attempt.TextSearchConfiguration != "ahe_english_all_words" {
				t.Fatalf("%q: attempt %s used %q", tc.query, attempt.Strategy, attempt.TextSearchConfiguration)
			}
		}
	}
}

// An exact simple hit must survive recovery. With PostgreSQL english, a query
// of only stop words compiled to an empty English query, so the morphology
// stage found nothing and the simple hits were dropped. ahe_english_all_words
// stems every word, so every simple match is also a morphology match.
func TestIntegrationStopWordQueriesKeepSimpleHits(t *testing.T) {
	ctx, pool := integrationPool(t)
	statements := map[string]string{"done": "It is done.", "verse": "To be or not to be.", "agreed": "All of them agreed."}
	ids := map[string]string{}
	for name, statement := range statements {
		got, err := evidenceingestion.IngestManualText(ctx, pool, evidenceingestion.ManualTextInput{SourceID: name, SourceVersion: "1", Raw: []byte(statement), RequestID: name},
			evidenceingestion.FrozenExtractorOutput{Proposals: []evidenceingestion.ExtractorProposalOutput{{ProposalLocalID: "claim", StatementText: statement, EvidenceRefs: []string{"span:S1"}}}})
		if err != nil {
			t.Fatal(err)
		}
		ids[got.ProposalOccurrenceID] = name
	}
	server, err := NewServer(pool)
	if err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{"it is": "done", "to be or not to be": "verse", "all of them": "agreed"} {
		brief, err := server.GetGroundedEvidenceBrief(ctx, GetGroundedEvidenceBriefRequest{Query: query, AdmissionOutcome: "all"})
		if err != nil {
			t.Fatal(err)
		}
		execution := brief.QueryExecution
		if len(execution.Attempts) < 2 || execution.Attempts[0].CandidateCount != 1 {
			t.Fatalf("%q: simple attempt %+v", query, execution.Attempts)
		}
		if len(brief.Matches) != 1 || ids[brief.Matches[0].RecordRef.ID] != want || execution.CompletionReason != evidenceingestion.EvidenceQueryCompletionMorphologyCandidates {
			t.Fatalf("%q: simple hit lost: %d matches, %s", query, len(brief.Matches), execution.CompletionReason)
		}
	}
}
