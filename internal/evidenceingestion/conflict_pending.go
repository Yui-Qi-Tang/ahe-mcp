package evidenceingestion

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
)

// Pending candidates are other undecided statement proposals from successful
// source extraction, with the same source-statement test as migration 51.
// Repository runs have no source snapshot and are excluded by the join.
const pendingConflictJoinSQL = ` FROM proposal_occurrences p JOIN extraction_attempts a USING(extraction_attempt_id)
 JOIN extraction_runs r USING(extraction_run_id) JOIN source_snapshots s ON s.source_snapshot_id=r.source_snapshot_id`

const pendingConflictWhereSQL = ` WHERE p.admission_outcome='pending' AND p.proposal_kind='statement' AND a.status='succeeded'
	AND NOT (p.proposed_payload ?| ARRAY['code_fact','code_relation','canonical_contradiction'])
	AND p.proposal_occurrence_id<>$1`

// pendingConflictLexicalSQL takes the same parameters as conflictLexicalRouteSQL.
var pendingConflictLexicalSQL = `SELECT p.proposal_occurrence_id` + pendingConflictJoinSQL + `
 CROSS JOIN LATERAL (
	SELECT count(DISTINCT c.term)::integer AS shared
	FROM (` + conflictTermsSQL(`p.statement_text`) + `) c
	WHERE c.term = ANY($2::text[])
 ) lexical` + pendingConflictWhereSQL + ` AND lexical.shared >= 2
 ORDER BY lexical.shared DESC, p.proposal_occurrence_id
 LIMIT $4`

const pendingConflictObjectSQL = `SELECT p.proposal_occurrence_id` + pendingConflictJoinSQL + pendingConflictWhereSQL + `
	AND s.origin_metadata->>$2=$3 AND s.origin_metadata->>$4=$5 AND s.origin_metadata->>$6=$7 AND s.origin_metadata->>$8=$9
 ORDER BY p.proposal_occurrence_id
 LIMIT $10`

const pendingConflictLoadSQL = `SELECT p.proposal_occurrence_id,p.statement_text,s.source_snapshot_id,s.origin_metadata` + pendingConflictJoinSQL + pendingConflictWhereSQL + `
	AND p.proposal_occurrence_id=ANY($2::text[])
 ORDER BY p.proposal_occurrence_id`

// loadPendingConflictSuggestions selects pending proposals by lexical overlap
// and same external object, then matches and ranks them like admitted claims.
func loadPendingConflictSuggestions(ctx context.Context, tx sqlTx, occurrenceID, statement string, terms map[string]bool, obj map[string]string, objectOK bool, req ConflictSuggestionRequest, coverage *PendingConflictCoverage) ([]PendingConflictSuggestion, error) {
	coverage.SelectionMethod = ConflictSelectionRoutedV1
	selected := map[string]bool{}
	var err error
	if sorted, from, to := conflictLexicalArgs(terms); len(sorted) >= 2 {
		coverage.LexicalSelected, coverage.LexicalTruncated, err = selectConflictRoute(ctx, tx, req.ScanLimit, selected, pendingConflictLexicalSQL,
			occurrenceID, sorted, multisurfaceHanPattern(), req.ScanLimit+1, conflictWordSeparatorPattern(), from, to)
		if err != nil {
			return nil, err
		}
	}
	if objectOK {
		coverage.ObjectSelected, coverage.ObjectTruncated, err = selectConflictRoute(ctx, tx, req.ScanLimit, selected, pendingConflictObjectSQL, occurrenceID,
			externalSourceOriginSystemKey, obj["source_system"],
			externalSourceOriginNamespaceKey, obj["source_namespace"],
			externalSourceOriginObjectTypeKey, obj["object_type"],
			externalSourceOriginObjectIDKey, obj["object_id"],
			req.ScanLimit+1)
		if err != nil {
			return nil, err
		}
	}
	coverage.ScanTruncated = coverage.LexicalTruncated || coverage.ObjectTruncated
	out := []PendingConflictSuggestion{}
	if len(selected) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(selected))
	for id := range selected {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	candidates, err := loadPendingConflictCandidates(ctx, tx, occurrenceID, ids)
	if err != nil {
		return nil, err
	}
	scores := map[string]int{}
	for _, c := range candidates {
		coverage.ScannedProposals++
		score, cut := matchPendingConflict(&c, statement, terms, obj, objectOK)
		if cut {
			coverage.LexicalCandidatesTruncated++
		}
		if len(c.Matches) > 0 {
			out = append(out, c)
			scores[c.ProposalOccurrenceID] = score
		}
	}
	slices.SortFunc(out, func(a, b PendingConflictSuggestion) int {
		if scores[a.ProposalOccurrenceID] != scores[b.ProposalOccurrenceID] {
			return scores[b.ProposalOccurrenceID] - scores[a.ProposalOccurrenceID]
		}
		return strings.Compare(a.ProposalOccurrenceID, b.ProposalOccurrenceID)
	})
	coverage.MatchedProposals = len(out)
	if len(out) > req.Limit {
		coverage.ResultsTruncated = true
		out = out[:req.Limit]
	}
	coverage.ReturnedProposals = len(out)
	return out, nil
}

// matchPendingConflict appends every matching basis of a pending proposal to
// c.Matches and returns its ranking score and whether its vocabulary was capped.
func matchPendingConflict(c *PendingConflictSuggestion, statement string, terms map[string]bool, obj map[string]string, objectOK bool) (int, bool) {
	score := 0
	if objectOK && sameConflictObject(obj, c.SourceIdentity) {
		c.Matches = append(c.Matches, ConflictMatch{Kind: "same_external_object", Basis: obj})
		score += 100
	}
	lexical, ok, cut := conflictLexicalMatch(statement, terms, c.Statement)
	if ok {
		c.Matches = append(c.Matches, lexical)
		score += min(lexical.CountedTerms, 20)
	}
	return score, cut
}

// loadPendingConflictCandidates loads the listed pending proposals that are
// still pending statement proposals, ordered by occurrence ID, without matches.
func loadPendingConflictCandidates(ctx context.Context, tx sqlTx, occurrenceID string, ids []string) ([]PendingConflictSuggestion, error) {
	rows, err := tx.query(ctx, pendingConflictLoadSQL, occurrenceID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PendingConflictSuggestion{}
	for rows.Next() {
		var c PendingConflictSuggestion
		var meta []byte
		if err := rows.Scan(&c.ProposalOccurrenceID, &c.Statement, &c.SourceSnapshotID, &meta); err != nil {
			return nil, err
		}
		var origin map[string]string
		if err := json.Unmarshal(meta, &origin); err != nil {
			return nil, err
		}
		c.SourceIdentity, _ = conflictObjectIdentity(origin)
		c.Matches = []ConflictMatch{}
		out = append(out, c)
	}
	return out, rows.Err()
}
