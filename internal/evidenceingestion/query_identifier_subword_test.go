package evidenceingestion

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The candidate query uses an expression index, so the Go expression must equal migration 66's.
func TestIdentifierSubwordExpressionMatchesMigration(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", "000066_identifier_subword_search.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	want := "to_tsvector('simple', " + identifierSubwordExpression("statement_text") + ")"
	if !strings.Contains(strings.Join(strings.Fields(string(raw)), " "), want) {
		t.Fatalf("migration 66 does not contain the Go expression %q", want)
	}
}

// The candidate query repeats the exact query's joins and filters; both must keep the
// same scope. The exact query stays a source literal, so the copy is checked here.
func TestIdentifierCandidateScopeMatchesExactQuery(t *testing.T) {
	raw, err := os.ReadFile("query_records.go")
	if err != nil {
		t.Fatal(err)
	}
	exact := strings.Join(strings.Fields(string(raw)), " ")
	for name, copied := range map[string]string{"joins": identifierCandidateFromSQL, "filters": identifierCandidateFilterSQL} {
		if !strings.Contains(exact, strings.Join(strings.Fields(copied), " ")) {
			t.Errorf("candidate %s differ from the exact query in query_records.go", name)
		}
	}
}
