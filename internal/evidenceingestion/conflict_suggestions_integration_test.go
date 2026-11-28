//go:build integration

package evidenceingestion

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/dbrole"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestIntegrationConflictSuggestionsReadOnlyAndBounded(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	_, current := prepareIntegrationClosurePair(t, ctx, pool, "suggestions")
	record, err := GetCanonicalEvidenceByID(ctx, pool, current.CanonicalRef)
	if err != nil {
		t.Fatal(err)
	}
	input := ConflictSuggestionRequest{ProposalOccurrenceID: record.OriginProposalOccurrenceID, ScanLimit: 1000, Limit: 100}
	before, err := ReadEvidenceUseProjection(ctx, pool, []string{current.CanonicalRef})
	if err != nil {
		t.Fatal(err)
	}
	reader := externalRecordRolePool(t, ctx, pool, dbrole.ProfileIntake)
	result, err := SuggestIntakeConflicts(ctx, reader, input)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Suggestions) != 1 || result.Coverage.ScanTruncated || !result.Coverage.ObjectIdentityAvailable || !result.Coverage.RelationAnchorAvailable || result.Coverage.SlotBasis != "recorded_membership" {
		t.Fatal("missing bounded matching evidence", result)
	}
	kinds := map[string]bool{}
	for _, m := range result.Suggestions[0].Matches {
		kinds[m.Kind] = true
		if m.Edge != nil && (m.Edge.From != current.CanonicalRef || m.Edge.Relation != "supersedes" || len(m.Edge.Provenance) == 0) {
			t.Fatal("inferred or directionless edge")
		}
	}
	for _, kind := range []string{"same_external_object", "same_declared_slot", "existing_direct_relation", "lexical_overlap"} {
		if !kinds[kind] {
			t.Fatal("missing route", kind)
		}
	}
	after, err := ReadEvidenceUseProjection(ctx, pool, []string{current.CanonicalRef})
	if err != nil || !reflect.DeepEqual(before.Snapshot, after.Snapshot) {
		t.Fatal("suggestions changed governance or graph", err)
	}
	pending := createSupersessionExternalProposal(t, ctx, pool, "suggestions-pending", "r3", "Policy value is v3.")
	basis := supersessionIntegrationBasis()
	input = ConflictSuggestionRequest{ProposalOccurrenceID: pending.ProposalOccurrenceID, Basis: &basis, ScanLimit: 1000, Limit: 100}
	result, err = SuggestIntakeConflicts(ctx, reader, input)
	if err != nil || len(result.Suggestions) != 2 || result.Coverage.RelationAnchorAvailable || result.Coverage.SlotBasis != "caller_declared_hint" {
		t.Fatal("pending slot hint", err, result.Coverage)
	}
	for _, c := range result.Suggestions {
		for _, m := range c.Matches {
			if m.Edge != nil {
				t.Fatal("invented edge for pending proposal")
			}
		}
	}
	input.Limit = 1
	result, err = SuggestIntakeConflicts(ctx, reader, input)
	if err != nil || !result.Coverage.ResultsTruncated || result.Coverage.MatchedClaims != 2 {
		t.Fatal("return truncation hidden", err)
	}
	input.ScanLimit = 1
	result, err = SuggestIntakeConflicts(ctx, reader, input)
	if err != nil || !result.Coverage.ScanTruncated || result.Coverage.ScannedClaims != 1 {
		t.Fatal("scan truncation hidden", err)
	}
	// An unrelated source cannot be pulled in by a caller-supplied foreign slot.
	bad := basis
	bad.ObjectID = "other"
	input.Basis = &bad
	if _, err = SuggestIntakeConflicts(ctx, reader, input); err == nil {
		t.Fatal("foreign slot hint accepted")
	}
	empty, err := IngestManualText(ctx, pool, ManualTextInput{SourceID: "unrelated", SourceVersion: "1", Raw: []byte("Zebra quantum."), RequestID: "unrelated"}, FrozenExtractorOutput{Proposals: []ExtractorProposalOutput{{ProposalLocalID: "claim", StatementText: "Zebra quantum.", EvidenceRefs: []string{"span:S1"}}}})
	if err != nil {
		t.Fatal(err)
	}
	result, err = SuggestIntakeConflicts(ctx, reader, ConflictSuggestionRequest{ProposalOccurrenceID: empty.ProposalOccurrenceID})
	if err != nil || len(result.Suggestions) != 0 || len(result.Limitations) == 0 || result.Coverage.ObjectIdentityAvailable {
		t.Fatal("empty scope represented as global clearance", err)
	}
	// Partial visibility must fail, not silently masquerade as a clean search.
	if _, err = pool.Exec(ctx, `ALTER TABLE canonical_graph_nodes ENABLE ROW LEVEL SECURITY`); err != nil {
		t.Fatal(err)
	}
	if _, err = SuggestIntakeConflicts(ctx, reader, ConflictSuggestionRequest{ProposalOccurrenceID: empty.ProposalOccurrenceID}); err == nil {
		t.Fatal("inaccessible candidates silently omitted")
	}
}

// The lexical route must select every claim the Go matcher would accept, so
// the SQL tokenizer has to produce the same terms as conflictTerms.
func TestIntegrationConflictTermsMatchSQL(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	texts := []string{
		"Claim CLAIM withdrawal 停止使用 證據",
		"API密碼至少12字元，不得少於8",
		"password-min_length: 12; MUST NOT rotate (v1.2.3) e-mail",
		"x y z ab a1 9",
		"日本語のテキストです カタカナ",
		"한국어 문장입니다",
		"combining e\u0301 and Ⅻ roman and ١٢٣ digits",
		"emoji 🙂 between words",
	}
	texts = append(texts, "Café ÜBER naïve", "Ελληνικά ΚΕΙΜΕΝΟ", "Ｆｕｌｌ ｗｉｄｔｈ ＡＢＣ　１２３", "İSTANBUL ǅemal ẞtraße")
	query := `SELECT DISTINCT c.term FROM (SELECT jsonb_build_object('claim', $1::text) AS payload) n
		CROSS JOIN LATERAL (` + conflictClaimTermsSQL + `) c WHERE $2::text[] IS NOT NULL AND $4::integer IS NOT NULL ORDER BY 1`
	for _, text := range texts {
		want, cut := conflictTerms(text)
		if cut {
			t.Fatalf("parity text exceeds the term cap: %q", text)
		}
		from, to := conflictCaseMapping(want)
		rows, err := pool.Query(ctx, query, text, []string{}, multisurfaceHanPattern(), 0, conflictWordSeparatorPattern(), from, to)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for rows.Next() {
			var term string
			if err := rows.Scan(&term); err != nil {
				t.Fatal(err)
			}
			got[term] = true
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("terms differ for %q:\n go  %v\n sql %v", text, want, got)
		}
	}
}

// Candidates come from match routes, not canonical-ID position: with a scan
// limit of one, unrelated claims cannot crowd out the closest lexical match.
func TestIntegrationConflictCandidatesSelectedByRoute(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	ingest := func(id, statement string) string {
		t.Helper()
		result, err := IngestManualText(ctx, pool, ManualTextInput{SourceID: id, SourceVersion: "1", Raw: []byte(statement), RequestID: id},
			FrozenExtractorOutput{Proposals: []ExtractorProposalOutput{{ProposalLocalID: "claim", StatementText: statement, EvidenceRefs: []string{"span:S1"}}}})
		if err != nil {
			t.Fatal(err)
		}
		return result.ProposalOccurrenceID
	}
	admit := func(id, statement string) string {
		t.Helper()
		admitted, err := AdmitPendingProposal(ctx, pool, AdmissionInput{ProposalOccurrenceID: ingest(id, statement)})
		if err != nil {
			t.Fatal(err)
		}
		return admitted.CanonicalRef
	}
	for i := range 5 {
		admit(fmt.Sprintf("filler-%d", i), fmt.Sprintf("Unrelated filler %d mentions zebras.", i))
	}
	closest := admit("closest", "Passwords must contain at least twelve characters.")
	admit("weaker", "Passwords must rotate.")
	admit("single", "Passwords expire yearly.")
	han := admit("han", "密碼長度至少十二字元。")
	admit("han-filler", "斑馬在草原上奔跑。")

	reader := externalRecordRolePool(t, ctx, pool, dbrole.ProfileIntake)
	probe := ingest("probe", "Passwords must contain at least eight characters.")
	result, err := SuggestIntakeConflicts(ctx, reader, ConflictSuggestionRequest{ProposalOccurrenceID: probe, ScanLimit: 1, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	c := result.Coverage
	if result.Contract != ConflictSuggestionsV2 || c.SelectionMethod != ConflictSelectionRoutedV1 || c.LexicalSelected != 1 || !c.LexicalTruncated || !c.ScanTruncated || c.ScannedClaims != 1 {
		t.Fatalf("route coverage: %+v", c)
	}
	if len(result.Suggestions) != 1 || result.Suggestions[0].CanonicalID != closest {
		t.Fatalf("closest lexical match not selected: %+v", result.Suggestions)
	}

	result, err = SuggestIntakeConflicts(ctx, reader, ConflictSuggestionRequest{ProposalOccurrenceID: ingest("han-probe", "密碼至少八個字元。"), ScanLimit: 1, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Suggestions) != 1 || result.Suggestions[0].CanonicalID != han || result.Coverage.LexicalTruncated {
		t.Fatalf("Han lexical route: %+v %+v", result.Suggestions, result.Coverage)
	}
}

func admitConflictTestClaim(t *testing.T, ctx context.Context, pool *pgxpool.Pool, id, statement string) string {
	t.Helper()
	got, err := IngestManualText(ctx, pool, ManualTextInput{SourceID: id, SourceVersion: "1", Raw: []byte(statement), RequestID: id},
		FrozenExtractorOutput{Proposals: []ExtractorProposalOutput{{ProposalLocalID: "claim", StatementText: statement, EvidenceRefs: []string{"span:S1"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(id, "probe") {
		return got.ProposalOccurrenceID
	}
	admitted, err := AdmitPendingProposal(ctx, pool, AdmissionInput{ProposalOccurrenceID: got.ProposalOccurrenceID})
	if err != nil {
		t.Fatal(err)
	}
	return admitted.CanonicalRef
}

func suggestionIDs(result ConflictSuggestionResult) []string {
	ids := []string{}
	for _, s := range result.Suggestions {
		ids = append(ids, s.CanonicalID)
	}
	slices.Sort(ids)
	return ids
}

// A truncated lexical route keeps the claims sharing the most terms, then the
// lowest canonical IDs among equal counts. Canonical IDs are content hashes;
// the fixture text puts the best match above a tie by ID so that ID order alone
// cannot pass.
func TestIntegrationConflictLexicalTruncationOrder(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	best := admitConflictTestClaim(t, ctx, pool, "best-0", "Alpha beta gamma delta 0.")
	tieA := admitConflictTestClaim(t, ctx, pool, "tie-a", "Alpha beta epsilon.")
	tieB := admitConflictTestClaim(t, ctx, pool, "tie-b", "Alpha beta zeta.")
	if best < min(tieA, tieB) {
		t.Fatal("fixture no longer separates shared-term order from ID order")
	}
	probe := admitConflictTestClaim(t, ctx, pool, "probe", "Alpha beta gamma eta.")
	for limit, want := range map[int][]string{1: {best}, 2: {best, min(tieA, tieB)}} {
		result, err := SuggestIntakeConflicts(ctx, pool, ConflictSuggestionRequest{ProposalOccurrenceID: probe, ScanLimit: limit, Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(want)
		c := result.Coverage
		if !slices.Equal(suggestionIDs(result), want) || c.LexicalSelected != limit || !c.LexicalTruncated || !c.ScanTruncated {
			t.Fatalf("scan_limit %d: got %v want %v coverage %+v", limit, suggestionIDs(result), want, c)
		}
	}
}

// Same-object and same-slot routes truncate by canonical ID and report it.
func TestIntegrationConflictObjectAndSlotTruncation(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	prepareIntegrationClosurePair(t, ctx, pool, "route-trunc")
	pending := createSupersessionExternalProposal(t, ctx, pool, "route-trunc-v3", "r3", "Policy value is v3.")
	basis := supersessionIntegrationBasis()
	full, err := SuggestIntakeConflicts(ctx, pool, ConflictSuggestionRequest{ProposalOccurrenceID: pending.ProposalOccurrenceID, Basis: &basis, ScanLimit: 1000, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if full.Coverage.ObjectSelected != 2 || full.Coverage.SlotSelected != 2 || full.Coverage.ScanTruncated {
		t.Fatalf("fixture needs two same-object, same-slot claims: %+v", full.Coverage)
	}
	lowest := suggestionIDs(full)[0]
	result, err := SuggestIntakeConflicts(ctx, pool, ConflictSuggestionRequest{ProposalOccurrenceID: pending.ProposalOccurrenceID, Basis: &basis, ScanLimit: 1, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	c := result.Coverage
	if c.ObjectSelected != 1 || !c.ObjectTruncated || c.SlotSelected != 1 || !c.SlotTruncated || !c.ScanTruncated {
		t.Fatalf("route truncation hidden: %+v", c)
	}
	if got := suggestionIDs(result); len(got) != 1 || got[0] != lowest {
		t.Fatalf("kept %v, want lowest ID %s", got, lowest)
	}
}

// lexical_candidates_truncated counts route-selected claims whose vocabulary
// exceeded 256 terms. A claim sharing terms only beyond the cap is selected by
// the uncapped SQL route but, as before, not matched by the capped Go matcher.
func TestIntegrationConflictLexicalTermCap(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	filler := func(prefix string) string {
		words := make([]string, 300)
		for i := range words {
			words[i] = fmt.Sprintf("%s%04d", prefix, i)
		}
		return strings.Join(words, " ")
	}
	sharedFirst := admitConflictTestClaim(t, ctx, pool, "shared-first", "Alpha beta "+filler("w"))
	admitConflictTestClaim(t, ctx, pool, "shared-late", filler("x")+" alpha beta")
	admitConflictTestClaim(t, ctx, pool, "unrelated-long", filler("y"))
	probe := admitConflictTestClaim(t, ctx, pool, "probe", "Alpha beta gamma.")
	result, err := SuggestIntakeConflicts(ctx, pool, ConflictSuggestionRequest{ProposalOccurrenceID: probe, ScanLimit: 1000, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	c := result.Coverage
	if got := suggestionIDs(result); len(got) != 1 || got[0] != sharedFirst {
		t.Fatalf("suggestions %v", got)
	}
	if c.LexicalSelected != 2 || c.LexicalCandidatesTruncated != 2 || c.ScannedClaims != 2 {
		t.Fatalf("term-cap coverage: %+v", c)
	}
}

// Two pending proposals reviewed from one batch must see each other. Pending
// candidates stay out of admitted suggestions, and decided proposals stay out
// of pending_suggestions.
func TestIntegrationConflictPendingSuggestions(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	ingest := func(id, statement string) string {
		t.Helper()
		result, err := IngestManualText(ctx, pool, ManualTextInput{SourceID: id, SourceVersion: "1", Raw: []byte(statement), RequestID: id},
			FrozenExtractorOutput{Proposals: []ExtractorProposalOutput{{ProposalLocalID: "claim", StatementText: statement, EvidenceRefs: []string{"span:S1"}}}})
		if err != nil {
			t.Fatal(err)
		}
		return result.ProposalOccurrenceID
	}
	admitted := admitConflictTestClaim(t, ctx, pool, "admitted", "Refunds must be completed within 30 days.")
	other := ingest("pending-other", "Refunds must not be completed within 30 days.")
	weaker := ingest("pending-weaker", "Refunds must be issued.")
	paid := ingest("pending-paid-9", "Refunds must be paid.")
	// Occurrence IDs are hashes; the best match must sit between the others so
	// that ID order in either direction cannot pass the truncation check.
	if other == min(other, weaker, paid) || other == max(other, weaker, paid) {
		t.Fatal("fixture no longer separates shared-term order from ID order")
	}
	rejected := ingest("rejected", "Refunds must be completed within 7 days.")
	if _, err := RecordPendingProposalDisposition(ctx, pool, ProposalDispositionInput{ProposalOccurrenceID: rejected, Outcome: "rejected", DecisionBy: "integration-test", DecisionReason: "fixture"}); err != nil {
		t.Fatal(err)
	}
	ingest("pending-unrelated", "Zebra quantum.")
	probe := ingest("probe", "Refunds must be completed within 14 days.")

	reader := externalRecordRolePool(t, ctx, pool, dbrole.ProfileIntake)
	result, err := SuggestIntakeConflicts(ctx, reader, ConflictSuggestionRequest{ProposalOccurrenceID: probe})
	if err != nil {
		t.Fatal(err)
	}
	if got := suggestionIDs(result); !slices.Equal(got, []string{admitted}) {
		t.Fatalf("admitted suggestions %v", got)
	}
	got := []string{}
	for _, s := range result.PendingSuggestions {
		got = append(got, s.ProposalOccurrenceID)
		if s.SourceSnapshotID == "" || len(s.Matches) != 1 || s.Matches[0].Kind != "lexical_overlap" {
			t.Fatalf("pending candidate %+v", s)
		}
	}
	if want := []string{other, min(weaker, paid), max(weaker, paid)}; !slices.Equal(got, want) {
		t.Fatalf("pending suggestions %v, want %v", got, want)
	}
	pc := result.PendingCoverage
	if pc.SelectionMethod != ConflictSelectionRoutedV1 || pc.ScanLimit != 1000 || pc.LexicalSelected != 3 || pc.ScannedProposals != 3 || pc.MatchedProposals != 3 || pc.ReturnedProposals != 3 || pc.ScanTruncated || pc.ResultsTruncated || pc.ObjectSelected != 0 {
		t.Fatalf("pending coverage %+v", pc)
	}

	result, err = SuggestIntakeConflicts(ctx, reader, ConflictSuggestionRequest{ProposalOccurrenceID: probe, ScanLimit: 1, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	pc = result.PendingCoverage
	if len(result.PendingSuggestions) != 1 || result.PendingSuggestions[0].ProposalOccurrenceID != other || pc.LexicalSelected != 1 || !pc.LexicalTruncated || !pc.ScanTruncated || pc.MatchedProposals != 1 || pc.ResultsTruncated {
		t.Fatalf("pending scan truncation %+v %+v", result.PendingSuggestions, pc)
	}
	result, err = SuggestIntakeConflicts(ctx, reader, ConflictSuggestionRequest{ProposalOccurrenceID: probe, Limit: 1})
	if err != nil || len(result.PendingSuggestions) != 1 || !result.PendingCoverage.ResultsTruncated || result.PendingCoverage.MatchedProposals != 3 {
		t.Fatalf("pending return truncation %v %+v", err, result.PendingCoverage)
	}
}

// Pending proposals from the same external object match without shared terms.
func TestIntegrationConflictPendingSameObject(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	first := createSupersessionExternalProposal(t, ctx, pool, "pending-object-a", "r1", "Policy value is v1.")
	second := createSupersessionExternalProposal(t, ctx, pool, "pending-object-b", "r2", "Zebra quantum.")
	result, err := SuggestIntakeConflicts(ctx, pool, ConflictSuggestionRequest{ProposalOccurrenceID: second.ProposalOccurrenceID})
	if err != nil {
		t.Fatal(err)
	}
	pc := result.PendingCoverage
	if len(result.Suggestions) != 0 || len(result.PendingSuggestions) != 1 || pc.ObjectSelected != 1 || pc.LexicalSelected != 0 {
		t.Fatalf("pending object route %+v %+v", result.PendingSuggestions, pc)
	}
	c := result.PendingSuggestions[0]
	if c.ProposalOccurrenceID != first.ProposalOccurrenceID || len(c.Matches) != 1 || c.Matches[0].Kind != "same_external_object" {
		t.Fatalf("pending object candidate %+v", c)
	}
}

// One shared three-character word or shared hiragana endings no longer meet
// the two-term threshold; two separate shared words still do.
func TestIntegrationConflictStructuralTermCount(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	oneWord := admitConflictTestClaim(t, ctx, pool, "one-word", "寄送提款卡給對方。")
	twoWords := admitConflictTestClaim(t, ctx, pool, "two-words", "提款卡和存摺不要寄出。")
	endings := admitConflictTestClaim(t, ctx, pool, "endings", "書類を提出してください。")
	probe := admitConflictTestClaim(t, ctx, pool, "probe", "提款卡和存摺遺失時要掛失。")
	result, err := SuggestIntakeConflicts(ctx, pool, ConflictSuggestionRequest{ProposalOccurrenceID: probe})
	if err != nil {
		t.Fatal(err)
	}
	if got := suggestionIDs(result); !slices.Equal(got, []string{twoWords}) {
		t.Fatalf("suggestions %v, want only %s (not %s)", got, twoWords, oneWord)
	}
	m := result.Suggestions[0].Matches[0]
	// Shared: 提款, 款卡, 卡和, 和存, 存摺; counted: 提款, 卡和, 存摺.
	if m.Kind != "lexical_overlap" || len(m.SharedTerms) != 5 || m.CountedTerms != 3 || result.Coverage.LexicalCountRule != ConflictLexicalCountStructuralV1 {
		t.Fatalf("match %+v coverage %+v", m, result.Coverage)
	}

	jp := admitConflictTestClaim(t, ctx, pool, "probe-jp", "申請を確認してください。")
	result, err = SuggestIntakeConflicts(ctx, pool, ConflictSuggestionRequest{ProposalOccurrenceID: jp})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(suggestionIDs(result), endings) {
		t.Fatalf("hiragana endings counted: %+v", result.Suggestions)
	}
	pending := result.PendingCoverage
	if pending.LexicalCountRule != ConflictLexicalCountStructuralV1 {
		t.Fatalf("pending coverage %+v", pending)
	}
}
