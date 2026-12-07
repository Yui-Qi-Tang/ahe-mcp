//go:build integration

package evidencequerymcp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"testing"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidenceingestion"
)

// The golden file holds what develop@951aec6 (before identifier subword search) returned
// for this fixed scenario. AHE_I40_WRITE_GOLDEN=<path> writes it; run that only on the
// earlier source, never on the changed one. Without the variable the test compares the
// current code with the stored file.
//
// Masked on purpose, and only this: RFC 3339 timestamps that PostgreSQL assigns at
// call time. The governance store ID is fixed below; every other byte must be equal.
const identifierGoldenFile = "testdata/search_other_tools_golden.json"

var goldenTimestamp = regexp.MustCompile(`"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+(Z|[+-][0-9:]+)"`)

func maskedJSON(raw []byte) json.RawMessage {
	return goldenTimestamp.ReplaceAll(raw, []byte(`"<time>"`))
}

// buildOtherToolsScenario seeds sentences that the identifier route would match, so a
// leak of that route into another tool would change its bytes: the query AaaBbbCcc has
// no exact hit but matches getAaaBbbCcc as subwords.
func buildOtherToolsScenario(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	ctx, pool := integrationPool(t)
	if _, err := pool.Exec(ctx, `UPDATE evidence_governance_head SET store_id='store:golden-fixed'`); err != nil {
		t.Fatal(err)
	}
	source, err := evidenceingestion.CaptureManualSource(ctx, pool, evidenceingestion.ManualTextInput{SourceID: "golden-ident", SourceVersion: "v1", Raw: []byte("Synthetic identifier line.\n"), RequestID: "golden-capture"})
	if err != nil {
		t.Fatal(err)
	}
	sentences := map[string]string{
		"s1": "Call getAaaBbbCcc before every refund.",
		"s2": "A refund is paid after the request is approved.",
		"s3": "The AaaBbbCcc option stays disabled by default.",
		"s4": "請呼叫getAaaBbbCcc函式後再退款。",
		"s5": "Refunds are not paid before approval.",
	}
	ids := make([]string, 0, len(sentences))
	for id := range sentences {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	proposals := make([]evidenceingestion.ExtractorProposalOutput, 0, len(ids))
	for _, id := range ids {
		proposals = append(proposals, evidenceingestion.ExtractorProposalOutput{ProposalLocalID: id, StatementText: sentences[id], EvidenceRefs: []string{"span:S1"}})
	}
	if _, err := evidenceingestion.SubmitExtractorOutput(ctx, pool, evidenceingestion.ExtractorOutputInput{
		RequestID: "golden-extract", SourceSnapshotID: source.SourceSnapshotID, ExtractionViewID: source.ExtractionViewID,
		ExtractorDefinition: evidenceingestion.ExtractorDefinitionInput{Name: "synthetic-golden", Version: "v1"},
		Output:              evidenceingestion.FrozenExtractorOutput{Proposals: proposals},
	}); err != nil {
		t.Fatal(err)
	}
	listed, err := evidenceingestion.ListProposalRecords(ctx, pool, evidenceingestion.ProposalListInput{SourceSnapshotID: source.SourceSnapshotID, AdmissionOutcome: "pending", Limit: 100})
	if err != nil || len(listed) != len(ids) {
		t.Fatalf("listed %d proposals, want %d: %v", len(listed), len(ids), err)
	}
	byLocal := map[string]string{}
	for _, p := range listed {
		byLocal[p.ProposalLocalID] = p.ProposalOccurrenceID
	}
	// TEST APPROVAL STUB: disposable synthetic data, never operational review.
	var canonical []string
	for _, id := range []string{"s1", "s2"} {
		admitted, err := evidenceingestion.AdmitPendingProposal(ctx, pool, evidenceingestion.AdmissionInput{ProposalOccurrenceID: byLocal[id], DecisionBy: "TEST APPROVAL STUB", DecisionReason: "synthetic golden admission"})
		if err != nil {
			t.Fatal(err)
		}
		canonical = append(canonical, admitted.CanonicalRef)
	}

	server, err := NewServer(pool)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]json.RawMessage{}
	call := func(key, tool string, input map[string]any) {
		raw, _ := json.Marshal(input)
		got, err := server.CallTool(queryOwnerContext(t, "golden-owner"), tool, raw)
		if err != nil {
			t.Fatal(key, err)
		}
		out[key] = maskedJSON(got)
	}
	for _, mode := range []string{"exact_lexical", "deterministic_lexical_recovery", "experimental_han_lexical_recovery_v1", "experimental_multisurface_lexical_v1", "practical_multisurface_lexical_v1"} {
		for _, query := range []string{"AaaBbbCcc", "getAaaBbbCcc", "refund", "函式", "nothing"} {
			for _, outcome := range []string{"pending", "all"} {
				request := map[string]any{"query": query, "query_mode": mode, "admission_outcome": outcome}
				switch mode {
				case "experimental_multisurface_lexical_v1":
					request["response_schema"] = "grounded-evidence-brief-v6"
				case "practical_multisurface_lexical_v1":
					request["response_schema"] = "grounded-evidence-brief-v7"
				}
				call("brief/"+mode+"/"+query+"/"+outcome, ToolGetGroundedEvidenceBrief, request)
			}
		}
	}
	for _, policy := range []string{"current-action/v1", "grounded-current-action/v1"} {
		call("use_state/"+policy, ToolGetEvidenceUseState, map[string]any{"policy": policy, "canonical_ids": canonical})
		call("plan_check/"+policy, ToolCheckCurrentPlan, map[string]any{"policy": policy, "actions": []any{map[string]any{"action_id": "golden-action", "basis_ids": canonical}}})
	}
	for _, id := range ids {
		suggestions, err := evidenceingestion.SuggestIntakeConflicts(ctx, pool, evidenceingestion.ConflictSuggestionRequest{ProposalOccurrenceID: byLocal[id]})
		if err != nil {
			t.Fatal("suggest", id, err)
		}
		raw, _ := json.Marshal(suggestions)
		out["suggest_intake_conflicts/"+id] = maskedJSON(raw)
	}
	return out
}

// T9: the grounded brief in every query mode, intake conflict suggestions, the use
// state and the plan check return the same bytes as before the change.
func TestIntegrationSearchChangeLeavesOtherToolsByteIdentical(t *testing.T) {
	got, err := json.MarshalIndent(buildOtherToolsScenario(t), "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if path := os.Getenv("AHE_I40_WRITE_GOLDEN"); path != "" {
		if err := os.WriteFile(path, append(got, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("golden written (%d bytes); run this only on the pre-change source", len(got))
		return
	}
	want, err := os.ReadFile(filepath.FromSlash(identifierGoldenFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.TrimSpace(want), bytes.TrimSpace(got)) {
		at := 0
		for at < len(want) && at < len(got) && want[at] == got[at] {
			at++
		}
		from := max(at-80, 0)
		t.Fatalf("output differs from the pre-change golden at byte %d:\nwant …%s…\ngot  …%s…", at, want[from:min(at+120, len(want))], got[from:min(at+120, len(got))])
	}
}
