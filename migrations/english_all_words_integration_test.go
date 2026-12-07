//go:build integration

package migrations

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

const englishAllWordsMigration = "000063_evidence_query_english_all_words.up.sql"

func rollbackEnglishAllWordsMigrationForTest(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	rollbackContradictionEdgeForTest(t, ctx, pool)
	down, err := os.ReadFile("000063_evidence_query_english_all_words.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(down)); err != nil {
		t.Fatalf("apply migration63 down: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM schema_migrations WHERE migration_name=$1`, englishAllWordsMigration); err != nil {
		t.Fatalf("remove migration63 test ledger: %v", err)
	}
}

// Migration 63 keeps English stop words, replaces the english statement index
// and rolls back cleanly.
func TestIntegrationEnglishAllWordsMigrationRoundTrip(t *testing.T) {
	ctx, pool := migrationTestPool(t)
	if _, err := ApplyUp(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var lexemes []string
	if err := pool.QueryRow(ctx, `SELECT tsvector_to_array(to_tsvector('ahe_english_all_words', 'Refunds must not be completed'))`).Scan(&lexemes); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"refund": true, "must": true, "not": true, "be": true, "complet": true}
	if len(lexemes) != len(want) {
		t.Fatalf("lexemes %v", lexemes)
	}
	for _, l := range lexemes {
		if !want[l] {
			t.Fatalf("lexemes %v", lexemes)
		}
	}
	assertEnglishIndexes := func(oldWant, newWant bool) {
		t.Helper()
		for name, want := range map[string]bool{"proposal_occurrences_statement_english_search_idx": oldWant, "proposal_occurrences_statement_english_all_words_search_idx": newWant} {
			var exists bool
			if err := pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, name).Scan(&exists); err != nil || exists != want {
				t.Fatalf("index %s exists=%v, want %v (%v)", name, exists, want, err)
			}
		}
	}
	assertEnglishIndexes(false, true)
	rollbackEnglishAllWordsMigrationForTest(t, ctx, pool)
	assertEnglishIndexes(true, false)
	var configs int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_ts_config WHERE cfgname='ahe_english_all_words'`).Scan(&configs); err != nil || configs != 0 {
		t.Fatalf("configuration left after down: %d %v", configs, err)
	}
	if _, err := ApplyUp(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if status, err := VerifyCurrent(ctx, pool); err != nil || status.AppliedMigrations != 67 || status.LatestMigration != initialRegistrationWithdrawnMigration {
		t.Fatalf("reapplied migration63 readiness = %+v, %v", status, err)
	}
}
