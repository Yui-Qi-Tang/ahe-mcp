//go:build integration

package evidenceingestion

import (
	"bytes"
	"os"
	"testing"

	"github.com/Yui-Qi-Tang/ahe-mcp/migrations"
)

// T11: a database that holds a v1 registration and v2 supersession events, at
// the schema before migration 65, upgrades without changing any lineage's
// currentness projection or witness by one byte, and then accepts a v2 registration.
func TestIntegrationSiblingUpgradePreservesProjectionsAndWitnesses(t *testing.T) {
	s := newSibling(t, "golden-single")
	// The ledger must stay a prefix of the embedded list, so migrations 67 (a
	// trigger-function swap) and 66 (an index only) are removed before migration 65.
	down67, err := os.ReadFile("../../migrations/000067_initial_lineage_registration_withdrawn.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(s.ctx, string(down67)); err != nil {
		t.Fatalf("return to the schema before migration 67: %v", err)
	}
	if _, err := s.pool.Exec(s.ctx, `DELETE FROM schema_migrations WHERE migration_name='000067_initial_lineage_registration_withdrawn.up.sql'`); err != nil {
		t.Fatal(err)
	}
	down66, err := os.ReadFile("../../migrations/000066_identifier_subword_search.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(s.ctx, string(down66)); err != nil {
		t.Fatalf("return to the schema before migration 66: %v", err)
	}
	if _, err := s.pool.Exec(s.ctx, `DELETE FROM schema_migrations WHERE migration_name='000066_identifier_subword_search.up.sql'`); err != nil {
		t.Fatal(err)
	}
	down, err := os.ReadFile("../../migrations/000065_initial_lineage_registration_v2.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(s.ctx, string(down)); err != nil {
		t.Fatalf("return to the schema before migration 65: %v", err)
	}
	if _, err := s.pool.Exec(s.ctx, `DELETE FROM schema_migrations WHERE migration_name='000065_initial_lineage_registration_v2.up.sql'`); err != nil {
		t.Fatal(err)
	}

	// v1 registration of X (singleton object) followed by a native replacement, plus
	// a closed object with v2 supersession events and no registration.
	s.admitNew("X", "r1")
	req := s.request("X", "r1", "retry")
	review, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyInitialLineageRegistration(s.ctx, s.pool, s.decision(req, review.Subject, "t11-registration")); err != nil {
		t.Fatal(err)
	}
	s.source("r2", "X2")
	s.replace("X2", "X", "retry")
	closed := s.forObject("golden-closed")
	closed.buildClosed()

	keys := []string{review.Binding.LineageKey, lineageKeyOf(t, closed, closed.ids["T2"]), lineageKeyOf(t, closed, closed.ids["P2"])}
	read := func() []byte {
		var all bytes.Buffer
		for _, key := range keys {
			cur, err := GetCanonicalSupersessionCurrentness(s.ctx, s.pool, key)
			if err != nil {
				t.Fatal(err)
			}
			joint, err := GetJointLineageCurrentness(s.ctx, s.pool, key)
			if err != nil {
				t.Fatal(err)
			}
			if joint.Witness == nil {
				t.Fatalf("no witness for %s", key)
			}
			all.Write(goldenJSON(t, cur))
			all.Write(goldenJSON(t, joint))
		}
		return all.Bytes()
	}
	before := read()

	if _, err := migrations.ApplyUp(s.ctx, s.pool); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	status, err := migrations.VerifyCurrent(s.ctx, s.pool)
	if err != nil || status.LatestMigration != "000067_initial_lineage_registration_withdrawn.up.sql" {
		t.Fatalf("after upgrade: %+v %v", status, err)
	}
	if after := read(); !bytes.Equal(before, after) {
		d := firstDifference(before, after)
		t.Fatalf("projection or witness changed at byte %d:\nbefore …%s…\nafter  …%s…", d.at, d.want, d.got)
	}
	t.Logf("compared %d bytes of projections and witnesses for %d lineages (only the received_at/evaluated_at keys are masked)", len(before), len(keys))

	// The upgraded database now accepts v2: place a claim beside the registered one.
	s.admitNew("Y", "r4")
	r, _ := s.register("Y", "r4", "limit")
	if r.ContractVersion != "core-initial-lineage-registration/v2" {
		t.Fatalf("contract %q", r.ContractVersion)
	}
}
