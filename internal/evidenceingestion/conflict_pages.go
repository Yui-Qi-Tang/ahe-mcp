package evidenceingestion

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"math"
	"slices"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ConflictCandidatePagesV1 labels the paged lexical-route listing.
const ConflictCandidatePagesV1 = "intake-conflict-candidate-pages/v1"

// Lexical routes that can be listed page by page.
const (
	ConflictRouteAdmittedLexical = "admitted_lexical"
	ConflictRoutePendingLexical  = "pending_lexical"
)

const (
	conflictPageSizeDefault = 100
	conflictPageSizeMax     = 1000
	conflictPageCursorBytes = 2048
)

// conflictPageMaxBytes bounds the complete encoded page, which is the MCP tool
// response before transport wrapping. It follows the 1 MiB convention of
// SourceClaimReviewMaxResponseBytes. A variable only so tests can lower it.
var conflictPageMaxBytes = 1 << 20

// ConflictCandidatePageRequest asks for one page of a lexical route.
type ConflictCandidatePageRequest struct {
	ProposalOccurrenceID string `json:"proposal_occurrence_id"`
	Route                string `json:"route"`
	// Cursor is a previous page's next_cursor, unchanged; empty starts at the
	// first page.
	Cursor   string `json:"cursor,omitempty"`
	PageSize int    `json:"page_size,omitempty"`
}

// ConflictCandidatePage is one page of a lexical route in the route's
// database order (shared terms descending, then ID). Items are
// []ConflictSuggestion for admitted_lexical and []PendingConflictSuggestion
// for pending_lexical.
type ConflictCandidatePage struct {
	Contract           string `json:"contract"`
	StoreID            string `json:"store_id"`
	GovernanceRevision int64  `json:"governance_revision"`
	Items              any    `json:"items"`
	Total              int    `json:"total"`
	Returned           int    `json:"returned"`
	Dropped            int    `json:"dropped"`
	NextCursor         string `json:"next_cursor,omitempty"`
	Complete           bool   `json:"complete"`
	// EndedBySize is true when the page stopped before page_size rows because
	// the next listed item would exceed the response byte budget.
	EndedBySize bool `json:"ended_by_size"`
	// LexicalInputTruncated is true when this proposal has more than 256
	// distinct terms; the route then uses only the first 256.
	LexicalInputTruncated bool     `json:"lexical_input_truncated"`
	Limitations           []string `json:"limitations"`
}

var conflictCandidatePageLimitations = []string{
	"Items are candidates for independent human review, not contradiction verdicts or current-use clearance. Lexical overlap does not prove incompatibility. No items is not proof of no conflict.",
	"Only the lexical route is listed: admitted_lexical covers admitted source_claim and derived_claim nodes, pending_lexical other pending source statement proposals. Same external object, declared slot and direct relation routes are not paged; their matches are attached to items that the lexical route lists. Slot matches use recorded lineage membership only.",
	"Pages follow the database order of the lexical route: shared countable terms descending, then ID. This is not truth confidence and differs from the score order of suggest_intake_conflicts. total counts the route's rows with at least two shared terms in the database count; dropped counts this page's rows that then fail the matcher's two-counted-term rule (lexical_count_rule structural-term-count/v1) and are not listed; returned + dropped is the number of rows this page processed. A page ends before page_size rows, with ended_by_size true and a next_cursor after the last processed row, when the next listed item would make the encoded reply exceed 1 MiB; every page processes at least one row, so a single item larger than that is returned alone.",
	"Each page reads the current state in its own read-only transaction; pages are not one snapshot. An admitted claim's text does not change, so its position is stable, but a claim admitted during paging is seen only if it sorts after the current position, and a pending proposal decided during paging disappears from later pages. Compare governance_revision across pages; whether to read again is the reviewer's decision.",
	"Matching uses at most 256 distinct terms of this proposal; lexical_input_truncated is true when it has more, and the route then lists only claims sharing terms among those 256. A proposal with fewer than two countable terms has an empty, complete route. A cursor belongs to one proposal occurrence and route; any other cursor is rejected. This tool creates no proposal, decision, edge, withdrawal or supersession.",
}

type conflictPageCursor struct {
	Occurrence string `json:"o"`
	Route      string `json:"r"`
	Shared     int    `json:"s"`
	ID         string `json:"i"`
}

func encodeConflictPageCursor(c conflictPageCursor) string {
	raw, _ := json.Marshal(c) // strings and an int always marshal
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeConflictPageCursor(s string, req ConflictCandidatePageRequest) (conflictPageCursor, error) {
	invalid := newDomainError(ErrorInvalidInput, "cursor is not a next_cursor of this proposal occurrence and route")
	if len(s) > conflictPageCursorBytes {
		return conflictPageCursor{}, invalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return conflictPageCursor{}, invalid
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var c conflictPageCursor
	if err := dec.Decode(&c); err != nil || dec.More() {
		return conflictPageCursor{}, invalid
	}
	if c.Occurrence != req.ProposalOccurrenceID || c.Route != req.Route || c.Shared < 2 || !validateEndpointText(c.ID, 512) {
		return conflictPageCursor{}, invalid
	}
	return c, nil
}

func normalizeConflictCandidatePageRequest(req ConflictCandidatePageRequest) (ConflictCandidatePageRequest, *conflictPageCursor, error) {
	if !validateEndpointText(req.ProposalOccurrenceID, 512) {
		return req, nil, newDomainError(ErrorInvalidInput, "persisted proposal occurrence required")
	}
	if req.Route != ConflictRouteAdmittedLexical && req.Route != ConflictRoutePendingLexical {
		return req, nil, newDomainError(ErrorInvalidInput, "route must be admitted_lexical or pending_lexical")
	}
	if req.PageSize == 0 {
		req.PageSize = conflictPageSizeDefault
	}
	if req.PageSize < 1 || req.PageSize > conflictPageSizeMax {
		return req, nil, newDomainError(ErrorInvalidInput, "page_size must be 1..1000")
	}
	if req.Cursor == "" {
		return req, nil, nil
	}
	c, err := decodeConflictPageCursor(req.Cursor, req)
	if err != nil {
		return req, nil, err
	}
	return req, &c, nil
}

// conflictPageSQL lists one page of a lexical route after the cursor position
// and counts the whole route in the same statement. matched selects id and
// shared for every row with at least two shared terms; $8/$9 are the cursor's
// shared count and ID, $4 the row limit. The outer LEFT JOIN returns one row
// with NULL id when the page is empty, so total is always read.
func conflictPageSQL(matched string) string {
	return `WITH m AS MATERIALIZED (` + matched + `), t AS (SELECT count(*)::integer AS total FROM m)
 SELECT p.id, p.shared, t.total FROM t LEFT JOIN LATERAL (
	SELECT m.id, m.shared FROM m WHERE m.shared < $8 OR (m.shared = $8 AND m.id > $9)
	ORDER BY m.shared DESC, m.id LIMIT $4
 ) p ON true
 ORDER BY p.shared DESC, p.id`
}

// The matched sets repeat the WHERE clauses of conflictLexicalRouteSQL and
// pendingConflictLexicalSQL, so a route's rows and order are the same.
var conflictAdmittedPageSQL = conflictPageSQL(`SELECT n.canonical_node_id AS id, lexical.shared
 FROM canonical_graph_nodes n
 CROSS JOIN LATERAL (
	SELECT count(DISTINCT c.term)::integer AS shared
	FROM (` + conflictClaimTermsSQL + `) c
	WHERE c.term = ANY($2::text[])
 ) lexical
 WHERE n.node_kind IN ('source_claim','derived_claim') AND n.canonical_node_id<>$1 AND lexical.shared >= 2`)

var conflictPendingPageSQL = conflictPageSQL(`SELECT p.proposal_occurrence_id AS id, lexical.shared` + pendingConflictJoinSQL + `
 CROSS JOIN LATERAL (
	SELECT count(DISTINCT c.term)::integer AS shared
	FROM (` + conflictTermsSQL(`p.statement_text`) + `) c
	WHERE c.term = ANY($2::text[])
 ) lexical` + pendingConflictWhereSQL + ` AND lexical.shared >= 2`)

// ListIntakeConflictCandidates reads one page of a lexical route in its own
// read-only repeatable-read transaction. Listing is retrieval, never a
// contradiction or use decision.
func ListIntakeConflictCandidates(ctx context.Context, pool *pgxpool.Pool, req ConflictCandidatePageRequest) (ConflictCandidatePage, error) {
	if pool == nil {
		return ConflictCandidatePage{}, newDomainError(ErrorInvalidInput, "postgres pool required")
	}
	req, cursor, err := normalizeConflictCandidatePageRequest(req)
	if err != nil {
		return ConflictCandidatePage{}, err
	}
	var out ConflictCandidatePage
	err = withReadOnlyTx(ctx, pgxDB{pool: pool}, func(tx sqlTx) error {
		var err error
		out, err = loadConflictCandidatePage(ctx, tx, req, cursor)
		return err
	})
	return out, err
}

type conflictPageRow struct {
	id     string
	shared int
}

func loadConflictCandidatePage(ctx context.Context, tx sqlTx, req ConflictCandidatePageRequest, cursor *conflictPageCursor) (ConflictCandidatePage, error) {
	if _, err := tx.exec(ctx, `SET LOCAL row_security=off`); err != nil {
		return ConflictCandidatePage{}, err
	}
	p, err := getProposalByOccurrenceID(ctx, tx, req.ProposalOccurrenceID)
	if err != nil {
		return ConflictCandidatePage{}, err
	}
	if p.ProposalKind != ProposalKindStatement || p.ExtractionAttemptStatus != attemptStatusSucceeded {
		return ConflictCandidatePage{}, newDomainError(ErrorInvalidInput, "successful grounded statement proposal required")
	}
	out := ConflictCandidatePage{Contract: ConflictCandidatePagesV1, Limitations: conflictCandidatePageLimitations}
	if req.Route == ConflictRouteAdmittedLexical {
		out.Items = []ConflictSuggestion{}
	} else {
		out.Items = []PendingConflictSuggestion{}
	}
	if err := tx.queryRow(ctx, `SELECT store_id,revision FROM evidence_governance_head WHERE singleton`).Scan(&out.StoreID, &out.GovernanceRevision); err != nil {
		return ConflictCandidatePage{}, err
	}
	terms, cut := conflictTerms(p.StatementText)
	out.LexicalInputTruncated = cut
	sorted, from, to := conflictLexicalArgs(terms)
	if len(sorted) < 2 {
		out.Complete = true
		return out, nil
	}
	after := conflictPageCursor{Shared: math.MaxInt32}
	if cursor != nil {
		after = *cursor
	}
	query, exclude := conflictAdmittedPageSQL, p.CanonicalRef
	if req.Route == ConflictRoutePendingLexical {
		query, exclude = conflictPendingPageSQL, p.ProposalOccurrenceID
	}
	rows, err := tx.query(ctx, query, exclude, sorted, multisurfaceHanPattern(), req.PageSize+1, conflictWordSeparatorPattern(), from, to, after.Shared, after.ID)
	if err != nil {
		return ConflictCandidatePage{}, err
	}
	page := []conflictPageRow{}
	for rows.Next() {
		var id *string
		var shared *int
		if err := rows.Scan(&id, &shared, &out.Total); err != nil {
			rows.Close()
			return ConflictCandidatePage{}, err
		}
		if id != nil {
			page = append(page, conflictPageRow{id: *id, shared: *shared})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return ConflictCandidatePage{}, err
	}
	more := len(page) > req.PageSize
	if more {
		page = page[:req.PageSize]
	}
	ids := make([]string, len(page))
	for i, r := range page {
		ids[i] = r.id
	}
	var processed int
	if req.Route == ConflictRouteAdmittedLexical {
		results, err := matchAdmittedConflictPage(ctx, tx, p, terms, ids)
		if err != nil {
			return ConflictCandidatePage{}, err
		}
		var items []ConflictSuggestion
		items, processed, out.EndedBySize = fitConflictPage(out, req, page, results)
		out.Items, out.Returned = items, len(items)
	} else {
		results, err := matchPendingConflictPage(ctx, tx, p, terms, ids)
		if err != nil {
			return ConflictCandidatePage{}, err
		}
		var items []PendingConflictSuggestion
		items, processed, out.EndedBySize = fitConflictPage(out, req, page, results)
		out.Items, out.Returned = items, len(items)
	}
	out.Dropped = processed - out.Returned
	if more || out.EndedBySize {
		last := page[processed-1]
		out.NextCursor = encodeConflictPageCursor(conflictPageCursor{Occurrence: req.ProposalOccurrenceID, Route: req.Route, Shared: last.shared, ID: last.id})
	}
	out.Complete = out.NextCursor == ""
	return out, nil
}

// fitConflictPage keeps rows in page order while the encoded page stays within
// conflictPageMaxBytes. results[i] is nil for a dropped row. It returns the
// listed items, how many rows were processed and whether the budget ended the
// page early. At least one row is always processed, so paging advances even
// when a single item exceeds the budget. The estimate encodes the page with no
// items, the largest possible counts and a cursor for the longest row ID, then
// adds each item's encoding and separator, so it never undercounts.
func fitConflictPage[T any](out ConflictCandidatePage, req ConflictCandidatePageRequest, page []conflictPageRow, results []*T) ([]T, int, bool) {
	items := []T{}
	if len(page) == 0 {
		return items, 0, false
	}
	longest := ""
	for _, r := range page {
		if len(r.id) > len(longest) {
			longest = r.id
		}
	}
	// false encodes longer than true, and an omitted cursor shorter than one.
	out.Items, out.Returned, out.Dropped, out.EndedBySize, out.Complete = []T{}, conflictPageSizeMax, conflictPageSizeMax, false, false
	out.NextCursor = encodeConflictPageCursor(conflictPageCursor{Occurrence: req.ProposalOccurrenceID, Route: req.Route, Shared: math.MaxInt32, ID: longest})
	base, _ := json.Marshal(out) // strings, numbers and bools always marshal
	used := len(base)
	for i, r := range results {
		if r == nil {
			continue
		}
		encoded, _ := json.Marshal(*r) // suggestion fields always marshal
		need := len(encoded)
		if len(items) > 0 {
			need++
		}
		if i > 0 && used+need > conflictPageMaxBytes {
			return items, i, true
		}
		items = append(items, *r)
		used += need
	}
	return items, len(results), false
}

func hasLexicalOverlap(matches []ConflictMatch) bool {
	return slices.ContainsFunc(matches, func(m ConflictMatch) bool { return m.Kind == "lexical_overlap" })
}

// matchAdmittedConflictPage attaches every matching basis to the page's
// admitted claims. The result is aligned with ids; an entry is nil when the
// claim fails the lexical rule or is not loaded.
func matchAdmittedConflictPage(ctx context.Context, tx sqlTx, p ProposalQueryResult, terms map[string]bool, ids []string) ([]*ConflictSuggestion, error) {
	items := make([]*ConflictSuggestion, len(ids))
	if len(ids) == 0 {
		return items, nil
	}
	anchor := p.CanonicalRef
	obj, objectOK := conflictObjectIdentity(p.OriginMetadata)
	anchorMembership, _, err := loadConflictMemberships(ctx, tx, []string{anchor})
	if err != nil {
		return nil, err
	}
	slots, slotBasis := map[string]bool{}, "unavailable"
	for _, key := range anchorMembership[anchor] {
		slots[key], slotBasis = true, "recorded_membership"
	}
	relations, _, err := loadConflictRelations(ctx, tx, anchor)
	if err != nil {
		return nil, err
	}
	candidates, err := loadConflictCandidates(ctx, tx, anchor, ids)
	if err != nil {
		return nil, err
	}
	membership, _, err := loadConflictMemberships(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	byID := map[string]ConflictSuggestion{}
	for _, c := range candidates {
		byID[c.CanonicalID] = c
	}
	matcher := conflictClaimMatcher{statement: p.StatementText, terms: terms, object: obj, objectOK: objectOK, slots: slots, slotBasis: slotBasis, relations: relations}
	for i, id := range ids {
		c, ok := byID[id]
		if !ok {
			continue
		}
		matcher.match(&c, membership[id])
		if hasLexicalOverlap(c.Matches) {
			items[i] = &c
		}
	}
	return items, nil
}

// matchPendingConflictPage is matchAdmittedConflictPage for pending proposals.
func matchPendingConflictPage(ctx context.Context, tx sqlTx, p ProposalQueryResult, terms map[string]bool, ids []string) ([]*PendingConflictSuggestion, error) {
	items := make([]*PendingConflictSuggestion, len(ids))
	if len(ids) == 0 {
		return items, nil
	}
	obj, objectOK := conflictObjectIdentity(p.OriginMetadata)
	candidates, err := loadPendingConflictCandidates(ctx, tx, p.ProposalOccurrenceID, ids)
	if err != nil {
		return nil, err
	}
	byID := map[string]PendingConflictSuggestion{}
	for _, c := range candidates {
		byID[c.ProposalOccurrenceID] = c
	}
	for i, id := range ids {
		c, ok := byID[id]
		if !ok {
			continue
		}
		matchPendingConflict(&c, p.StatementText, terms, obj, objectOK)
		if hasLexicalOverlap(c.Matches) {
			items[i] = &c
		}
	}
	return items, nil
}
