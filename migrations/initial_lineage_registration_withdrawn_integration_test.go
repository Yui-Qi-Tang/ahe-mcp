//go:build integration

package migrations

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// rollbackInitialRegistrationWithdrawnForTest removes migration 67, the latest,
// so a test can roll back earlier ones; the ledger must stay a prefix.
func rollbackInitialRegistrationWithdrawnForTest(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	down, err := os.ReadFile("000067_initial_lineage_registration_withdrawn.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(down)); err != nil {
		t.Fatalf("apply migration67 down: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM schema_migrations WHERE migration_name=$1`, initialRegistrationWithdrawnMigration); err != nil {
		t.Fatalf("remove migration67 test ledger: %v", err)
	}
}

// Since migration 67 the registration trigger runs the v3 function; weakening
// the trigger or that function must be refused by the schema verifier.
func TestIntegrationInitialRegistrationWithdrawnQualification(t *testing.T) {
	ctx, pool := migrationTestPool(t)
	if _, err := ApplyUp(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyCurrent(ctx, pool); err != nil {
		t.Fatal("current registration schema", err)
	}
	for name, q := range map[string]string{
		"missing trigger": `DROP TRIGGER canonical_initial_registration_apply ON canonical_initial_lineage_registrations`,
		"v1 trigger":      `DROP TRIGGER canonical_initial_registration_apply ON canonical_initial_lineage_registrations; CREATE TRIGGER canonical_initial_registration_apply BEFORE INSERT ON canonical_initial_lineage_registrations FOR EACH ROW EXECUTE FUNCTION canonical_initial_lineage_registration_apply_v1()`,
		"v2 trigger":      `DROP TRIGGER canonical_initial_registration_apply ON canonical_initial_lineage_registrations; CREATE TRIGGER canonical_initial_registration_apply BEFORE INSERT ON canonical_initial_lineage_registrations FOR EACH ROW EXECUTE FUNCTION canonical_initial_lineage_registration_apply_v2()`,
		"function body":   `CREATE OR REPLACE FUNCTION canonical_initial_lineage_registration_apply_v3() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET row_security=off AS $$ BEGIN RETURN NEW; END $$`,
		"public execute":  `GRANT EXECUTE ON FUNCTION canonical_initial_lineage_registration_apply_v3() TO PUBLIC`,
	} {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, q); err != nil {
			tx.Rollback(ctx)
			t.Fatal(name, err)
		}
		if err := verifyFixedCoreSchemaObjects(ctx, tx, initialRegistrationWithdrawnMigration); err == nil {
			tx.Rollback(ctx)
			t.Fatal("weakened registration schema accepted: ", name)
		}
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rollbackInitialRegistrationWithdrawnForTest(t, ctx, pool)
	if _, err := VerifyCurrent(ctx, pool); err == nil {
		t.Fatal("schema 66 reported current")
	}
	if _, err := ApplyUp(ctx, pool); err != nil {
		t.Fatal("re-apply after rollback", err)
	}
	if _, err := VerifyCurrent(ctx, pool); err != nil {
		t.Fatal("re-applied schema", err)
	}
}
