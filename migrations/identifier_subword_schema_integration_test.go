//go:build integration

package migrations

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidenceingestion"
	"github.com/jackc/pgx/v5/pgxpool"
)

// identifierSubwordMigration is migration 66: an expression index only.
const identifierSubwordMigration = "000066_identifier_subword_search.up.sql"

// rollbackIdentifierSubwordForTest removes migrations 67 and 66 so a test can
// roll back earlier ones; the ledger must stay a prefix of the embedded list.
func rollbackIdentifierSubwordForTest(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	rollbackInitialRegistrationWithdrawnForTest(t, ctx, pool)
	down, err := os.ReadFile("000066_identifier_subword_search.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(down)); err != nil {
		t.Fatalf("apply migration66 down: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM schema_migrations WHERE migration_name=$1`, identifierSubwordMigration); err != nil {
		t.Fatalf("remove migration66 test ledger: %v", err)
	}
}

// T10: a database at schema 65 that already holds a sentence becomes searchable by its
// identifier subwords after migration 66, no row is rewritten, the new index is used by
// the expression the search runs, and the down migration removes only that index.
func TestIntegrationIdentifierSubwordMigrationKeepsOldData(t *testing.T) {
	ctx, pool, schema := migrationTestPoolWithMaxConns(t, 1)
	applyMigrationsThrough(t, ctx, pool, "000065_initial_lineage_registration_v2.up.sql")
	input := ordinaryFenceSourceInput()
	stored, err := evidenceingestion.IngestManualText(ctx, pool, input, evidenceingestion.FrozenExtractorOutput{
		Proposals: []evidenceingestion.ExtractorProposalOutput{{ProposalLocalID: "old-1", StatementText: "Call getAaaBbbCcc before every refund.", EvidenceRefs: []string{"span:S1"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	before := ordinaryFenceRows(t, ctx, pool)
	if changed, err := ApplyUpInSchema(ctx, pool, schema); err != nil || !changed {
		t.Fatalf("upgrade66: changed=%v err=%v", changed, err)
	}
	if status, err := VerifyCurrentInSchema(ctx, pool, schema); err != nil || status.AppliedMigrations != 67 || status.LatestMigration != initialRegistrationWithdrawnMigration {
		t.Fatalf("schema 66 readiness: %+v %v", status, err)
	}
	after := ordinaryFenceRows(t, ctx, pool)
	for table, rows := range before {
		if table != "schema_migrations" && !reflect.DeepEqual(rows, after[table]) {
			t.Fatalf("migration66 rewrote %s", table)
		}
	}
	result, err := evidenceingestion.SearchProposalRecordsPage(ctx, pool, evidenceingestion.ProposalSearchInput{
		Query: "AaaBbbCcc", ProposalListInput: evidenceingestion.ProposalListInput{AdmissionOutcome: "pending", Limit: 10},
	})
	if err != nil || len(result.Matches) != 0 || len(result.IdentifierCandidates.Candidates) != 1 ||
		result.IdentifierCandidates.Candidates[0].Record.ProposalOccurrenceID != stored.ProposalOccurrenceID ||
		result.IdentifierCandidates.Candidates[0].Record.StatementText != "Call getAaaBbbCcc before every refund." {
		t.Fatalf("old sentence not found as an identifier candidate: %+v %v", result, err)
	}

	var definition string
	if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname=$1 AND indexname='proposal_occurrences_statement_identifier_subword_search_idx'`, schema).Scan(&definition); err != nil || !strings.Contains(definition, "USING gin") {
		t.Fatalf("migration 66 index: %q %v", definition, err)
	}
	rollbackIdentifierSubwordForTest(t, ctx, pool)
	var remaining int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_indexes WHERE schemaname=$1 AND indexname='proposal_occurrences_statement_identifier_subword_search_idx'`, schema).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("down migration left the index: %d %v", remaining, err)
	}
	if _, err := VerifyCurrentInSchema(ctx, pool, schema); !errors.Is(err, ErrSchemaNotCurrent) {
		t.Fatalf("schema 65 accepted by the schema 67 binary: %v", err)
	}
	if changed, err := ApplyUpInSchema(ctx, pool, schema); err != nil || !changed {
		t.Fatalf("re-upgrade66: changed=%v err=%v", changed, err)
	}
}
