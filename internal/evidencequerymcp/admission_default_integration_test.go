//go:build integration

package evidencequerymcp

import (
	"testing"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidenceingestion"
)

// Searches omit unreviewed pending candidates unless asked; declined proposals
// carry their recorded decision and are marked as not admitted evidence.
func TestIntegrationQueryDefaultExcludesPendingAndShowsDecisions(t *testing.T) {
	ctx, pool := integrationPool(t)
	ingest := func(id string) string {
		t.Helper()
		statement := "Kiwi orchards need " + id + " irrigation."
		got, err := evidenceingestion.IngestManualText(ctx, pool, evidenceingestion.ManualTextInput{SourceID: id, SourceVersion: "1", Raw: []byte(statement), RequestID: id},
			evidenceingestion.FrozenExtractorOutput{Proposals: []evidenceingestion.ExtractorProposalOutput{{ProposalLocalID: "claim", StatementText: statement, EvidenceRefs: []string{"span:S1"}}}})
		if err != nil {
			t.Fatal(err)
		}
		return got.ProposalOccurrenceID
	}
	admitted := ingest("admitted")
	if _, err := evidenceingestion.AdmitPendingProposal(ctx, pool, evidenceingestion.AdmissionInput{ProposalOccurrenceID: admitted}); err != nil {
		t.Fatal(err)
	}
	rejected := ingest("rejected")
	const reason = "TEST APPROVAL STUB: quote does not support the statement"
	if _, err := evidenceingestion.RecordPendingProposalDisposition(ctx, pool, evidenceingestion.ProposalDispositionInput{ProposalOccurrenceID: rejected, Outcome: "rejected", DecisionBy: "TEST APPROVAL STUB", DecisionReason: reason}); err != nil {
		t.Fatal(err)
	}
	pending := ingest("pending")
	server, err := NewServer(pool)
	if err != nil {
		t.Fatal(err)
	}
	check := func(label string, records []GetEvidenceRecordResponse, want ...string) {
		t.Helper()
		got := map[string]GetEvidenceRecordResponse{}
		for _, r := range records {
			got[r.RecordRef.ID] = r
		}
		if len(got) != len(want) {
			t.Fatalf("%s: got %d records, want %v", label, len(got), want)
		}
		for _, id := range want {
			r, ok := got[id]
			if !ok {
				t.Fatalf("%s: missing %s", label, id)
			}
			if r.AdmittedEvidence != (id == admitted) {
				t.Fatalf("%s: %s admitted_evidence=%v", label, id, r.AdmittedEvidence)
			}
			if id == rejected && (r.Decision == nil || r.Decision.DecisionReason != reason || r.Decision.AdmissionDecisionID == "") {
				t.Fatalf("%s: rejected record lacks its decision: %+v", label, r.Decision)
			}
			if id != rejected && r.Decision != nil {
				t.Fatalf("%s: unexpected decision on %s", label, id)
			}
		}
	}
	for outcome, want := range map[string][]string{"": {admitted, rejected}, "not_pending": {admitted, rejected}, "all": {admitted, rejected, pending}, "pending": {pending}} {
		search, err := server.SearchEvidenceRecords(ctx, SearchEvidenceRecordsRequest{Query: "kiwi", AdmissionOutcome: outcome})
		if err != nil {
			t.Fatal(err)
		}
		echo := outcome
		if echo == "" {
			echo = "not_pending"
		}
		if search.QueryExecution.Filters.AdmissionOutcome != echo {
			t.Fatalf("search %q echoed %q", outcome, search.QueryExecution.Filters.AdmissionOutcome)
		}
		records := []GetEvidenceRecordResponse{}
		for _, m := range search.Matches {
			records = append(records, m.Record)
		}
		check("search "+outcome, records, want...)
		list, err := server.ListEvidenceRecords(ctx, ListEvidenceRecordsRequest{AdmissionOutcome: outcome})
		if err != nil {
			t.Fatal(err)
		}
		check("list "+outcome, list.Records, want...)
	}
	brief, err := server.GetGroundedEvidenceBrief(ctx, GetGroundedEvidenceBriefRequest{Query: "kiwi orchards"})
	if err != nil {
		t.Fatal(err)
	}
	if brief.QueryExecution.Filters.AdmissionOutcome != "not_pending" || len(brief.Matches) != 2 {
		t.Fatalf("brief default: filter %q, %d matches", brief.QueryExecution.Filters.AdmissionOutcome, len(brief.Matches))
	}
	for _, m := range brief.Matches {
		if m.RecordRef.ID == pending || m.AdmittedEvidence != (m.RecordRef.ID == admitted) || (m.RecordRef.ID == rejected) != (m.Decision != nil) {
			t.Fatalf("brief match %+v", m)
		}
	}
	if _, err := server.SearchEvidenceRecords(ctx, SearchEvidenceRecordsRequest{Query: "kiwi", AdmissionOutcome: "maybe"}); err == nil {
		t.Fatal("unknown admission_outcome accepted")
	}
}
