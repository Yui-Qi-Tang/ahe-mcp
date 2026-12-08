//go:build integration

package evidenceingestion

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/dbrole"
	"github.com/jackc/pgx/v5/pgxpool"
)

// listConflictRoute reads every page of a route and returns the pages.
func listConflictRoute(t *testing.T, ctx context.Context, pool *pgxpool.Pool, req ConflictCandidatePageRequest) []ConflictCandidatePage {
	t.Helper()
	pages := []ConflictCandidatePage{}
	for range 1000 {
		page, err := ListIntakeConflictCandidates(ctx, pool, req)
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, page)
		if page.Complete {
			if page.NextCursor != "" {
				t.Fatal("complete page has a next cursor")
			}
			return pages
		}
		req.Cursor = page.NextCursor
	}
	t.Fatal("route did not complete")
	return nil
}

// routeOrder returns every row of a lexical route in database order, using
// the unchanged route SQL of suggest_intake_conflicts without its 1000 cap.
func routeOrder(t *testing.T, ctx context.Context, pool *pgxpool.Pool, query, exclude, statement string, limit int) []string {
	t.Helper()
	terms, _ := conflictTerms(statement)
	sorted, from, to := conflictLexicalArgs(terms)
	rows, err := pool.Query(ctx, query, exclude, sorted, multisurfaceHanPattern(), limit, conflictWordSeparatorPattern(), from, to)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return ids
}

func passesLexicalRule(probe, candidate string) bool {
	terms, _ := conflictTerms(probe)
	_, ok, _ := conflictLexicalMatch(probe, terms, candidate)
	return ok
}

func admittedPageIDs(page ConflictCandidatePage) []string {
	ids := []string{}
	for _, c := range page.Items.([]ConflictSuggestion) {
		ids = append(ids, c.CanonicalID)
	}
	return ids
}

func pendingPageIDs(page ConflictCandidatePage) []string {
	ids := []string{}
	for _, c := range page.Items.([]PendingConflictSuggestion) {
		ids = append(ids, c.ProposalOccurrenceID)
	}
	return ids
}

func pageCursorPosition(t *testing.T, page ConflictCandidatePage) conflictPageCursor {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(page.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	var out conflictPageCursor
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

const pageProbeStatement = "Alpha beta gamma delta 提款卡."

// admitPageFixture admits claims with 4, 3 (a tie group of 7), 2 and 0
// shared terms, plus claims whose only overlap is 提款卡: two SQL terms that
// the matcher counts once, so they are rows the matcher drops.
func admitPageFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool) map[string]string {
	t.Helper()
	statements := map[string]string{}
	add := func(id, statement string) {
		statements[admitConflictTestClaim(t, ctx, pool, id, statement)] = statement
	}
	for i := range 3 {
		add(fmt.Sprintf("four-%d", i), fmt.Sprintf("Alpha beta gamma delta four%d.", i))
	}
	for i := range 7 {
		add(fmt.Sprintf("tie-%d", i), fmt.Sprintf("Alpha beta gamma tie%d.", i))
	}
	for i := range 5 {
		add(fmt.Sprintf("two-%d", i), fmt.Sprintf("Alpha beta two%d.", i))
	}
	for i := range 3 {
		add(fmt.Sprintf("drop-%d", i), fmt.Sprintf("寄送提款卡 drop%d.", i))
	}
	for i := range 3 {
		add(fmt.Sprintf("none-%d", i), fmt.Sprintf("Zebra quantum %d.", i))
	}
	return statements
}

// Pages concatenate to the whole route in database order, ties split across
// page boundaries are neither repeated nor lost, rows the matcher rejects are
// only counted, and every item carries the matches suggest_intake_conflicts
// gives the same claim.
func TestIntegrationConflictPagesListAdmittedRoute(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	statements := admitPageFixture(t, ctx, pool)
	probe := admitConflictTestClaim(t, ctx, pool, "probe", pageProbeStatement)
	reader := externalRecordRolePool(t, ctx, pool, dbrole.ProfileIntake)

	order := routeOrder(t, ctx, pool, conflictLexicalRouteSQL, "", pageProbeStatement, 1001)
	want := []string{}
	for _, id := range order {
		if passesLexicalRule(pageProbeStatement, statements[id]) {
			want = append(want, id)
		}
	}
	if len(order) != 18 || len(want) != 15 {
		t.Fatalf("fixture: %d rows, %d matched", len(order), len(want))
	}

	pages := listConflictRoute(t, ctx, reader, ConflictCandidatePageRequest{ProposalOccurrenceID: probe, Route: ConflictRouteAdmittedLexical, PageSize: 4})
	got, dropped, tieSplit := []string{}, 0, false
	for i, page := range pages {
		if page.Contract != ConflictCandidatePagesV1 || page.Total != 18 || page.Returned != len(admittedPageIDs(page)) || page.StoreID == "" {
			t.Fatalf("page %d: %+v", i, page)
		}
		if rows := page.Returned + page.Dropped; rows != 4 && !page.Complete {
			t.Fatalf("page %d has %d rows", i, rows)
		}
		got = append(got, admittedPageIDs(page)...)
		dropped += page.Dropped
		if !page.Complete && pageCursorPosition(t, page).Shared == 3 && i+1 < len(pages) && slices.ContainsFunc(admittedPageIDs(pages[i+1]), func(id string) bool { return slices.Contains(want[3:10], id) }) {
			tieSplit = true
		}
	}
	if len(pages) != 5 || !slices.Equal(got, want) || dropped != 3 || !tieSplit {
		t.Fatalf("pages %d, dropped %d, tie split %v\n got  %v\n want %v", len(pages), dropped, tieSplit, got, want)
	}
	// The first page equals the first rows of the existing route order.
	if first := routeOrder(t, ctx, pool, conflictLexicalRouteSQL, "", pageProbeStatement, 4); !slices.Equal(admittedPageIDs(pages[0]), first) {
		t.Fatalf("first page %v, route %v", admittedPageIDs(pages[0]), first)
	}

	suggested, err := SuggestIntakeConflicts(ctx, reader, ConflictSuggestionRequest{ProposalOccurrenceID: probe, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	matches := map[string][]ConflictMatch{}
	for _, s := range suggested.Suggestions {
		matches[s.CanonicalID] = s.Matches
	}
	for _, page := range pages {
		for _, c := range page.Items.([]ConflictSuggestion) {
			if !reflect.DeepEqual(c.Matches, matches[c.CanonicalID]) {
				t.Fatalf("matches of %s differ: %+v vs %+v", c.CanonicalID, c.Matches, matches[c.CanonicalID])
			}
		}
	}
}

// An admitted proposal with object, slot and relation matches lists its
// lexical candidate with the same four matching bases as suggestions.
func TestIntegrationConflictPagesAttachOtherRoutes(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	_, current := prepareIntegrationClosurePair(t, ctx, pool, "pages")
	record, err := GetCanonicalEvidenceByID(ctx, pool, current.CanonicalRef)
	if err != nil {
		t.Fatal(err)
	}
	reader := externalRecordRolePool(t, ctx, pool, dbrole.ProfileIntake)
	suggested, err := SuggestIntakeConflicts(ctx, reader, ConflictSuggestionRequest{ProposalOccurrenceID: record.OriginProposalOccurrenceID})
	if err != nil {
		t.Fatal(err)
	}
	page, err := ListIntakeConflictCandidates(ctx, reader, ConflictCandidatePageRequest{ProposalOccurrenceID: record.OriginProposalOccurrenceID, Route: ConflictRouteAdmittedLexical})
	if err != nil {
		t.Fatal(err)
	}
	items := page.Items.([]ConflictSuggestion)
	if len(items) != 1 || len(suggested.Suggestions) != 1 || !page.Complete || page.Total != 1 || !reflect.DeepEqual(items[0], suggested.Suggestions[0]) || len(items[0].Matches) != 4 {
		t.Fatalf("page %+v\nsuggestions %+v", page, suggested.Suggestions)
	}
}

func TestIntegrationConflictPagesListPendingRoute(t *testing.T) {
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
	statements := map[string]string{}
	add := func(id, statement string) string {
		occ := ingest(id, statement)
		statements[occ] = statement
		return occ
	}
	for i := range 2 {
		add(fmt.Sprintf("p-three-%d", i), fmt.Sprintf("Alpha beta gamma p%d.", i))
	}
	for i := range 3 {
		add(fmt.Sprintf("p-two-%d", i), fmt.Sprintf("Alpha beta q%d.", i))
	}
	add("p-drop", "寄送提款卡 pdrop.")
	rejected := ingest("p-rejected", "Alpha beta gamma rejected.")
	if _, err := RecordPendingProposalDisposition(ctx, pool, ProposalDispositionInput{ProposalOccurrenceID: rejected, Outcome: "rejected", DecisionBy: "integration-test", DecisionReason: "fixture"}); err != nil {
		t.Fatal(err)
	}
	admitConflictTestClaim(t, ctx, pool, "p-admitted", "Alpha beta gamma admitted.")
	probe := ingest("probe", pageProbeStatement)
	reader := externalRecordRolePool(t, ctx, pool, dbrole.ProfileIntake)

	order := routeOrder(t, ctx, pool, pendingConflictLexicalSQL, probe, pageProbeStatement, 1001)
	want := []string{}
	for _, id := range order {
		if passesLexicalRule(pageProbeStatement, statements[id]) {
			want = append(want, id)
		}
	}
	if len(order) != 6 || len(want) != 5 {
		t.Fatalf("fixture: %d rows, %d matched", len(order), len(want))
	}
	pages := listConflictRoute(t, ctx, reader, ConflictCandidatePageRequest{ProposalOccurrenceID: probe, Route: ConflictRoutePendingLexical, PageSize: 2})
	got, dropped := []string{}, 0
	for _, page := range pages {
		if page.Total != 6 {
			t.Fatalf("total %d", page.Total)
		}
		got = append(got, pendingPageIDs(page)...)
		dropped += page.Dropped
	}
	if len(pages) != 3 || !slices.Equal(got, want) || dropped != 1 {
		t.Fatalf("pages %d dropped %d\n got  %v\n want %v", len(pages), dropped, got, want)
	}
	suggested, err := SuggestIntakeConflicts(ctx, reader, ConflictSuggestionRequest{ProposalOccurrenceID: probe, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]PendingConflictSuggestion{}
	for _, s := range suggested.PendingSuggestions {
		byID[s.ProposalOccurrenceID] = s
	}
	for _, page := range pages {
		for _, c := range page.Items.([]PendingConflictSuggestion) {
			if !reflect.DeepEqual(c, byID[c.ProposalOccurrenceID]) {
				t.Fatalf("pending item differs: %+v vs %+v", c, byID[c.ProposalOccurrenceID])
			}
		}
	}
}

func TestIntegrationConflictPagesRejectForeignCursor(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	admitPageFixture(t, ctx, pool)
	probe := admitConflictTestClaim(t, ctx, pool, "probe", pageProbeStatement)
	other := admitConflictTestClaim(t, ctx, pool, "probe-other", "Alpha beta gamma other.")
	page, err := ListIntakeConflictCandidates(ctx, pool, ConflictCandidatePageRequest{ProposalOccurrenceID: probe, Route: ConflictRouteAdmittedLexical, PageSize: 1})
	if err != nil || page.NextCursor == "" {
		t.Fatal(err, page)
	}
	forge := func(c conflictPageCursor, extra string) string {
		raw := fmt.Sprintf(`{"o":%q,"r":%q,"s":%d,"i":%q%s}`, c.Occurrence, c.Route, c.Shared, c.ID, extra)
		return base64.RawURLEncoding.EncodeToString([]byte(raw))
	}
	pos := pageCursorPosition(t, page)
	for name, req := range map[string]ConflictCandidatePageRequest{
		"other proposal": {ProposalOccurrenceID: other, Route: ConflictRouteAdmittedLexical, Cursor: page.NextCursor},
		"other route":    {ProposalOccurrenceID: probe, Route: ConflictRoutePendingLexical, Cursor: page.NextCursor},
		"not base64":     {ProposalOccurrenceID: probe, Route: ConflictRouteAdmittedLexical, Cursor: "!!"},
		"not json":       {ProposalOccurrenceID: probe, Route: ConflictRouteAdmittedLexical, Cursor: base64.RawURLEncoding.EncodeToString([]byte("x"))},
		"unknown field":  {ProposalOccurrenceID: probe, Route: ConflictRouteAdmittedLexical, Cursor: forge(pos, `,"z":1`)},
		"shared below 2": {ProposalOccurrenceID: probe, Route: ConflictRouteAdmittedLexical, Cursor: forge(conflictPageCursor{Occurrence: probe, Route: ConflictRouteAdmittedLexical, Shared: 1, ID: pos.ID}, "")},
		"empty id":       {ProposalOccurrenceID: probe, Route: ConflictRouteAdmittedLexical, Cursor: forge(conflictPageCursor{Occurrence: probe, Route: ConflictRouteAdmittedLexical, Shared: 3}, "")},
		"bad route":      {ProposalOccurrenceID: probe, Route: "admitted_object"},
		"page size 1001": {ProposalOccurrenceID: probe, Route: ConflictRouteAdmittedLexical, PageSize: 1001},
		"page size -1":   {ProposalOccurrenceID: probe, Route: ConflictRouteAdmittedLexical, PageSize: -1},
	} {
		_, err := ListIntakeConflictCandidates(ctx, pool, req)
		var domainErr *DomainError
		if !errors.As(err, &domainErr) || domainErr.Kind != ErrorInvalidInput {
			t.Fatalf("%s: %v", name, err)
		}
	}
	full, err := ListIntakeConflictCandidates(ctx, pool, ConflictCandidatePageRequest{ProposalOccurrenceID: probe, Route: ConflictRouteAdmittedLexical})
	if err != nil || full.Returned+full.Dropped != 18 || !full.Complete {
		t.Fatalf("default page size: %v %+v", err, full)
	}
	empty := admitConflictTestClaim(t, ctx, pool, "probe-empty", "Zebra.")
	page, err = ListIntakeConflictCandidates(ctx, pool, ConflictCandidatePageRequest{ProposalOccurrenceID: empty, Route: ConflictRouteAdmittedLexical})
	if err != nil || page.Total != 0 || !page.Complete || len(page.Items.([]ConflictSuggestion)) != 0 {
		t.Fatalf("empty route: %v %+v", err, page)
	}
}

// Pages read current state (spec §3). This test records what happens when a
// claim is admitted and a pending proposal is decided between pages.
func TestIntegrationConflictPagesReadCurrentState(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	admitPageFixture(t, ctx, pool)
	probe := admitConflictTestClaim(t, ctx, pool, "probe", pageProbeStatement)
	req := ConflictCandidatePageRequest{ProposalOccurrenceID: probe, Route: ConflictRouteAdmittedLexical, PageSize: 4}
	first, err := ListIntakeConflictCandidates(ctx, pool, req)
	if err != nil {
		t.Fatal(err)
	}
	if pageCursorPosition(t, first).Shared != 3 {
		t.Fatal("fixture: first page should end inside the three-term group")
	}
	before := admitConflictTestClaim(t, ctx, pool, "late-before", "Alpha beta gamma delta 提款 late.")
	after := admitConflictTestClaim(t, ctx, pool, "late-after", "Alpha beta late2.")
	req.Cursor = first.NextCursor
	rest := []string{}
	revisions := []int64{first.GovernanceRevision}
	for {
		page, err := ListIntakeConflictCandidates(ctx, pool, req)
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != 20 {
			t.Fatalf("total after two admissions: %d", page.Total)
		}
		revisions = append(revisions, page.GovernanceRevision)
		rest = append(rest, admittedPageIDs(page)...)
		if page.Complete {
			break
		}
		req.Cursor = page.NextCursor
	}
	if slices.Contains(rest, before) || !slices.Contains(rest, after) {
		t.Fatalf("late claims: before seen %v, after seen %v", slices.Contains(rest, before), slices.Contains(rest, after))
	}
	t.Logf("governance_revision per page: %v", revisions)
	if revisions[1] < revisions[0] {
		t.Fatal("governance revision went backwards")
	}

	// A pending proposal decided between pages leaves later pages.
	ingest := func(id, statement string) string {
		result, err := IngestManualText(ctx, pool, ManualTextInput{SourceID: id, SourceVersion: "1", Raw: []byte(statement), RequestID: id},
			FrozenExtractorOutput{Proposals: []ExtractorProposalOutput{{ProposalLocalID: "claim", StatementText: statement, EvidenceRefs: []string{"span:S1"}}}})
		if err != nil {
			t.Fatal(err)
		}
		return result.ProposalOccurrenceID
	}
	high := ingest("pending-high", "Alpha beta gamma delta high.")
	low := ingest("pending-low", "Alpha beta low.")
	pendingProbe := ingest("pending-probe", pageProbeStatement)
	// The earlier pending "probe" has the same statement and sorts first.
	preq := ConflictCandidatePageRequest{ProposalOccurrenceID: pendingProbe, Route: ConflictRoutePendingLexical, PageSize: 2}
	page, err := ListIntakeConflictCandidates(ctx, pool, preq)
	if err != nil || !slices.Equal(pendingPageIDs(page), []string{probe, high}) || page.Total != 3 {
		t.Fatalf("pending first page: %v %+v", err, page)
	}
	if _, err := RecordPendingProposalDisposition(ctx, pool, ProposalDispositionInput{ProposalOccurrenceID: low, Outcome: "rejected", DecisionBy: "integration-test", DecisionReason: "fixture"}); err != nil {
		t.Fatal(err)
	}
	preq.Cursor = page.NextCursor
	page, err = ListIntakeConflictCandidates(ctx, pool, preq)
	if err != nil || len(pendingPageIDs(page)) != 0 || page.Total != 2 || !page.Complete {
		t.Fatalf("pending page after decision: %v %+v", err, page)
	}
}

// A proposal with more than 256 distinct terms reports lexical_input_truncated
// on every page; a short one does not. Only claims sharing terms among the
// first 256 can be listed.
func TestIntegrationConflictPagesReportLexicalInputTruncated(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	words := make([]string, 300)
	for i := range words {
		words[i] = fmt.Sprintf("w%04d", i)
	}
	early := admitConflictTestClaim(t, ctx, pool, "early", "w0000 w0001 early.")
	admitConflictTestClaim(t, ctx, pool, "late", "w0298 w0299 late.")
	long := admitConflictTestClaim(t, ctx, pool, "probe-long", strings.Join(words, " "))
	short := admitConflictTestClaim(t, ctx, pool, "probe-short", "w0000 w0001 short.")
	page, err := ListIntakeConflictCandidates(ctx, pool, ConflictCandidatePageRequest{ProposalOccurrenceID: long, Route: ConflictRouteAdmittedLexical})
	if err != nil || !page.LexicalInputTruncated || !slices.Equal(admittedPageIDs(page), []string{early}) {
		t.Fatalf("long proposal: %v %+v", err, page)
	}
	suggested, err := SuggestIntakeConflicts(ctx, pool, ConflictSuggestionRequest{ProposalOccurrenceID: long})
	if err != nil || !suggested.Coverage.LexicalInputTruncated {
		t.Fatalf("suggest disagrees on the cap: %v %+v", err, suggested.Coverage)
	}
	pending, err := ListIntakeConflictCandidates(ctx, pool, ConflictCandidatePageRequest{ProposalOccurrenceID: long, Route: ConflictRoutePendingLexical})
	if err != nil || !pending.LexicalInputTruncated {
		t.Fatalf("pending route of long proposal: %v %+v", err, pending)
	}
	page, err = ListIntakeConflictCandidates(ctx, pool, ConflictCandidatePageRequest{ProposalOccurrenceID: short, Route: ConflictRouteAdmittedLexical})
	if err != nil || page.LexicalInputTruncated {
		t.Fatalf("short proposal: %v %+v", err, page)
	}
}

// With a small byte budget, pages end early and are marked ended_by_size; the
// pages still concatenate to the unbounded route order, including a tie group
// cut by a size boundary, and returned + dropped counts the rows processed.
func TestIntegrationConflictPagesEndBySize(t *testing.T) {
	ctx, pool := integrationPoolWithMigrations(t)
	statements := admitPageFixture(t, ctx, pool)
	probe := admitConflictTestClaim(t, ctx, pool, "probe", pageProbeStatement)
	order := routeOrder(t, ctx, pool, conflictLexicalRouteSQL, "", pageProbeStatement, 1001)
	want := []string{}
	for _, id := range order {
		if passesLexicalRule(pageProbeStatement, statements[id]) {
			want = append(want, id)
		}
	}
	full, err := ListIntakeConflictCandidates(ctx, pool, ConflictCandidatePageRequest{ProposalOccurrenceID: probe, Route: ConflictRouteAdmittedLexical, PageSize: 1000})
	if err != nil || full.EndedBySize || !full.Complete || full.Returned != 15 {
		t.Fatalf("unbounded page: %v %+v", err, full)
	}
	raw, _ := json.Marshal(full)
	item, _ := json.Marshal(full.Items.([]ConflictSuggestion)[0])
	saved := conflictPageMaxBytes
	t.Cleanup(func() { conflictPageMaxBytes = saved })
	for _, tc := range []struct {
		name   string
		budget int
	}{
		{"about three items", len(raw) - 15*len(item) + 3*len(item)},
		{"below one item", 100},
	} {
		conflictPageMaxBytes = tc.budget
		pages := listConflictRoute(t, ctx, pool, ConflictCandidatePageRequest{ProposalOccurrenceID: probe, Route: ConflictRouteAdmittedLexical, PageSize: 1000})
		got, rows, endedBySize, tieSplit := []string{}, 0, 0, false
		for i, page := range pages {
			ids := admittedPageIDs(page)
			got = append(got, ids...)
			rows += page.Returned + page.Dropped
			if page.Total != 18 || page.Returned+page.Dropped < 1 {
				t.Fatalf("%s page %d: %+v", tc.name, i, page)
			}
			encoded, _ := json.Marshal(page)
			if len(encoded) > tc.budget && page.Returned > 1 {
				t.Fatalf("%s page %d: %d bytes over budget %d with %d items", tc.name, i, len(encoded), tc.budget, page.Returned)
			}
			if page.EndedBySize {
				endedBySize++
				if page.Complete || page.NextCursor == "" {
					t.Fatalf("%s page %d ended by size without a cursor", tc.name, i)
				}
				if pageCursorPosition(t, page).Shared == 3 && i+1 < len(pages) && slices.ContainsFunc(admittedPageIDs(pages[i+1]), func(id string) bool { return slices.Contains(want[3:10], id) }) {
					tieSplit = true
				}
			}
		}
		if !slices.Equal(got, want) || rows != 18 || endedBySize == 0 || !tieSplit {
			t.Fatalf("%s: pages %d, rows %d, ended by size %d, tie split %v\n got  %v\n want %v", tc.name, len(pages), rows, endedBySize, tieSplit, got, want)
		}
		t.Logf("%s (budget %d bytes): %d pages, %d ended by size", tc.name, tc.budget, len(pages), endedBySize)
	}
}
