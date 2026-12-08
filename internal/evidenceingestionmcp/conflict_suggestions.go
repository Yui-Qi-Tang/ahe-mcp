package evidenceingestionmcp

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidenceingestion"
)

const ToolSuggestIntakeConflicts = "suggest_intake_conflicts"
const SuggestIntakeConflictsDescription = "Read bounded conflict candidates for one persisted grounded statement proposal, from exact external object/declared slot identity, actual direct contradiction/supersession edges and lexical overlap. Returns candidate claim/source coordinates, matching basis, scan and return limits, truncation and snapshot identity. Optional basis is a caller-declared retrieval hint, never a binding or admission. pending_suggestions separately lists other pending source statement proposals by lexical overlap and same object; they are unreviewed review context, not evidence, and limit/scan_limit apply to each list. No suggestions does not prove no conflict; overlap is not a contradiction verdict. Read-only: never admit, withdraw, supersede or choose truth."

const ToolListIntakeConflictCandidates = "list_intake_conflict_candidates"
const ListIntakeConflictCandidatesDescription = "List the lexical route of suggest_intake_conflicts page by page until complete, for one persisted grounded statement proposal. route admitted_lexical lists admitted source/derived claims and pending_lexical other pending source statement proposals with at least two shared terms, in database order (shared terms descending, then ID), page_size 1-1000 (default 100); a page ends early with ended_by_size when the encoded reply would exceed 1 MiB, and always processes at least one row. Pass next_cursor back unchanged for the next page; a cursor of another proposal or route is rejected. Each item carries the same matches as suggest_intake_conflicts; rows that fail the matcher's two-counted-term rule are only counted as dropped. total counts the route's rows and lexical_input_truncated marks a proposal over 256 terms (only the first 256 are used); each page reads current state and returns governance_revision, so pages are not one snapshot. Object, slot and relation routes are not paged. Listing is not a contradiction verdict and no items is not proof of no conflict. Read-only: never admit, withdraw, supersede or choose truth."

type conflictSuggestionCore interface {
	SuggestIntakeConflicts(context.Context, evidenceingestion.ConflictSuggestionRequest) (evidenceingestion.ConflictSuggestionResult, error)
	ListIntakeConflictCandidates(context.Context, evidenceingestion.ConflictCandidatePageRequest) (evidenceingestion.ConflictCandidatePage, error)
}

func (p postgresCore) SuggestIntakeConflicts(ctx context.Context, r evidenceingestion.ConflictSuggestionRequest) (evidenceingestion.ConflictSuggestionResult, error) {
	return evidenceingestion.SuggestIntakeConflicts(ctx, p.pool, r)
}
func (p postgresCore) ListIntakeConflictCandidates(ctx context.Context, r evidenceingestion.ConflictCandidatePageRequest) (evidenceingestion.ConflictCandidatePage, error) {
	return evidenceingestion.ListIntakeConflictCandidates(ctx, p.pool, r)
}
func (s *Server) listIntakeConflictCandidates(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	if s == nil || s.conflictSuggestions == nil {
		return nil, errors.New("conflict suggestion reader unavailable")
	}
	var req evidenceingestion.ConflictCandidatePageRequest
	if err := decodeBoundedReviewRequest(args, &req, "intake conflict candidate page"); err != nil {
		return nil, err
	}
	value, err := s.conflictSuggestions.ListIntakeConflictCandidates(ctx, req)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
func ConflictCandidatePageSchema() map[string]any {
	return map[string]any{"type": "object", "additionalProperties": false, "required": []string{"proposal_occurrence_id", "route"}, "properties": map[string]any{
		"proposal_occurrence_id": map[string]any{"type": "string", "minLength": 1, "maxLength": 512},
		"route":                  map[string]any{"type": "string", "enum": []string{evidenceingestion.ConflictRouteAdmittedLexical, evidenceingestion.ConflictRoutePendingLexical}},
		"cursor":                 map[string]any{"type": "string", "minLength": 1, "maxLength": 2048, "description": "A previous page's next_cursor, unchanged; omit for the first page."},
		"page_size":              map[string]any{"type": "integer", "minimum": 1, "maximum": 1000, "description": "Maximum database rows on this page; default 100. The page may end earlier to keep the reply within 1 MiB."},
	}}
}
func (s *Server) suggestIntakeConflicts(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	if s == nil || s.conflictSuggestions == nil {
		return nil, errors.New("conflict suggestion reader unavailable")
	}
	var req evidenceingestion.ConflictSuggestionRequest
	if err := decodeBoundedReviewRequest(args, &req, "intake conflict suggestions"); err != nil {
		return nil, err
	}
	value, err := s.conflictSuggestions.SuggestIntakeConflicts(ctx, req)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
func ConflictSuggestionSchema() map[string]any {
	text := func(n int) map[string]any { return map[string]any{"type": "string", "minLength": 1, "maxLength": n} }
	return map[string]any{"type": "object", "additionalProperties": false, "required": []string{"proposal_occurrence_id"}, "properties": map[string]any{
		"proposal_occurrence_id": text(512), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "description": "Maximum returned candidates; default 20."}, "scan_limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 1000, "description": "Maximum claims each match route selects; default 1000."},
		"basis": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"source_system", "source_namespace", "object_type", "object_id", "slot_kind", "slot_id"}, "properties": map[string]any{"source_system": text(64), "source_namespace": text(200), "object_type": text(100), "object_id": text(500), "slot_kind": text(100), "slot_id": text(500)}},
	}}
}
