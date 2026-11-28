-- English stemming that keeps every word. PostgreSQL's english configuration
-- drops stop words such as not, only, before, after and should, which changes
-- what a statement claims. Snowball without a StopWords file needs no server
-- file and no word list.
CREATE TEXT SEARCH DICTIONARY ahe_english_all_words_stem (TEMPLATE = snowball, Language = english);

CREATE TEXT SEARCH CONFIGURATION ahe_english_all_words (COPY = english);

ALTER TEXT SEARCH CONFIGURATION ahe_english_all_words
    ALTER MAPPING FOR asciiword, asciihword, hword_asciipart, word, hword, hword_part
    WITH ahe_english_all_words_stem;

CREATE INDEX proposal_occurrences_statement_english_all_words_search_idx
    ON proposal_occurrences
    USING GIN (to_tsvector('ahe_english_all_words', statement_text));

-- No query uses PostgreSQL english any more; stop maintaining its index.
DROP INDEX proposal_occurrences_statement_english_search_idx;
