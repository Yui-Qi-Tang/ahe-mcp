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

// The registration trigger now belongs to migration 65; weakening it or its
// function must be refused by the schema verifier.
func TestIntegrationInitialRegistrationV2Qualification(t *testing.T) {
	ctx, pool := migrationTestPool(t)
	if _, err := ApplyUp(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyCurrent(ctx, pool); err != nil {
		t.Fatal("current registration v2 schema", err)
	}
	for name, q := range map[string]string{
		"missing trigger": `DROP TRIGGER canonical_initial_registration_apply ON canonical_initial_lineage_registrations`,
		"v1 trigger":      `DROP TRIGGER canonical_initial_registration_apply ON canonical_initial_lineage_registrations; CREATE TRIGGER canonical_initial_registration_apply BEFORE INSERT ON canonical_initial_lineage_registrations FOR EACH ROW EXECUTE FUNCTION canonical_initial_lineage_registration_apply_v1()`,
		"function body":   `CREATE OR REPLACE FUNCTION canonical_initial_lineage_registration_apply_v2() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET row_security=off AS $$ BEGIN RETURN NEW; END $$`,
		"public execute":  `GRANT EXECUTE ON FUNCTION canonical_initial_lineage_registration_apply_v2() TO PUBLIC`,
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
