package evidenceingestion

import (
	"context"
	"fmt"
	"strings"
)

const (
	// IdentifierSubwordSkipNoSubwords is the SkippedReason of a query without any ASCII subword.
	IdentifierSubwordSkipNoSubwords = "query_has_no_ascii_subwords"
	// IdentifierSubwordLimitation is returned with every candidate set.
	IdentifierSubwordLimitation = "Identifier candidates were found by splitting ASCII identifiers at case changes and non-alphanumeric characters and matching adjacent subwords. They are not exact matches. Their order does not show reliability, and finding none does not show that the text is absent."
)

// IdentifierSubwordCandidates holds sentences that contain the query only as adjacent
// subwords. It never contains an exact match, including exact matches cut off by Limit.
type IdentifierSubwordCandidates struct {
	Candidates []IdentifierSubwordCandidate
	Limit      int
	Truncated  bool
	Limitation string
}

// IdentifierSubwordCandidate pairs one record with the subword phrases (one per query
// term) that matched in it.
type IdentifierSubwordCandidate struct {
	Record         ProposalQueryResult
	Rank           float64
	SubwordPhrases [][]string
}

// identifierCandidateFromSQL and identifierCandidateFilterSQL (parameters $2 to $8) copy the
// joins and filters of the exact query in query_records.go, so candidates use the same scope.
// They are copies, not shared constants, because the exact query's SQL must stay one source
// literal (frozen plan tests parse it); TestIdentifierCandidateScopeMatchesExactQuery fails
// when the two drift apart.
const identifierCandidateFromSQL = `FROM proposal_occurrences po
		JOIN extraction_attempts ea ON ea.extraction_attempt_id = po.extraction_attempt_id
		JOIN extraction_runs er ON er.extraction_run_id = ea.extraction_run_id
		LEFT JOIN source_snapshots ss ON ss.source_snapshot_id = er.source_snapshot_id
		LEFT JOIN repository_snapshots rs ON rs.repository_snapshot_id = er.repository_snapshot_id
		LEFT JOIN repository_source_generations rsg ON rsg.proposal_batch_id = po.proposal_batch_id
		LEFT JOIN repository_source_heads rsh
			ON rsh.repo_id = rsg.repo_id
			AND rsh.extractor_name = rsg.extractor_name
			AND rsh.active_generation_id = rsg.source_generation_id`

const identifierCandidateFilterSQL = `AND ($2 = '' OR ss.source_snapshot_id = $2)
			AND ($3 = '' OR rs.repository_snapshot_id = $3)
			AND ($4 = '' OR ss.source_id = $4)
			AND ($5 = '' OR ss.source_version = $5)
			AND ($6 = '' OR po.admission_outcome = $6 OR ($6 = 'not_pending' AND (po.admission_outcome <> 'pending' OR er.repository_snapshot_id IS NOT NULL)))
			AND ($7 = '' OR rsg.source_generation_id = $7)
			AND (
				$8 = 'all'
				OR ($8 = 'active' AND (er.repository_snapshot_id IS NULL OR rsh.active_generation_id IS NOT NULL))
				OR ($8 = 'historical' AND er.repository_snapshot_id IS NOT NULL AND rsg.source_generation_id IS NOT NULL AND rsh.active_generation_id IS NULL)
			)`

// identifierSubwordExpression is the match-only split of operand: every run of characters
// outside [A-Za-z0-9] becomes a separator, text is cut at lower-or-digit followed by upper
// (aB, 9C) and before the last capital of an acronym (ABc), letters stay joined to digits,
// and the result is lower case. Built-in functions only, and identical to migration 66.
func identifierSubwordExpression(operand string) string {
	return "lower(regexp_replace(regexp_replace(regexp_replace(" + operand +
		", '[^A-Za-z0-9]+', ' ', 'g'), '([A-Z]+)([A-Z][a-z])', '\\1 \\2', 'g'), '([a-z0-9])([A-Z])', '\\1 \\2', 'g'))"
}

// identifierSubwordPhrases splits every whitespace-separated query term with the same
// expression as the index and drops terms without any subword.
func identifierSubwordPhrases(ctx context.Context, db sqlQueryer, query string) ([][]string, error) {
	var splits []string
	err := db.queryRow(ctx, `
		SELECT COALESCE(array_agg(`+identifierSubwordExpression("t.term")+` ORDER BY t.ord), '{}')
		FROM unnest($1::text[]) WITH ORDINALITY AS t(term, ord)
	`, strings.Fields(query)).Scan(&splits)
	if err != nil {
		return nil, fmt.Errorf("splitting identifier query: %w", err)
	}
	phrases := make([][]string, 0, len(splits))
	for _, split := range splits {
		if words := strings.Fields(split); len(words) > 0 {
			phrases = append(phrases, words)
		}
	}
	return phrases, nil
}

// searchIdentifierSubwordCandidates runs the identifier subword route in the caller's
// transaction. The filters are those of the exact query, and every sentence the exact
// query matches (not only the returned page) is excluded.
func searchIdentifierSubwordCandidates(ctx context.Context, db sqlQueryer, input ProposalSearchInput) (IdentifierSubwordCandidates, EvidenceQueryAttempt, error) {
	set := IdentifierSubwordCandidates{Candidates: []IdentifierSubwordCandidate{}, Limit: input.Limit, Limitation: IdentifierSubwordLimitation}
	phrases, err := identifierSubwordPhrases(ctx, db, input.Query)
	if err != nil {
		return set, EvidenceQueryAttempt{}, err
	}
	if len(phrases) == 0 {
		attempt := newEvidenceQueryAttempt(EvidenceQueryStrategyIdentifierSubword, "simple", "", []string{}, 0, false)
		attempt.SkippedReason = IdentifierSubwordSkipNoSubwords
		return set, attempt, nil
	}

	// $1..$9 are the exact query's parameters; each phrase is $10 and up.
	args := []any{input.Query, input.SourceSnapshotID, input.RepositorySnapshotID, input.SourceID, input.SourceVersion,
		input.AdmissionOutcome, input.SourceGenerationID, input.LifecycleScope, input.Limit + 1}
	words := []string{}
	phraseArgs := make([]any, 0, len(phrases))
	for _, phrase := range phrases {
		phraseArgs = append(phraseArgs, strings.Join(phrase, " "))
		words = append(words, phrase...)
	}
	args = append(args, phraseArgs...)
	subwordQuery := identifierSubwordTSQuery(10, len(phrases))
	var compiled string
	if err := db.queryRow(ctx, `SELECT `+identifierSubwordTSQuery(1, len(phrases))+`::text`, phraseArgs...).Scan(&compiled); err != nil {
		return set, EvidenceQueryAttempt{}, fmt.Errorf("compiling identifier subword query: %w", err)
	}

	statementVector := "to_tsvector('simple', " + identifierSubwordExpression("po.statement_text") + ")"
	rows, err := db.query(ctx, `
		SELECT po.proposal_occurrence_id, ts_rank_cd(`+statementVector+`, `+subwordQuery+`)::double precision
		`+identifierCandidateFromSQL+`
		WHERE `+statementVector+` @@ `+subwordQuery+`
			AND NOT (to_tsvector('simple', po.statement_text) @@ plainto_tsquery('simple', $1))
			`+identifierCandidateFilterSQL+`
		ORDER BY ts_rank_cd(`+statementVector+`, `+subwordQuery+`) DESC, po.created_at DESC, po.proposal_occurrence_id
		LIMIT $9
	`, args...)
	if err != nil {
		return set, EvidenceQueryAttempt{}, fmt.Errorf("searching identifier subword candidates: %w", err)
	}
	found, err := collectProposalSearchResults(ctx, db, rows)
	if err != nil {
		return set, EvidenceQueryAttempt{}, err
	}
	attempt := newEvidenceQueryAttempt(EvidenceQueryStrategyIdentifierSubword, "simple", compiled, words, len(found), len(found) > input.Limit)
	if set.Truncated = len(found) > input.Limit; set.Truncated {
		found = found[:input.Limit]
	}
	for _, match := range found {
		set.Candidates = append(set.Candidates, IdentifierSubwordCandidate{Record: match.Record, Rank: match.Rank, SubwordPhrases: phrases})
	}
	return set, attempt, nil
}

// identifierSubwordTSQuery requires every phrase, each as adjacent ordered words; the
// phrases are parameters first, first+1, and so on.
func identifierSubwordTSQuery(first, phrases int) string {
	parts := make([]string, 0, phrases)
	for i := 0; i < phrases; i++ {
		parts = append(parts, fmt.Sprintf("phraseto_tsquery('simple', $%d)", first+i))
	}
	return "(" + strings.Join(parts, " && ") + ")"
}
