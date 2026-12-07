//go:build integration

package migrations

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func rollbackInitialRegistrationV2ForTest(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	rollbackIdentifierSubwordForTest(t, ctx, pool)
	down, err := os.ReadFile("000065_initial_lineage_registration_v2.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(down)); err != nil {
		t.Fatalf("apply migration65 down: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM schema_migrations WHERE migration_name=$1`, initialRegistrationV2Migration); err != nil {
		t.Fatalf("remove migration65 test ledger: %v", err)
	}
}

// Migration 65's function must stay intact; the registration trigger itself
// belongs to migration 67 since issue #37 (see its qualification test).
func TestIntegrationInitialRegistrationV2Qualification(t *testing.T) {
	ctx, pool := migrationTestPool(t)
	if _, err := ApplyUp(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyCurrent(ctx, pool); err != nil {
		t.Fatal("current registration v2 schema", err)
	}
	for name, q := range map[string]string{
		"function body":  `CREATE OR REPLACE FUNCTION canonical_initial_lineage_registration_apply_v2() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET row_security=off AS $$ BEGIN RETURN NEW; END $$`,
		"public execute": `GRANT EXECUTE ON FUNCTION canonical_initial_lineage_registration_apply_v2() TO PUBLIC`,
	} {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, q); err != nil {
			tx.Rollback(ctx)
			t.Fatal(name, err)
		}
		if err := verifyFixedCoreSchemaObjects(ctx, tx, initialRegistrationV2Migration); err == nil {
			tx.Rollback(ctx)
			t.Fatal("weakened registration v2 schema accepted: ", name)
		}
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rollbackInitialRegistrationV2ForTest(t, ctx, pool)
	if _, err := ApplyUp(ctx, pool); err != nil {
		t.Fatal("re-apply after empty rollback", err)
	}
}
