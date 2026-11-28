CREATE INDEX proposal_occurrences_statement_english_search_idx
    ON proposal_occurrences
    USING GIN (to_tsvector('english', statement_text));
DROP INDEX proposal_occurrences_statement_english_all_words_search_idx;
DROP TEXT SEARCH CONFIGURATION ahe_english_all_words;
DROP TEXT SEARCH DICTIONARY ahe_english_all_words_stem;
