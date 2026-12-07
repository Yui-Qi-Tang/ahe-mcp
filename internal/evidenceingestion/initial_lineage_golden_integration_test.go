//go:build integration

package evidenceingestion

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidenceuse"
)

// The golden file holds what develop@8b25bb8 (before registration v2) returned
// for this fixed scenario. AHE_I38_WRITE_GOLDEN=<path> writes it; this test must
// then be run on that earlier source, never on the changed one. Without the
// variable the test compares the current code with the stored file.
//
// Masked on purpose, and only these: receipt/evaluation clock times that PostgreSQL
// or the evaluator assign at call time ("received_at", "ReceivedAt", "evaluated_at",
// "EvaluatedAt"). Everything else, including the store ID (fixed below), must be equal.
const goldenFile = "testdata/initial_registration_v1_golden.json"

var goldenTime = regexp.MustCompile(`"(received_at|ReceivedAt|evaluated_at|EvaluatedAt)":"[^"]*"`)

func goldenJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return goldenTime.ReplaceAll(raw, []byte(`"$1":"<masked>"`))
}

type goldenScenario struct {
	Review      json.RawMessage            `json:"v1_review"`
	Receipt     json.RawMessage            `json:"v1_receipt"`
	Use         map[string]json.RawMessage `json:"use_state"`
	Plan        map[string]json.RawMessage `json:"plan_check"`
	Lineage     map[string]json.RawMessage `json:"supersession_currentness"`
	Joint       map[string]json.RawMessage `json:"joint_lineage_currentness"`
	MaskedKeys  []string                   `json:"masked_keys"`
	Description string                     `json:"description"`
}

// buildGoldenScenario: object "golden-single" has one claim registered by v1 and
// later replaced natively; "golden-plain" has one unregistered claim;
// "golden-closed" is the four-slot closed object with no registration at all.
func buildGoldenScenario(t *testing.T) goldenScenario {
	t.Helper()
	root := newSibling(t, "golden-single")
	if _, err := root.pool.Exec(root.ctx, `UPDATE evidence_governance_head SET store_id='store:golden-fixed'`); err != nil {
		t.Fatal(err)
	}
	out := goldenScenario{Use: map[string]json.RawMessage{}, Plan: map[string]json.RawMessage{}, Lineage: map[string]json.RawMessage{}, Joint: map[string]json.RawMessage{},
		MaskedKeys:  []string{"received_at", "ReceivedAt", "evaluated_at", "EvaluatedAt"},
		Description: "v1 singleton registration, native replacement, an unregistered claim and a closed object without registrations"}

	single := root
	single.admitNew("X", "r1")
	req := single.request("X", "r1", "retry")
	review, err := LoadInitialLineageRegistrationReview(single.ctx, single.pool, req)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := ApplyInitialLineageRegistration(single.ctx, single.pool, single.decision(req, review.Subject, "golden-registration"))
	if err != nil {
		t.Fatal(err)
	}
	// The live candidate advisory (issue #29) is outside the pre-change golden; the
	// rest of the reply must stay byte-identical with the key removed.
	if review.ConflictCandidates == nil {
		t.Fatal("registration review lacks conflict_candidates")
	}
	review.ConflictCandidates = nil
	out.Review, out.Receipt = goldenJSON(t, review), goldenJSON(t, receipt)
	single.source("r2", "X2")
	single.replace("X2", "X", "retry")

	plain := root.forObject("golden-plain")
	plain.admitNew("Y", "r1")
	closed := root.forObject("golden-closed")
	closed.buildClosed()

	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	for name, id := range map[string]string{"X": single.ids["X"], "X2": single.ids["X2"], "Y": plain.ids["Y"], "T1": closed.ids["T1"], "T2": closed.ids["T2"], "R2": closed.ids["R2"]} {
		var snap evidenceuse.Snapshot
		if err := withReadOnlyTx(root.ctx, pgxDB{pool: root.pool}, func(tx sqlTx) error {
			var err error
			snap, err = loadEvidenceUseSnapshot(root.ctx, tx, []string{id})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		assessment, err := evidenceuse.Assess(snap, evidenceuse.CurrentActionV1, []string{id}, now)
		if err != nil {
			t.Fatal(err)
		}
		out.Use[name] = goldenJSON(t, assessment)
		plan, err := CheckCurrentEvidencePlan(root.ctx, root.pool, evidenceuse.CurrentActionV1, []evidenceuse.ActionBasis{{ActionID: "golden-" + name, BasisIDs: []string{id}}})
		if err != nil {
			t.Fatal(err)
		}
		out.Plan[name] = goldenJSON(t, plan)
	}
	for name, key := range map[string]string{"single": review.Binding.LineageKey, "closed-timeout": lineageKeyOf(t, closed, closed.ids["T2"])} {
		cur, err := GetCanonicalSupersessionCurrentness(root.ctx, root.pool, key)
		if err != nil {
			t.Fatal(err)
		}
		out.Lineage[name] = goldenJSON(t, cur)
		joint, err := GetJointLineageCurrentness(root.ctx, root.pool, key)
		if err != nil {
			t.Fatal(err)
		}
		out.Joint[name] = goldenJSON(t, joint)
	}
	return out
}

func lineageKeyOf(t *testing.T, s *sibling, node string) string {
	t.Helper()
	var key string
	if err := s.pool.QueryRow(s.ctx, `SELECT lineage_key FROM canonical_supersession_members WHERE canonical_node_id=$1`, node).Scan(&key); err != nil {
		t.Fatal(err)
	}
	return key
}

// T4 and T15: for a database without any v2 registration, the v1 review,
// subject, event ID and receipt, and the three currentness replies, are the
// same bytes as before the change.
func TestIntegrationRegistrationV1AndUseRepliesMatchPreChangeGolden(t *testing.T) {
	got, err := json.MarshalIndent(buildGoldenScenario(t), "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if path := os.Getenv("AHE_I38_WRITE_GOLDEN"); path != "" {
		if err := os.WriteFile(path, append(got, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("golden written (%d bytes); run this only on the pre-change source", len(got))
		return
	}
	want, err := os.ReadFile(filepath.FromSlash(goldenFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.TrimSpace(want), bytes.TrimSpace(got)) {
		_ = os.WriteFile(filepath.Join(t.TempDir(), "got.json"), got, 0o644)
		diff := firstDifference(want, got)
		t.Fatalf("output differs from the pre-change golden at byte %d:\nwant …%s…\ngot  …%s…", diff.at, diff.want, diff.got)
	}
}

type byteDiff struct {
	at        int
	want, got string
}

func firstDifference(want, got []byte) byteDiff {
	n := min(len(want), len(got))
	i := 0
	for i < n && want[i] == got[i] {
		i++
	}
	from, to := max(i-60, 0), func(b []byte) int { return min(i+100, len(b)) }
	return byteDiff{at: i, want: string(want[from:to(want)]), got: string(got[from:to(got)])}
}
