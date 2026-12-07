//go:build integration

package migrations

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func rollbackContradictionEdgeForTest(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	rollbackInitialRegistrationV2ForTest(t, ctx, pool)
	down, err := os.ReadFile("000064_contradiction_corrections.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(down)); err != nil {
		t.Fatalf("apply migration64 down: %v", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM schema_migrations WHERE migration_name=$1`, contradictionEdgeMigration); err != nil {
		t.Fatalf("remove migration64 test ledger: %v", err)
	}
}

func TestIntegrationContradictionEdgeQualification(t *testing.T) {
	for name, sql := range map[string]string{
		"missing guard":           `DROP TRIGGER canonical_contradiction_edge_events_review_guard ON canonical_contradiction_edge_events`,
		"mutable event":           `DROP TRIGGER canonical_contradiction_edge_events_immutable_rows ON canonical_contradiction_edge_events`,
		"silent event":            `DROP TRIGGER evidence_governance_touch ON canonical_contradiction_edge_events`,
		"public guard":            `GRANT EXECUTE ON FUNCTION canonical_contradiction_edge_event_guard_v1() TO PUBLIC`,
		"guard body":              `CREATE OR REPLACE FUNCTION canonical_contradiction_edge_event_guard_v1() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET row_security=off AS $$ BEGIN RETURN NEW; END $$`,
		"missing digest":          `ALTER TABLE canonical_contradiction_edge_events DROP CONSTRAINT canonical_contradiction_edge_events_digest`,
		"missing reopening guard": `DROP TRIGGER canonical_contradiction_pair_reopenings_review_guard ON canonical_contradiction_pair_reopenings`,
		"reopening guard body":    `CREATE OR REPLACE FUNCTION canonical_contradiction_pair_reopening_guard_v1() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET row_security=off AS $$ BEGIN RETURN NEW; END $$`,
		"repeatable reopening":    `ALTER TABLE canonical_contradiction_pair_reopenings DROP CONSTRAINT canonical_contradiction_pair_reopenings_target_id_key`,
		"missing round trigger":   `DROP TRIGGER canonical_contradiction_proposal_round ON canonical_contradiction_proposals`,
		"round trigger body":      `CREATE OR REPLACE FUNCTION canonical_contradiction_proposal_round_v1() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET row_security=off AS $$ BEGIN RETURN NEW; END $$`,
		"unbounded pair rounds":   `ALTER TABLE canonical_contradiction_proposals DROP CONSTRAINT canonical_contradiction_proposals_round_key`,
	} {
		t.Run(name, func(t *testing.T) {
			ctx, pool := migrationTestPool(t)
			if _, err := ApplyUp(ctx, pool); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, sql); err != nil {
				t.Fatal(err)
			}
			if _, err := VerifyCurrent(ctx, pool); !errors.Is(err, ErrSchemaNotCurrent) {
				t.Fatal("tampered edge event authority accepted", err)
			}
		})
	}
}

func TestIntegrationContradictionEdgeEmptyRollbackAndReapply(t *testing.T) {
	ctx, pool := migrationTestPool(t)
	if _, err := ApplyUp(ctx, pool); err != nil {
		t.Fatal(err)
	}
	rollbackContradictionEdgeForTest(t, ctx, pool)
	if _, err := VerifyCurrent(ctx, pool); !errors.Is(err, ErrSchemaNotCurrent) {
		t.Fatal("older schema passed current readiness", err)
	}
	if _, err := ApplyUp(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if status, err := VerifyCurrent(ctx, pool); err != nil || status.AppliedMigrations != 67 || status.LatestMigration != initialRegistrationWithdrawnMigration {
		t.Fatalf("reapplied migration64 readiness = %+v, %v", status, err)
	}
}
