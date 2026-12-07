//go:build integration

package evidenceingestion

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// identifierFixture is the lab phase 0 corpus (42 synthetic sentences, 36 queries). Its
// exact_ids and rule_ids come from the phase 0 SQL reference, not from product code.
type identifierFixture struct {
	Sentences []struct {
		ID, Kind, Text string
	} `json:"sentences"`
	Queries []struct {
		QID      string   `json:"qid"`
		Query    string   `json:"query"`
		Intended []string `json:"intended"`
		ExactIDs []string `json:"exact_ids"`
		RuleIDs  []string `json:"rule_ids"`
	} `json:"queries"`
}

func loadIdentifierFixture(t *testing.T) identifierFixture {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "identifier_subword_phase0.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture identifierFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture
}

// seedIdentifierSentences stores each sentence as one pending proposal of a new source and
// returns the snapshot ID. ProposalLocalID is the map key.
func seedIdentifierSentences(t *testing.T, ctx context.Context, pool *pgxpool.Pool, name string, sentences map[string]string) string {
	t.Helper()
	source, err := CaptureManualSource(ctx, pool, ManualTextInput{SourceID: "ident-" + name, SourceVersion: "v1", Raw: []byte("Synthetic identifier fixture line.\n"), RequestID: "ident-capture-" + name})
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(sentences))
	for id := range sentences {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	proposals := make([]ExtractorProposalOutput, 0, len(ids))
	for _, id := range ids {
		proposals = append(proposals, ExtractorProposalOutput{ProposalLocalID: id, StatementText: sentences[id], EvidenceRefs: []string{"span:S1"}})
	}
	if _, err := SubmitExtractorOutput(ctx, pool, ExtractorOutputInput{
		RequestID: "ident-extract-" + name, SourceSnapshotID: source.SourceSnapshotID, ExtractionViewID: source.ExtractionViewID,
		ExtractorDefinition: ExtractorDefinitionInput{Name: "synthetic-identifier-fixture", Version: "v1"},
		Output:              FrozenExtractorOutput{Proposals: proposals},
	}); err != nil {
		t.Fatal(err)
	}
	return source.SourceSnapshotID
}

func identifierSearch(t *testing.T, ctx context.Context, pool *pgxpool.Pool, query string, filter ProposalListInput) ProposalSearchQueryResult {
	t.Helper()
	if filter.AdmissionOutcome == "" {
		filter.AdmissionOutcome = "pending"
	}
	result, err := SearchProposalRecordsPage(ctx, pool, ProposalSearchInput{Query: query, ProposalListInput: filter})
	if err != nil {
		t.Fatalf("search %q: %v", query, err)
	}
	return result
}

func matchLocalIDs(matches []ProposalSearchResult) []string {
	ids := []string{}
	for _, m := range matches {
		ids = append(ids, m.Record.ProposalLocalID)
	}
	return ids
}

func candidateLocalIDs(c IdentifierSubwordCandidates) []string {
	ids := []string{}
	for _, m := range c.Candidates {
		ids = append(ids, m.Record.ProposalLocalID)
	}
	return ids
}

func sortedCopy(in []string) []string {
	out := append([]string{}, in...)
	slices.Sort(out)
	return out
}

func subwordAttempt(t *testing.T, execution EvidenceQueryExecution) EvidenceQueryAttempt {
	t.Helper()
	for _, a := range execution.Attempts {
		if a.Strategy == EvidenceQueryStrategyIdentifierSubword {
			return a
		}
	}
	t.Fatalf("no %s attempt in %+v", EvidenceQueryStrategyIdentifierSubword, execution.Attempts)
	return EvidenceQueryAttempt{}
}

// T1: when exact search has hits, matches, count, order, truncation and completion are those of the unchanged exact query.
func TestIntegrationIdentifierSubwordKeepsExactResult(t *testing.T) {
	ctx, pool := integrationPool(t)
	fixture := loadIdentifierFixture(t)
	sentences := map[string]string{}
	for _, s := range fixture.Sentences {
		sentences[s.ID] = s.Text
	}
	snapshot := seedIdentifierSentences(t, ctx, pool, "t1", sentences)
	for _, query := range []string{"BbbCcc", "getAaaBbbCcc", "Server", "SIZE"} {
		for _, limit := range []int{1, 2, 100} {
			filter := ProposalListInput{SourceSnapshotID: snapshot, AdmissionOutcome: "pending", LifecycleScope: ProposalLifecycleScopeAll, Limit: limit}
			input := ProposalSearchInput{Query: query, ProposalListInput: normalizeProposalListInput(filter)}
			want, err := queryProposalSearchResults(ctx, pgxDB{pool: pool}, input, limit+1)
			if err != nil {
				t.Fatal(err)
			}
			got := identifierSearch(t, ctx, pool, query, filter)
			wantTruncated := len(want) > limit
			if wantTruncated {
				want = want[:limit]
			}
			if !reflect.DeepEqual(matchLocalIDs(got.Matches), matchLocalIDs(want)) || len(got.Matches) == 0 {
				t.Fatalf("%q limit %d: matches %v, want %v", query, limit, matchLocalIDs(got.Matches), matchLocalIDs(want))
			}
			for i := range want {
				if got.Matches[i].Rank != want[i].Rank {
					t.Fatalf("%q limit %d: rank[%d] = %v, want %v", query, limit, i, got.Matches[i].Rank, want[i].Rank)
				}
			}
			e := got.Execution
			if e.CompletionReason != EvidenceQueryCompletionExactCandidates || e.CandidateCount != len(want) || e.Truncated != wantTruncated || e.SearchCompleteWithinSurface == wantTruncated {
				t.Fatalf("%q limit %d: exact execution fields changed: %+v", query, limit, e)
			}
			if e.Attempts[0].Strategy != EvidenceQueryStrategyExactSimple || len(e.Attempts) != 2 || e.QueryCount != 2 {
				t.Fatalf("%q limit %d: attempts = %+v", query, limit, e.Attempts)
			}
		}
	}
}

// T2: exact 0, query AaaBbbCcc.
func TestIntegrationIdentifierSubwordFindsCamelCaseSentence(t *testing.T) {
	ctx, pool := integrationPool(t)
	seedIdentifierSentences(t, ctx, pool, "t2", map[string]string{
		"t01": "The handler getAaaBbbCcc returns the cached value.",
		"d04": "The helper getCccBbbAaa is unrelated.",
	})
	got := identifierSearch(t, ctx, pool, "AaaBbbCcc", ProposalListInput{Limit: 20})
	if len(got.Matches) != 0 || got.Execution.CandidateCount != 0 {
		t.Fatalf("matches = %v, execution %+v", matchLocalIDs(got.Matches), got.Execution)
	}
	if ids := candidateLocalIDs(got.IdentifierCandidates); !reflect.DeepEqual(ids, []string{"t01"}) {
		t.Fatalf("candidates = %v, want [t01]", ids)
	}
	e := got.Execution
	if e.CompletionReason != EvidenceQueryCompletionIdentifierSubwordCandidates || e.GlobalAbsenceInferenceAllowed || e.QueryCount != 2 || len(e.Attempts) != 2 {
		t.Fatalf("execution = %+v", e)
	}
	a := subwordAttempt(t, e)
	if a.TextSearchConfiguration != "simple" || a.CandidateCount != 1 || a.Truncated || a.SkippedReason != "" ||
		a.CompiledQuery != "'aaa' <-> 'bbb' <-> 'ccc'" || !reflect.DeepEqual(a.NormalizedQueryTerms, []string{"aaa", "bbb", "ccc"}) {
		t.Fatalf("subword attempt = %+v", a)
	}
	c := got.IdentifierCandidates.Candidates[0]
	if !reflect.DeepEqual(c.SubwordPhrases, [][]string{{"aaa", "bbb", "ccc"}}) || c.Record.StatementText != "The handler getAaaBbbCcc returns the cached value." {
		t.Fatalf("candidate = %+v", c)
	}
	if got.IdentifierCandidates.Limit != 20 || got.IdentifierCandidates.Truncated || !strings.Contains(got.IdentifierCandidates.Limitation, "not exact matches") {
		t.Fatalf("candidate set = %+v", got.IdentifierCandidates)
	}
}

// T2b: exact has hits, none is the target; the target is a candidate and exact hits are not.
// T2c: exact truncated by limit; truncated exact hits are not candidates either.
func TestIntegrationIdentifierSubwordExcludesAllExactMatches(t *testing.T) {
	ctx, pool := integrationPool(t)
	seedIdentifierSentences(t, ctx, pool, "t2b", map[string]string{
		"t01": "The handler getAaaBbbCcc returns the cached value.",
		"d06": "The BbbCcc type is unused.",
		"d07": "Another BbbCcc is present.",
	})
	got := identifierSearch(t, ctx, pool, "BbbCcc", ProposalListInput{Limit: 20})
	if ids := sortedCopy(matchLocalIDs(got.Matches)); !reflect.DeepEqual(ids, []string{"d06", "d07"}) {
		t.Fatalf("exact matches = %v", ids)
	}
	if ids := candidateLocalIDs(got.IdentifierCandidates); !reflect.DeepEqual(ids, []string{"t01"}) {
		t.Fatalf("candidates = %v, want [t01]", ids)
	}
	if got.Execution.CompletionReason != EvidenceQueryCompletionExactCandidates {
		t.Fatalf("completion reason = %q", got.Execution.CompletionReason)
	}
	limited := identifierSearch(t, ctx, pool, "BbbCcc", ProposalListInput{Limit: 1})
	if len(limited.Matches) != 1 || !limited.Execution.Truncated {
		t.Fatalf("limited matches = %v truncated %v", matchLocalIDs(limited.Matches), limited.Execution.Truncated)
	}
	if ids := candidateLocalIDs(limited.IdentifierCandidates); !reflect.DeepEqual(ids, []string{"t01"}) {
		t.Fatalf("with exact truncated by limit candidates = %v, want [t01] (the cut exact hit must not appear)", ids)
	}
}

// T2d: Han text directly attached to an identifier.
func TestIntegrationIdentifierSubwordFindsIdentifierInsideHanText(t *testing.T) {
	ctx, pool := integrationPool(t)
	seedIdentifierSentences(t, ctx, pool, "t2d", map[string]string{"t15": "請呼叫getAaaBbbCcc函式來取得資料。"})
	got := identifierSearch(t, ctx, pool, "getAaaBbbCcc", ProposalListInput{Limit: 20})
	if len(got.Matches) != 0 {
		t.Fatalf("exact matches = %v", matchLocalIDs(got.Matches))
	}
	if ids := candidateLocalIDs(got.IdentifierCandidates); !reflect.DeepEqual(ids, []string{"t15"}) {
		t.Fatalf("candidates = %v, want [t15]", ids)
	}
}

// T3: subwords that are not adjacent, or in another order, are not matched.
func TestIntegrationIdentifierSubwordRequiresAdjacentOrderedSubwords(t *testing.T) {
	ctx, pool := integrationPool(t)
	seedIdentifierSentences(t, ctx, pool, "t3", map[string]string{
		"t01": "The handler getAaaBbbCcc returns the cached value.",
		"d01": "Handlers getAaaX and setBbbY and finally Ccc are listed.",
		"d04": "The helper getCccBbbAaa is unrelated.",
	})
	got := identifierSearch(t, ctx, pool, "AaaBbbCcc", ProposalListInput{Limit: 20})
	if ids := candidateLocalIDs(got.IdentifierCandidates); !reflect.DeepEqual(ids, []string{"t01"}) {
		t.Fatalf("candidates = %v, want only t01", ids)
	}
}

// T4: the 42 sentences and 36 queries of phase 0: candidates = rule ids minus exact ids.
func TestIntegrationIdentifierSubwordPhase0Questions(t *testing.T) {
	ctx, pool := integrationPool(t)
	fixture := loadIdentifierFixture(t)
	sentences := map[string]string{}
	for _, s := range fixture.Sentences {
		sentences[s.ID] = s.Text
	}
	snapshot := seedIdentifierSentences(t, ctx, pool, "t4", sentences)
	for _, q := range fixture.Queries {
		got := identifierSearch(t, ctx, pool, q.Query, ProposalListInput{SourceSnapshotID: snapshot, LifecycleScope: ProposalLifecycleScopeAll, Limit: 100})
		wantExact := sortedCopy(q.ExactIDs)
		if ids := sortedCopy(matchLocalIDs(got.Matches)); !reflect.DeepEqual(ids, wantExact) {
			t.Errorf("%s %q: exact = %v, want %v", q.QID, q.Query, ids, wantExact)
		}
		wantCandidates := []string{}
		for _, id := range q.RuleIDs {
			if !slices.Contains(q.ExactIDs, id) {
				wantCandidates = append(wantCandidates, id)
			}
		}
		slices.Sort(wantCandidates)
		if ids := sortedCopy(candidateLocalIDs(got.IdentifierCandidates)); !reflect.DeepEqual(ids, wantCandidates) {
			t.Errorf("%s %q: candidates = %v, want %v", q.QID, q.Query, ids, wantCandidates)
		}
	}
}

// T5: nothing from either route.
func TestIntegrationIdentifierSubwordBothRoutesEmpty(t *testing.T) {
	ctx, pool := integrationPool(t)
	seedIdentifierSentences(t, ctx, pool, "t5", map[string]string{"t01": "The handler getAaaBbbCcc returns the cached value."})
	got := identifierSearch(t, ctx, pool, "ZzzQqq", ProposalListInput{Limit: 20})
	e := got.Execution
	if len(got.Matches) != 0 || len(got.IdentifierCandidates.Candidates) != 0 || e.CompletionReason != EvidenceQueryCompletionBoundedNoMatch || len(e.Attempts) != 2 || e.QueryCount != 2 {
		t.Fatalf("result = %+v", got)
	}
	if a := subwordAttempt(t, e); a.CandidateCount != 0 || a.SkippedReason != "" {
		t.Fatalf("subword attempt = %+v", a)
	}
}

// T6: a query without any ASCII subword skips the route and says why.
func TestIntegrationIdentifierSubwordSkipsQueryWithoutSubwords(t *testing.T) {
	ctx, pool := integrationPool(t)
	seedIdentifierSentences(t, ctx, pool, "t6", map[string]string{"t15": "請呼叫getAaaBbbCcc函式來取得資料。"})
	got := identifierSearch(t, ctx, pool, "函式", ProposalListInput{Limit: 20})
	e := got.Execution
	a := subwordAttempt(t, e)
	if a.SkippedReason != IdentifierSubwordSkipNoSubwords || a.CandidateCount != 0 || a.CompiledQuery != "" || len(a.NormalizedQueryTerms) != 0 {
		t.Fatalf("subword attempt = %+v", a)
	}
	if len(got.IdentifierCandidates.Candidates) != 0 || e.CompletionReason != EvidenceQueryCompletionBoundedNoMatch || len(e.Attempts) != 2 {
		t.Fatalf("result = %+v", got)
	}
}

// T7: filters, lifecycle scope and limit apply to candidates; the limit marks truncation.
func TestIntegrationIdentifierSubwordAppliesFiltersAndLimit(t *testing.T) {
	ctx, pool := integrationPool(t)
	snapA := seedIdentifierSentences(t, ctx, pool, "t7a", map[string]string{
		"a1": "First getFooBar call.", "a2": "Second getFooBar call.", "a3": "Third getFooBar call.",
	})
	seedIdentifierSentences(t, ctx, pool, "t7b", map[string]string{"b1": "Other getFooBar call."})

	all := identifierSearch(t, ctx, pool, "FooBar", ProposalListInput{Limit: 100})
	if ids := sortedCopy(candidateLocalIDs(all.IdentifierCandidates)); !reflect.DeepEqual(ids, []string{"a1", "a2", "a3", "b1"}) {
		t.Fatalf("unfiltered candidates = %v", ids)
	}
	scoped := identifierSearch(t, ctx, pool, "FooBar", ProposalListInput{SourceSnapshotID: snapA, Limit: 100})
	if ids := sortedCopy(candidateLocalIDs(scoped.IdentifierCandidates)); !reflect.DeepEqual(ids, []string{"a1", "a2", "a3"}) {
		t.Fatalf("source-snapshot-filtered candidates = %v", ids)
	}
	if bySource := identifierSearch(t, ctx, pool, "FooBar", ProposalListInput{SourceID: "ident-t7b", Limit: 100}); !reflect.DeepEqual(candidateLocalIDs(bySource.IdentifierCandidates), []string{"b1"}) {
		t.Fatalf("source-id-filtered candidates = %v", candidateLocalIDs(bySource.IdentifierCandidates))
	}
	// Pending source proposals are hidden by the not_pending admission filter, for candidates too.
	defaultFilter, err := SearchProposalRecordsPage(ctx, pool, ProposalSearchInput{Query: "FooBar", ProposalListInput: ProposalListInput{AdmissionOutcome: "not_pending", Limit: 100}})
	if err != nil || len(defaultFilter.IdentifierCandidates.Candidates) != 0 {
		t.Fatalf("not_pending admission filter: %v %+v", err, defaultFilter.IdentifierCandidates)
	}
	// Source proposals are never historical repository generations.
	if historical := identifierSearch(t, ctx, pool, "FooBar", ProposalListInput{LifecycleScope: ProposalLifecycleScopeHistorical, Limit: 100}); len(historical.IdentifierCandidates.Candidates) != 0 {
		t.Fatalf("historical scope candidates = %v", candidateLocalIDs(historical.IdentifierCandidates))
	}
	limited := identifierSearch(t, ctx, pool, "FooBar", ProposalListInput{SourceSnapshotID: snapA, Limit: 2})
	if len(limited.IdentifierCandidates.Candidates) != 2 || !limited.IdentifierCandidates.Truncated || limited.IdentifierCandidates.Limit != 2 {
		t.Fatalf("limited candidates = %+v", limited.IdentifierCandidates)
	}
	if a := subwordAttempt(t, limited.Execution); !a.Truncated || a.CandidateCount != 3 {
		t.Fatalf("limited attempt = %+v", a)
	}
	if limited.Execution.Truncated {
		t.Fatal("execution.Truncated describes the exact result and must stay false")
	}
}

// T8: searching never changes stored statement text.
func TestIntegrationIdentifierSubwordLeavesStatementTextUnchanged(t *testing.T) {
	ctx, pool := integrationPool(t)
	fixture := loadIdentifierFixture(t)
	sentences := map[string]string{}
	for _, s := range fixture.Sentences {
		sentences[s.ID] = s.Text
	}
	seedIdentifierSentences(t, ctx, pool, "t8", sentences)
	digest := func() string {
		rows, err := pool.Query(ctx, `SELECT proposal_occurrence_id, statement_text FROM proposal_occurrences ORDER BY proposal_occurrence_id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		h := sha256.New()
		for rows.Next() {
			var id, text string
			if err := rows.Scan(&id, &text); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(h, "%d:%s|%d:%s|", len(id), id, len(text), text)
		}
		return hex.EncodeToString(h.Sum(nil))
	}
	before := digest()
	for _, q := range fixture.Queries {
		identifierSearch(t, ctx, pool, q.Query, ProposalListInput{Limit: 100})
	}
	if after := digest(); after != before {
		t.Fatalf("statement_text changed by search: %s -> %s", before, after)
	}
}
