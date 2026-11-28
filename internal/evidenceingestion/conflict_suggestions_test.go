package evidenceingestion

import (
	"strings"
	"testing"
)

func TestConflictIdentityDoesNotCollapseUnknownSources(t *testing.T) {
	meta := map[string]string{externalSourceOriginSystemKey: "jira", externalSourceOriginNamespaceKey: "example", externalSourceOriginObjectTypeKey: "issue", externalSourceOriginObjectIDKey: "unknown"}
	if _, ok := conflictObjectIdentity(meta); ok {
		t.Fatal("unknown identity treated as shared object")
	}
	meta[externalSourceOriginObjectIDKey] = "ABC-1"
	a, ok := conflictObjectIdentity(meta)
	if !ok {
		t.Fatal("known identity lost")
	}
	meta[externalSourceOriginNamespaceKey] = "another"
	b, _ := conflictObjectIdentity(meta)
	if sameConflictObject(a, b) {
		t.Fatal("cross-namespace object collision")
	}
}
func TestConflictLexicalBoundsAndHan(t *testing.T) {
	terms, _ := conflictTerms("Claim CLAIM withdrawal 停止使用 證據")
	if !terms["claim"] || !terms["停止"] || !terms["止使"] || !terms["使用"] {
		t.Fatal(terms)
	}
	text := []string{}
	for i := 0; i < 300; i++ {
		text = append(text, string(rune(0x4e00+i))+string(rune(0x5000+i)))
	}
	got, cut := conflictTerms(strings.Join(text, " "))
	if !cut || len(got) != 256 {
		t.Fatal("unbounded lexical vocabulary")
	}
}

// Shared terms count without a word list: hiragana terms do not count and
// overlapping bigrams of one word count once.
func TestConflictSharedCountStructural(t *testing.T) {
	for _, c := range []struct {
		probe, candidate string
		want             int
	}{
		{"寄送提款卡", "提款卡遺失", 1},            // 提款, 款卡 overlap
		{"受害人報案", "受害人", 1},              // 受害, 害人 overlap
		{"防範詐騙電話", "詐騙集團的電話", 2},         // 詐騙, 電話 apart in the candidate
		{"防範詐騙電話", "接到詐騙電話", 2},          // 詐騙, 騙電, 電話: non-overlapping 詐騙 and 電話
		{"番号を確認してください", "番号を教えてください", 1}, // only 番号 counts
		{"電子マネーを購入", "電子マネーで支払い", 2},     // katakana counts: 電子 and マネ; 子マ, ネー overlap
		{"password must rotate", "passwords must rotate", 2},
		{"Refund the fee", "the refund", 2},
	} {
		terms, _ := conflictTerms(c.probe)
		ct, _ := conflictTerms(c.candidate)
		if got := conflictSharedCount(c.probe, terms, ct); got != c.want {
			t.Errorf("%q vs %q: counted %d, want %d", c.probe, c.candidate, got, c.want)
		}
	}
}

func TestConflictSuggestionRequestDefaults(t *testing.T) {
	got, err := normalizeConflictSuggestionRequest(ConflictSuggestionRequest{ProposalOccurrenceID: "occ:synthetic"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Limit != 20 || got.ScanLimit != 1000 {
		t.Fatalf("defaults limit=%d scan_limit=%d, want 20 and 1000", got.Limit, got.ScanLimit)
	}
}
