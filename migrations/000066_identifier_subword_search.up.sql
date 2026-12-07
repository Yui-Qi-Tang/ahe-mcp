-- Identifier subword search (issue #40). search_evidence_records lists, apart from its
-- exact matches, sentences whose identifiers contain the query as adjacent ASCII subwords
-- (getAaaBbbCcc -> get aaa bbb ccc). The split is only used for matching; statement_text
-- is never changed. The expression uses built-in functions only, so no function privilege
-- changes and role policy stays v13. It must equal identifierSubwordExpression in
-- internal/evidenceingestion/query_identifier_subword.go, or the index is not used.
CREATE INDEX proposal_occurrences_statement_identifier_subword_search_idx
    ON proposal_occurrences
    USING GIN (to_tsvector('simple', lower(regexp_replace(regexp_replace(regexp_replace(statement_text, '[^A-Za-z0-9]+', ' ', 'g'), '([A-Z]+)([A-Z][a-z])', '\1 \2', 'g'), '([a-z0-9])([A-Z])', '\1 \2', 'g'))));
