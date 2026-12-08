package evidenceingestion

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidencesupersession"
	"github.com/jackc/pgx/v5/pgxpool"
)

const ConflictSuggestionsV2 = "intake-conflict-suggestions/v2"
const conflictScanMax = 1000

type ConflictSuggestionRequest struct {
	ProposalOccurrenceID string `json:"proposal_occurrence_id"`
	// Optional caller-declared slot; its object coordinates must match the source.
	// It is a retrieval hint, never a new lineage binding or admission decision.
	Basis     *SupersessionLineageBasis `json:"basis,omitempty"`
	Limit     int                       `json:"limit,omitempty"`
	ScanLimit int                       `json:"scan_limit,omitempty"`
}
type ConflictMatch struct {
	Kind        string            `json:"kind"`
	Basis       map[string]string `json:"basis,omitempty"`
	SharedTerms []string          `json:"shared_terms,omitempty"`
	// CountedTerms is how many shared terms count toward the threshold under
	// ConflictLexicalCountStructuralV1.
	CountedTerms int                     `json:"counted_terms,omitempty"`
	Edge         *ConflictSuggestionEdge `json:"edge,omitempty"`
}
type ConflictSuggestionEdge struct {
	ID         string          `json:"id"`
	From       string          `json:"from"`
	To         string          `json:"to"`
	Relation   string          `json:"relation"`
	Provenance json.RawMessage `json:"provenance"`
}
type ConflictSuggestion struct {
	CanonicalID          string            `json:"canonical_id"`
	ProposalOccurrenceID string            `json:"proposal_occurrence_id"`
	Statement            string            `json:"statement"`
	SourceSnapshotID     string            `json:"source_snapshot_id,omitempty"`
	SourceIdentity       map[string]string `json:"source_identity"`
	Matches              []ConflictMatch   `json:"matches"`
}
type ConflictSuggestionCoverage struct {
	ScanLimit                  int    `json:"scan_limit"`
	ScannedClaims              int    `json:"scanned_claims"`
	ScanTruncated              bool   `json:"scan_truncated"`
	MatchedClaims              int    `json:"matched_claims"`
	ReturnedClaims             int    `json:"returned_claims"`
	ResultsTruncated           bool   `json:"results_truncated"`
	RelationsScanned           int    `json:"relations_scanned"`
	RelationsTruncated         bool   `json:"relations_truncated"`
	SlotBindingsTruncated      bool   `json:"slot_bindings_truncated"`
	LexicalInputTruncated      bool   `json:"lexical_input_truncated"`
	LexicalCandidatesTruncated int    `json:"lexical_candidates_truncated"`
	ObjectIdentityAvailable    bool   `json:"object_identity_available"`
	RelationAnchorAvailable    bool   `json:"relation_anchor_available"`
	SlotBasis                  string `json:"slot_basis"`
	SelectionMethod            string `json:"selection_method"`
	LexicalSelected            int    `json:"lexical_selected"`
	LexicalTruncated           bool   `json:"lexical_truncated"`
	ObjectSelected             int    `json:"object_selected"`
	ObjectTruncated            bool   `json:"object_truncated"`
	SlotSelected               int    `json:"slot_selected"`
	SlotTruncated              bool   `json:"slot_truncated"`
	LexicalCountRule           string `json:"lexical_count_rule"`
}

// PendingConflictSuggestion is another unreviewed source statement proposal.
// It is review context only, never evidence.
type PendingConflictSuggestion struct {
	ProposalOccurrenceID string            `json:"proposal_occurrence_id"`
	Statement            string            `json:"statement"`
	SourceSnapshotID     string            `json:"source_snapshot_id"`
	SourceIdentity       map[string]string `json:"source_identity"`
	Matches              []ConflictMatch   `json:"matches"`
}

// PendingConflictCoverage reports the pending search separately from the
// admitted-claim coverage.
type PendingConflictCoverage struct {
	ScanLimit                  int    `json:"scan_limit"`
	SelectionMethod            string `json:"selection_method"`
	ScannedProposals           int    `json:"scanned_proposals"`
	ScanTruncated              bool   `json:"scan_truncated"`
	LexicalSelected            int    `json:"lexical_selected"`
	LexicalTruncated           bool   `json:"lexical_truncated"`
	ObjectSelected             int    `json:"object_selected"`
	ObjectTruncated            bool   `json:"object_truncated"`
	MatchedProposals           int    `json:"matched_proposals"`
	ReturnedProposals          int    `json:"returned_proposals"`
	ResultsTruncated           bool   `json:"results_truncated"`
	LexicalCandidatesTruncated int    `json:"lexical_candidates_truncated"`
	LexicalCountRule           string `json:"lexical_count_rule"`
}

type ConflictSuggestionResult struct {
	Contract           string                      `json:"contract"`
	StoreID            string                      `json:"store_id"`
	GovernanceRevision int64                       `json:"governance_revision"`
	Proposal           ProposalQueryResult         `json:"proposal"`
	Suggestions        []ConflictSuggestion        `json:"suggestions"`
	Coverage           ConflictSuggestionCoverage  `json:"coverage"`
	PendingSuggestions []PendingConflictSuggestion `json:"pending_suggestions"`
	PendingCoverage    PendingConflictCoverage     `json:"pending_coverage"`
	Limitations        []string                    `json:"limitations"`
}

// SuggestIntakeConflicts searches one bounded, read-only repeatable-read cut.
// Matching is deterministic retrieval, never a contradiction or use decision.
func SuggestIntakeConflicts(ctx context.Context, pool *pgxpool.Pool, req ConflictSuggestionRequest) (ConflictSuggestionResult, error) {
	if pool == nil {
		return ConflictSuggestionResult{}, newDomainError(ErrorInvalidInput, "postgres pool required")
	}
	req, err := normalizeConflictSuggestionRequest(req)
	if err != nil {
		return ConflictSuggestionResult{}, err
	}
	var out ConflictSuggestionResult
	err = withReadOnlyTx(ctx, pgxDB{pool: pool}, func(tx sqlTx) error {
		var err error
		out, err = loadConflictSuggestionsInTx(ctx, tx, req)
		return err
	})
	return out, err
}

func normalizeConflictSuggestionRequest(req ConflictSuggestionRequest) (ConflictSuggestionRequest, error) {
	if !validateEndpointText(req.ProposalOccurrenceID, 512) {
		return ConflictSuggestionRequest{}, newDomainError(ErrorInvalidInput, "persisted proposal occurrence required")
	}
	if req.Limit == 0 {
		req.Limit = 20
	}
	if req.ScanLimit == 0 {
		req.ScanLimit = conflictScanMax
	}
	if req.Limit < 1 || req.Limit > 100 || req.ScanLimit < 1 || req.ScanLimit > conflictScanMax {
		return ConflictSuggestionRequest{}, newDomainError(ErrorInvalidInput, "limit must be 1..100 and scan_limit 1..1000")
	}
	return req, nil
}

// loadConflictSuggestionsInTx preserves the caller's review snapshot.
func loadConflictSuggestionsInTx(ctx context.Context, tx sqlTx, req ConflictSuggestionRequest) (ConflictSuggestionResult, error) {
	req, err := normalizeConflictSuggestionRequest(req)
	if err != nil {
		return ConflictSuggestionResult{}, err
	}
	var out ConflictSuggestionResult
	err = func() error {
		if _, err := tx.exec(ctx, `SET LOCAL row_security=off`); err != nil {
			return err
		}
		p, err := getProposalByOccurrenceID(ctx, tx, req.ProposalOccurrenceID)
		if err != nil {
			return err
		}
		if p.ProposalKind != ProposalKindStatement || p.ExtractionAttemptStatus != attemptStatusSucceeded {
			return newDomainError(ErrorInvalidInput, "successful grounded statement proposal required")
		}
		out = ConflictSuggestionResult{Contract: ConflictSuggestionsV2, Proposal: p, Suggestions: []ConflictSuggestion{}, Coverage: ConflictSuggestionCoverage{ScanLimit: req.ScanLimit, SlotBasis: "unavailable", LexicalCountRule: ConflictLexicalCountStructuralV1}, PendingSuggestions: []PendingConflictSuggestion{}, PendingCoverage: PendingConflictCoverage{ScanLimit: req.ScanLimit, LexicalCountRule: ConflictLexicalCountStructuralV1}, Limitations: []string{"Suggestions are candidates for independent human review, not contradiction verdicts or current-use clearance. Lexical overlap does not prove incompatibility. No suggestions is not proof of no conflict.", "suggestions and coverage cover admitted source_claim and derived_claim nodes only. Candidates are selected per route (lexical overlap, same external object, same declared slot, direct relation); each of the first three routes keeps at most scan_limit claims and reports truncation, and lexical selection keeps the claims sharing the most countable terms (no hiragana terms). Repositories, inaccessible data and external/provider revisions are not searched. Query failure is an error, never an empty successful result.", "pending_suggestions lists other pending statement proposals from successful source extraction: unreviewed candidates, not evidence. They are selected by lexical overlap and same external object only (no slot or relation), each route keeping at most scan_limit proposals, and at most limit are returned; pending_coverage reports their counts and truncation. Rejected, audit-only, admitted and repository proposals are not in this list. A decision on this proposal decides none of them.", "Object matching requires four exact non-placeholder external identity fields. Slot matching uses recorded lineage membership or an explicitly caller-declared six-field hint; the hint does not bind a pending claim to that slot. Relations are actual direct edges of this proposal's admitted node only; pending proposals have no relation anchor. No component-to-clique inference.", "Lexical matching uses at most 256 distinct lowercase words/Han bigrams per statement and requires two counted shared terms (lexical_count_rule): terms containing hiragana do not count, and overlapping bigrams of one word count once, so 提款卡 is one term; shared_terms still lists every shared term. No word list is applied. lexical_candidates_truncated counts selected candidates whose vocabulary exceeded that cap. Ordering prioritizes direct relation, slot, object and overlap; it is not truth confidence. This tool creates no proposal, decision, edge, withdrawal or supersession."}}
		if err = tx.queryRow(ctx, `SELECT store_id,revision FROM evidence_governance_head WHERE singleton`).Scan(&out.StoreID, &out.GovernanceRevision); err != nil {
			return err
		}
		obj, objectOK := conflictObjectIdentity(p.OriginMetadata)
		out.Coverage.ObjectIdentityAvailable = objectOK
		slots := map[string]bool{}
		if req.Basis != nil {
			b := evidencesupersession.Basis(*req.Basis)
			key, err := b.Key()
			if err != nil {
				return err
			}
			if !objectOK {
				return newDomainError(ErrorInvalidInput, "slot hint requires known external object identity")
			}
			if err = compareSupersessionExternalOrigin(p.OriginMetadata, b, p.ProposalOccurrenceID); err != nil {
				return err
			}
			slots[key] = true
			out.Coverage.SlotBasis = "caller_declared_hint"
		}
		// A successful admission's canonical_ref may also refer to a non-claim; only
		// persisted graph edges and lineage membership are considered below.
		anchor := p.CanonicalRef
		out.Coverage.RelationAnchorAvailable = anchor != ""
		anchorMembership, anchorCut, err := loadConflictMemberships(ctx, tx, []string{anchor})
		if err != nil {
			return err
		}
		for _, key := range anchorMembership[anchor] {
			slots[key] = true
			if out.Coverage.SlotBasis == "unavailable" {
				out.Coverage.SlotBasis = "recorded_membership"
			} else if out.Coverage.SlotBasis == "caller_declared_hint" {
				out.Coverage.SlotBasis = "recorded_membership_and_caller_hint"
			}
		}
		relations, n, err := loadConflictRelations(ctx, tx, anchor)
		if err != nil {
			return err
		}
		if anchor != "" {
			out.Coverage.RelationsScanned = min(n, 1000)
			out.Coverage.RelationsTruncated = n > 1000
		}
		terms, cut := conflictTerms(p.StatementText)
		out.Coverage.LexicalInputTruncated = cut
		ids, err := selectConflictCandidateIDs(ctx, tx, conflictRouteInput{
			anchor: anchor, terms: terms, object: obj, objectOK: objectOK, slots: slots, relations: relations, limit: req.ScanLimit,
		}, &out.Coverage)
		if err != nil {
			return err
		}
		candidates, err := loadConflictCandidates(ctx, tx, anchor, ids)
		if err != nil {
			return err
		}
		out.Coverage.ScannedClaims = len(candidates)
		membership, candidateCut, err := loadConflictMemberships(ctx, tx, ids)
		if err != nil {
			return err
		}
		out.Coverage.SlotBindingsTruncated = anchorCut || candidateCut
		matcher := conflictClaimMatcher{statement: p.StatementText, terms: terms, object: obj, objectOK: objectOK, slots: slots, slotBasis: out.Coverage.SlotBasis, relations: relations}
		scores := map[string]int{}
		for _, c := range candidates {
			score, cut := matcher.match(&c, membership[c.CanonicalID])
			if cut {
				out.Coverage.LexicalCandidatesTruncated++
			}
			if len(c.Matches) > 0 {
				out.Suggestions = append(out.Suggestions, c)
				scores[c.CanonicalID] = score
			}
		}
		slices.SortFunc(out.Suggestions, func(a, b ConflictSuggestion) int {
			if scores[a.CanonicalID] != scores[b.CanonicalID] {
				return scores[b.CanonicalID] - scores[a.CanonicalID]
			}
			return strings.Compare(a.CanonicalID, b.CanonicalID)
		})
		out.Coverage.MatchedClaims = len(out.Suggestions)
		if len(out.Suggestions) > req.Limit {
			out.Coverage.ResultsTruncated = true
			out.Suggestions = out.Suggestions[:req.Limit]
		}
		out.Coverage.ReturnedClaims = len(out.Suggestions)
		out.PendingSuggestions, err = loadPendingConflictSuggestions(ctx, tx, p.ProposalOccurrenceID, p.StatementText, terms, obj, objectOK, req, &out.PendingCoverage)
		return err
	}()
	return out, err
}

func conflictObjectIdentity(meta map[string]string) (map[string]string, bool) {
	out := map[string]string{}
	for _, field := range []struct{ key, name string }{{externalSourceOriginSystemKey, "source_system"}, {externalSourceOriginNamespaceKey, "source_namespace"}, {externalSourceOriginObjectTypeKey, "object_type"}, {externalSourceOriginObjectIDKey, "object_id"}} {
		v := meta[field.key]
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "", "unknown", "unspecified", "n/a", "null":
			return map[string]string{}, false
		}
		out[field.name] = v
	}
	return out, true
}
func sameConflictObject(a, b map[string]string) bool {
	if len(a) != 4 || len(b) != 4 {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// loadConflictRelations reads up to 1000 direct contradicts/supersedes edges
// of anchor, keyed by the other endpoint, and returns the number of edges read
// (at most 1001) so callers can report truncation.
func loadConflictRelations(ctx context.Context, tx sqlTx, anchor string) (map[string][]ConflictSuggestionEdge, int, error) {
	relations := map[string][]ConflictSuggestionEdge{}
	if anchor == "" {
		return relations, 0, nil
	}
	rows, err := tx.query(ctx, `SELECT canonical_edge_id,from_node_id,to_node_id,relation,provenance FROM canonical_graph_edges WHERE (from_node_id=$1 OR to_node_id=$1) AND relation IN ('contradicts','supersedes') ORDER BY canonical_edge_id LIMIT 1001`, anchor)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var e ConflictSuggestionEdge
		if err := rows.Scan(&e.ID, &e.From, &e.To, &e.Relation, &e.Provenance); err != nil {
			return nil, 0, err
		}
		n++
		if n <= 1000 {
			other := e.From
			if other == anchor {
				other = e.To
			}
			relations[other] = append(relations[other], e)
		}
	}
	return relations, n, rows.Err()
}

// conflictClaimMatcher holds what one proposal is matched against.
type conflictClaimMatcher struct {
	statement string
	terms     map[string]bool
	object    map[string]string
	objectOK  bool
	slots     map[string]bool
	slotBasis string
	relations map[string][]ConflictSuggestionEdge
}

// match appends every matching basis of an admitted claim to c.Matches and
// returns its ranking score and whether the claim's vocabulary was capped.
func (m conflictClaimMatcher) match(c *ConflictSuggestion, membership []string) (int, bool) {
	score := 0
	if m.objectOK && sameConflictObject(m.object, c.SourceIdentity) {
		c.Matches = append(c.Matches, ConflictMatch{Kind: "same_external_object", Basis: m.object})
		score += 100
	}
	for _, key := range membership {
		if m.slots[key] {
			c.Matches = append(c.Matches, ConflictMatch{Kind: "same_declared_slot", Basis: map[string]string{"lineage_key": key, "input_basis": m.slotBasis}})
			score += 200
		}
	}
	for _, e := range m.relations[c.CanonicalID] {
		c.Matches = append(c.Matches, ConflictMatch{Kind: "existing_direct_relation", Edge: &e})
		score += 300
	}
	lexical, ok, cut := conflictLexicalMatch(m.statement, m.terms, c.Statement)
	if ok {
		c.Matches = append(c.Matches, lexical)
		score += min(lexical.CountedTerms, 20)
	}
	return score, cut
}

// conflictLexicalMatch applies the Go lexical rule to one candidate statement.
// It reports whether the candidate meets the two-counted-term threshold and
// whether the candidate's own vocabulary exceeded the 256-term cap.
func conflictLexicalMatch(statement string, terms map[string]bool, candidate string) (ConflictMatch, bool, bool) {
	ct, cut := conflictTerms(candidate)
	shared := []string{}
	for term := range terms {
		if ct[term] {
			shared = append(shared, term)
		}
	}
	slices.Sort(shared)
	n := conflictSharedCount(statement, terms, ct)
	return ConflictMatch{Kind: "lexical_overlap", SharedTerms: shared, CountedTerms: n}, n >= 2, cut
}

func conflictTerms(text string) (map[string]bool, bool) {
	terms := map[string]bool{}
	cut := false
	conflictTermOccurrences(text, func(s string, _ int) {
		if len(terms) >= 256 && !terms[s] {
			cut = true
			return
		}
		terms[s] = true
	})
	return terms, cut
}

// conflictTermOccurrences yields every term of text in order: lowercase words
// split on runes that are neither letters nor digits; a Han-containing word
// yields its adjacent pairs with their rune position, any other word of two
// or more runes yields itself with position -1.
func conflictTermOccurrences(text string, yield func(term string, pos int)) {
	runes := []rune(strings.ToLower(text))
	isWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for start := 0; start < len(runes); {
		if !isWord(runes[start]) {
			start++
			continue
		}
		end := start
		for end < len(runes) && isWord(runes[end]) {
			end++
		}
		word := runes[start:end]
		if slices.ContainsFunc(word, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
			for i := 0; i+1 < len(word); i++ {
				yield(string(word[i:i+2]), start+i)
			}
		} else if len(word) >= 2 {
			yield(string(word), -1)
		}
		start = end
	}
}

// ConflictLexicalCountStructuralV1 counts shared terms toward the two-term
// threshold without any word list: terms containing hiragana (Japanese
// particles and inflection) do not count, and overlapping Han bigrams of one
// word count once. A later rule with word lists needs a new label.
const ConflictLexicalCountStructuralV1 = "structural-term-count/v1"

// conflictCountable reports whether a term may count toward the threshold.
func conflictCountable(term string) bool {
	return !strings.ContainsFunc(term, func(r rune) bool { return unicode.Is(unicode.Hiragana, r) })
}

// conflictSharedCount counts the distinct terms of text that are in both terms
// and candidate under ConflictLexicalCountStructuralV1. Walking text in order,
// a bigram overlapping the last counted bigram is skipped, which keeps the
// largest set of non-overlapping bigrams: 提款卡 counts once, 詐騙電話 twice.
func conflictSharedCount(text string, terms, candidate map[string]bool) int {
	counted := map[string]bool{}
	last := -2
	conflictTermOccurrences(text, func(term string, pos int) {
		if !terms[term] || !candidate[term] || counted[term] || !conflictCountable(term) {
			return
		}
		if pos >= 0 && pos == last+1 {
			return
		}
		counted[term] = true
		if pos >= 0 {
			last = pos
		}
	})
	return len(counted)
}

// ConflictSelectionRoutedV1 selects candidates by match route, not canonical-ID
// position. Each route is bounded separately; the Go matcher still decides.
const ConflictSelectionRoutedV1 = "routed-candidate-selection/v1"

type conflictRouteInput struct {
	anchor    string
	terms     map[string]bool
	object    map[string]string
	objectOK  bool
	slots     map[string]bool
	relations map[string][]ConflictSuggestionEdge
	limit     int
}

// conflictLexicalRouteSQL mirrors conflictTerms with built-in functions only:
// lowercase, split on runes outside Go's Unicode letter/digit tables, Han-containing words to
// adjacent pairs, other words of two or more characters. It counts distinct terms shared
// with the caller's countable terms. Claim terms are not capped and overlapping
// bigrams are not merged here, so the shared count is never below the Go
// matcher's, which applies the 256-term cap and the overlap rule afterwards.
var conflictLexicalRouteSQL = `SELECT n.canonical_node_id
 FROM canonical_graph_nodes n
 CROSS JOIN LATERAL (
	SELECT count(DISTINCT c.term)::integer AS shared
	FROM (` + conflictClaimTermsSQL + `) c
	WHERE c.term = ANY($2::text[])
 ) lexical
 WHERE n.node_kind IN ('source_claim','derived_claim') AND n.canonical_node_id<>$1 AND lexical.shared >= 2
 ORDER BY lexical.shared DESC, n.canonical_node_id
 LIMIT $4`

// conflictTermsSQL yields the terms of the text expression; $3 is the Han
// class, $5 the word separator pattern, and $6/$7 the case mapping from
// conflictCaseMapping, so folding does not depend on the database collation.
func conflictTermsSQL(text string) string {
	return `SELECT t.term
	FROM regexp_split_to_table(translate(coalesce(` + text + `,''), $6, $7), $5) AS w(word)
	CROSS JOIN LATERAL (
		SELECT substr(w.word, i, 2) FROM generate_series(1, char_length(w.word)-1) AS i WHERE w.word ~ $3
		UNION ALL
		SELECT w.word WHERE w.word !~ $3 AND char_length(w.word) >= 2
	) AS t(term)`
}

var conflictClaimTermsSQL = conflictTermsSQL(`n.payload->>'claim'`)

const conflictObjectRouteSQL = `SELECT n.canonical_node_id
 FROM canonical_graph_nodes n JOIN proposal_occurrences p ON p.proposal_occurrence_id=n.origin_proposal_occurrence_id
 JOIN extraction_attempts a USING(extraction_attempt_id) JOIN extraction_runs r USING(extraction_run_id)
 JOIN source_snapshots s ON s.source_snapshot_id=r.source_snapshot_id
 WHERE n.node_kind IN ('source_claim','derived_claim') AND n.canonical_node_id<>$1
	AND s.origin_metadata->>$2=$3 AND s.origin_metadata->>$4=$5 AND s.origin_metadata->>$6=$7 AND s.origin_metadata->>$8=$9
 ORDER BY n.canonical_node_id
 LIMIT $10`

const conflictSlotRouteSQL = `SELECT DISTINCT m.canonical_node_id
 FROM canonical_supersession_members m JOIN canonical_graph_nodes n ON n.canonical_node_id=m.canonical_node_id
 WHERE m.lineage_key=ANY($2::text[]) AND n.node_kind IN ('source_claim','derived_claim') AND m.canonical_node_id<>$1
 ORDER BY m.canonical_node_id
 LIMIT $3`

// selectConflictCandidateIDs returns the sorted union of every route's bounded
// selection and records each route's count and truncation in coverage.
func selectConflictCandidateIDs(ctx context.Context, tx sqlTx, in conflictRouteInput, coverage *ConflictSuggestionCoverage) ([]string, error) {
	coverage.SelectionMethod = ConflictSelectionRoutedV1
	selected := map[string]bool{}
	route := func(query string, args ...any) (int, bool, error) {
		return selectConflictRoute(ctx, tx, in.limit, selected, query, args...)
	}
	var err error
	if terms, from, to := conflictLexicalArgs(in.terms); len(terms) >= 2 {
		coverage.LexicalSelected, coverage.LexicalTruncated, err = route(conflictLexicalRouteSQL, in.anchor, terms, multisurfaceHanPattern(), in.limit+1, conflictWordSeparatorPattern(), from, to)
		if err != nil {
			return nil, err
		}
	}
	if in.objectOK {
		coverage.ObjectSelected, coverage.ObjectTruncated, err = route(conflictObjectRouteSQL, in.anchor,
			externalSourceOriginSystemKey, in.object["source_system"],
			externalSourceOriginNamespaceKey, in.object["source_namespace"],
			externalSourceOriginObjectTypeKey, in.object["object_type"],
			externalSourceOriginObjectIDKey, in.object["object_id"],
			in.limit+1)
		if err != nil {
			return nil, err
		}
	}
	if len(in.slots) > 0 {
		keys := make([]string, 0, len(in.slots))
		for key := range in.slots {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		coverage.SlotSelected, coverage.SlotTruncated, err = route(conflictSlotRouteSQL, in.anchor, keys, in.limit+1)
		if err != nil {
			return nil, err
		}
	}
	// Relation endpoints are already bounded by the edge read; non-claim
	// endpoints are dropped when candidates are loaded.
	for id := range in.relations {
		selected[id] = true
	}
	coverage.ScanTruncated = coverage.LexicalTruncated || coverage.ObjectTruncated || coverage.SlotTruncated
	ids := make([]string, 0, len(selected))
	for id := range selected {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids, nil
}

// selectConflictRoute adds at most limit IDs of one route to selected; the
// query asks for limit+1 rows so truncation is observable.
func selectConflictRoute(ctx context.Context, tx sqlTx, limit int, selected map[string]bool, query string, args ...any) (int, bool, error) {
	ids, err := queryConflictRouteIDs(ctx, tx, query, args...)
	if err != nil {
		return 0, false, err
	}
	truncated := len(ids) > limit
	if truncated {
		ids = ids[:limit]
	}
	for _, id := range ids {
		selected[id] = true
	}
	return len(ids), truncated, nil
}

// conflictLexicalArgs returns the sorted countable query terms and the
// translate() case mapping for the lexical route. The route counts distinct
// shared countable terms without the overlap rule, so its count is never below
// conflictSharedCount and it still selects every claim the matcher accepts.
func conflictLexicalArgs(terms map[string]bool) ([]string, string, string) {
	countable := map[string]bool{}
	for term := range terms {
		if conflictCountable(term) {
			countable[term] = true
		}
	}
	sorted := make([]string, 0, len(countable))
	for term := range countable {
		sorted = append(sorted, term)
	}
	slices.Sort(sorted)
	from, to := conflictCaseMapping(countable)
	return sorted, from, to
}

func queryConflictRouteIDs(ctx context.Context, tx sqlTx, query string, args ...any) ([]string, error) {
	rows, err := tx.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func loadConflictCandidates(ctx context.Context, tx sqlTx, anchor string, ids []string) ([]ConflictSuggestion, error) {
	candidates := []ConflictSuggestion{}
	if len(ids) == 0 {
		return candidates, nil
	}
	rows, err := tx.query(ctx, `SELECT n.canonical_node_id,n.origin_proposal_occurrence_id,coalesce(n.payload->>'claim',''),coalesce(r.source_snapshot_id,''),coalesce(s.origin_metadata,'{}'::jsonb)
 FROM canonical_graph_nodes n JOIN proposal_occurrences p ON p.proposal_occurrence_id=n.origin_proposal_occurrence_id
 JOIN extraction_attempts a USING(extraction_attempt_id) JOIN extraction_runs r USING(extraction_run_id)
 LEFT JOIN source_snapshots s ON s.source_snapshot_id=r.source_snapshot_id
 WHERE n.node_kind IN ('source_claim','derived_claim') AND n.canonical_node_id<>$1 AND n.canonical_node_id=ANY($2::text[]) ORDER BY n.canonical_node_id`, anchor, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c ConflictSuggestion
		var meta []byte
		if err := rows.Scan(&c.CanonicalID, &c.ProposalOccurrenceID, &c.Statement, &c.SourceSnapshotID, &meta); err != nil {
			return nil, err
		}
		var origin map[string]string
		if err := json.Unmarshal(meta, &origin); err != nil {
			return nil, err
		}
		c.SourceIdentity, _ = conflictObjectIdentity(origin)
		c.Matches = []ConflictMatch{}
		candidates = append(candidates, c)
	}
	return candidates, rows.Err()
}

// conflictWordSeparatorPattern matches runs of runes that are neither
// unicode.IsLetter nor unicode.IsDigit, the separators conflictTerms uses.
var conflictWordSeparatorPattern = sync.OnceValue(func() string {
	var pattern strings.Builder
	pattern.WriteString("[^")
	for _, table := range []*unicode.RangeTable{unicode.Letter, unicode.Digit} {
		for _, r := range table.R16 {
			writeConflictRange(&pattern, rune(r.Lo), rune(r.Hi), rune(r.Stride))
		}
		for _, r := range table.R32 {
			writeConflictRange(&pattern, rune(r.Lo), rune(r.Hi), rune(r.Stride))
		}
	}
	pattern.WriteString("]+")
	return pattern.String()
})

func writeConflictRange(pattern *strings.Builder, lo, hi, stride rune) {
	if stride == 1 && lo != hi {
		pattern.WriteRune(lo)
		pattern.WriteByte('-')
		pattern.WriteRune(hi)
		return
	}
	for r := lo; r <= hi; r += stride {
		pattern.WriteRune(r)
	}
}

// conflictUppers maps each rune to the runes that unicode.ToLower folds onto it.
var conflictUppers = sync.OnceValue(func() map[rune][]rune {
	uppers := map[rune][]rune{}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if lower := unicode.ToLower(r); lower != r {
			uppers[lower] = append(uppers[lower], r)
		}
	}
	return uppers
})

// conflictCaseMapping returns translate() arguments that fold, exactly as
// strings.ToLower does, every rune whose lowercase form occurs in terms. A
// claim term can equal a query term only if each of its runes folds onto a
// rune of that term, so other runes may stay unfolded without changing which
// terms are shared.
func conflictCaseMapping(terms map[string]bool) (string, string) {
	targets := map[rune]bool{}
	for term := range terms {
		for _, r := range term {
			targets[r] = true
		}
	}
	var from []rune
	for target := range targets {
		from = append(from, conflictUppers()[target]...)
	}
	slices.Sort(from)
	to := make([]rune, len(from))
	for i, r := range from {
		to[i] = unicode.ToLower(r)
	}
	return string(from), string(to)
}

// loadConflictMemberships keeps the existing 4000-binding bound per read.
func loadConflictMemberships(ctx context.Context, tx sqlTx, ids []string) (map[string][]string, bool, error) {
	membership := map[string][]string{}
	rows, err := tx.query(ctx, `SELECT canonical_node_id,lineage_key FROM canonical_supersession_members WHERE canonical_node_id=ANY($1::text[]) ORDER BY canonical_node_id,lineage_key LIMIT 4001`, ids)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id, key string
		if err := rows.Scan(&id, &key); err != nil {
			return nil, false, err
		}
		n++
		if n <= 4000 {
			membership[id] = append(membership[id], key)
		}
	}
	return membership, n > 4000, rows.Err()
}
