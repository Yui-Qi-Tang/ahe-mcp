package evidenceingestion

import "testing"

func TestConflictCandidatePageSizeBounds(t *testing.T) {
	base := ConflictCandidatePageRequest{ProposalOccurrenceID: "occ", Route: ConflictRouteAdmittedLexical}
	got, _, err := normalizeConflictCandidatePageRequest(base)
	if err != nil || got.PageSize != 100 {
		t.Fatalf("default page size: %d %v", got.PageSize, err)
	}
	for size, ok := range map[int]bool{1: true, 1000: true, 1001: false, -1: false} {
		req := base
		req.PageSize = size
		if _, _, err := normalizeConflictCandidatePageRequest(req); (err == nil) != ok {
			t.Fatalf("page_size %d: %v", size, err)
		}
	}
}
