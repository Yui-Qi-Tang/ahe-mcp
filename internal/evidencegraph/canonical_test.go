package evidencegraph

import (
	"strings"
	"testing"
)

func TestCanonicalArtifactValidate(t *testing.T) {
	artifact := canonicalTestArtifact(t)
	if err := artifact.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestCanonicalArtifactRejectsIntegrityMismatch(t *testing.T) {
	artifact := canonicalTestArtifact(t)
	artifact.Payloads[0].Title = "changed without a new digest"
	if err := artifact.Validate(); err == nil || !strings.Contains(err.Error(), "integrity mismatch") {
		t.Fatalf("Validate() error = %v, want integrity mismatch", err)
	}
}

func TestCanonicalArtifactRejectsMissingDerivation(t *testing.T) {
	artifact := canonicalTestArtifact(t)
	artifact.Derivations = nil
	if err := artifact.Validate(); err == nil || !strings.Contains(err.Error(), "requires a derivation record") {
		t.Fatalf("Validate() error = %v, want missing derivation", err)
	}
}

func TestCanonicalArtifactRejectsDanglingEdge(t *testing.T) {
	artifact := canonicalTestArtifact(t)
	artifact.Edges[0].To = "missing"
	if err := artifact.Validate(); err == nil || !strings.Contains(err.Error(), "is not defined") {
		t.Fatalf("Validate() error = %v, want dangling edge", err)
	}
}

func TestCanonicalArtifactRejectsDuplicateNodeID(t *testing.T) {
	artifact := canonicalTestArtifact(t)
	artifact.Nodes = append(artifact.Nodes, artifact.Nodes[0])
	if err := artifact.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate node") {
		t.Fatalf("Validate() error = %v, want duplicate node", err)
	}
}

func TestCanonicalArtifactRejectsUnknownRelation(t *testing.T) {
	artifact := canonicalTestArtifact(t)
	artifact.Edges[0].Relation = "semantic_similarity"
	if err := artifact.Validate(); err == nil || !strings.Contains(err.Error(), "invalid relation") {
		t.Fatalf("Validate() error = %v, want invalid relation", err)
	}
}

func TestCanonicalArtifactRejectsMissingProvenance(t *testing.T) {
	artifact := canonicalTestArtifact(t)
	artifact.Nodes[0].ProvenanceRef = "missing"
	if err := artifact.Validate(); err == nil || !strings.Contains(err.Error(), "provenance_ref") {
		t.Fatalf("Validate() error = %v, want missing provenance", err)
	}
}

func TestCanonicalArtifactRejectsUndeclaredDerivedEdge(t *testing.T) {
	artifact := canonicalTestArtifact(t)
	artifact.Edges = append(artifact.Edges, CanonicalEdge{
		ID: "edge:a-b", From: "a", To: "b", Relation: CanonicalDerivedFrom, ProvenanceRef: "provenance:a",
	})
	if err := artifact.Validate(); err == nil || !strings.Contains(err.Error(), "not declared") {
		t.Fatalf("Validate() error = %v, want undeclared derived edge", err)
	}
}

func TestTargetAnchorValidate(t *testing.T) {
	tests := []struct {
		name    string
		anchor  TargetAnchor
		wantErr string
	}{
		{name: "valid", anchor: TargetAnchor{Kind: "symbol", ID: "example.com/service.Handler"}},
		{name: "missing kind", anchor: TargetAnchor{ID: "example.com/service.Handler"}, wantErr: "kind is required"},
		{name: "missing identity", anchor: TargetAnchor{Kind: "symbol"}, wantErr: "id is required"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.anchor.Validate()
			if test.wantErr == "" && err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
			if test.wantErr != "" && (err == nil || err.Error() != test.wantErr) {
				t.Fatalf("Validate() error = %v, want %q", err, test.wantErr)
			}
		})
	}
}

func canonicalTestArtifact(t *testing.T) CanonicalArtifact {
	t.Helper()
	payloads := []EvidencePayload{
		{ID: "payload:a", SourceType: "doc", Title: "A", Source: "fixture-a", Span: "alpha"},
		{ID: "payload:b", SourceType: "doc", Title: "B", Source: "fixture-b", Span: "beta"},
		{ID: "payload:c", SourceType: "derived", Title: "C", Source: "fixture", Claim: "alpha and beta"},
	}
	var integrity []IntegrityRecord
	for _, payload := range payloads {
		digest, err := PayloadDigest(payload)
		if err != nil {
			t.Fatal(err)
		}
		integrity = append(integrity, IntegrityRecord{ID: "integrity:" + payload.ID, Algorithm: "sha256", Digest: digest})
	}
	return CanonicalArtifact{
		SchemaVersion: CanonicalSchemaVersion,
		SnapshotID:    "fixture",
		Nodes: []CanonicalNode{
			{ID: "a", Kind: CanonicalRawEvidence, PayloadRef: "payload:a", ProvenanceRef: "provenance:a", TemporalRef: "temporal:a", IntegrityRef: "integrity:payload:a"},
			{ID: "b", Kind: CanonicalRawEvidence, PayloadRef: "payload:b", ProvenanceRef: "provenance:b", TemporalRef: "temporal:b", IntegrityRef: "integrity:payload:b"},
			{ID: "c", Kind: CanonicalDerivedClaim, PayloadRef: "payload:c", ProvenanceRef: "provenance:c", TemporalRef: "temporal:c", IntegrityRef: "integrity:payload:c"},
		},
		Edges: []CanonicalEdge{
			{ID: "edge:a-c", From: "a", To: "c", Relation: CanonicalDerivedFrom, ProvenanceRef: "provenance:c"},
			{ID: "edge:b-c", From: "b", To: "c", Relation: CanonicalDerivedFrom, ProvenanceRef: "provenance:c"},
		},
		Payloads: payloads,
		Provenance: []ProvenanceRecord{
			{ID: "provenance:a", OriginRefs: []string{"fixture-a"}, OriginGroupID: "origin:a", Producer: "test", Method: "observed", MethodVersion: "v1", TraceRef: "trace:a"},
			{ID: "provenance:b", OriginRefs: []string{"fixture-b"}, OriginGroupID: "origin:b", Producer: "test", Method: "observed", MethodVersion: "v1", TraceRef: "trace:b"},
			{ID: "provenance:c", OriginRefs: []string{"fixture-a", "fixture-b"}, OriginGroupID: "derived:c", Producer: "test", Method: "conjunction", MethodVersion: "v1", TraceRef: "trace:c"},
		},
		Temporal: []TemporalRecord{
			{ID: "temporal:a", Status: TemporalCurrent},
			{ID: "temporal:b", Status: TemporalCurrent},
			{ID: "temporal:c", Status: TemporalCurrent},
		},
		Integrity: integrity,
		Derivations: []DerivationRecord{
			{ID: "derivation:c", NodeID: "c", Parents: []string{"a", "b"}, Method: "conjunction", Producer: "test", TraceRef: "trace:c", ProvenanceRef: "provenance:c"},
		},
	}
}

func TestCanonicalArtifactValidatesRelationEndpoints(t *testing.T) {
	// Fixture nodes: a and b are raw_evidence, c is a derived_claim.
	for _, tc := range []struct {
		name    string
		sources []string // nodes turned into source_claim
		edge    CanonicalEdge
		wantErr string
	}{
		{name: "supports_claim raw to source", sources: []string{"b"}, edge: CanonicalEdge{From: "a", To: "b", Relation: CanonicalSupportsClaim}},
		{name: "supports_claim to derived", edge: CanonicalEdge{From: "a", To: "c", Relation: CanonicalSupportsClaim}, wantErr: "requires raw_evidence -> source_claim"},
		{name: "contradicts sorted", edge: CanonicalEdge{From: "a", To: "b", Relation: CanonicalContradicts}},
		{name: "contradicts unsorted", edge: CanonicalEdge{From: "b", To: "a", Relation: CanonicalContradicts}, wantErr: "requires from < to"},
		{name: "contradicts self", edge: CanonicalEdge{From: "a", To: "a", Relation: CanonicalContradicts}, wantErr: "requires from < to"},
		{name: "supersedes source claims", sources: []string{"a", "b"}, edge: CanonicalEdge{From: "b", To: "a", Relation: CanonicalSupersedes}},
		{name: "supersedes raw evidence", edge: CanonicalEdge{From: "b", To: "a", Relation: CanonicalSupersedes}, wantErr: "requires source_claim -> source_claim"},
		{name: "supersedes self", sources: []string{"a"}, edge: CanonicalEdge{From: "a", To: "a", Relation: CanonicalSupersedes}, wantErr: "cannot link a node to itself"},
		{name: "references source claims", sources: []string{"a", "b"}, edge: CanonicalEdge{From: "a", To: "b", Relation: CanonicalReferences}},
		{name: "references derived", sources: []string{"a"}, edge: CanonicalEdge{From: "c", To: "a", Relation: CanonicalReferences}, wantErr: "requires source_claim -> source_claim"},
		{name: "references self", sources: []string{"a"}, edge: CanonicalEdge{From: "a", To: "a", Relation: CanonicalReferences}, wantErr: "cannot link a node to itself"},
		{name: "implements derived to source", sources: []string{"b"}, edge: CanonicalEdge{From: "c", To: "b", Relation: CanonicalImplements}},
		{name: "implements from raw", sources: []string{"b"}, edge: CanonicalEdge{From: "a", To: "b", Relation: CanonicalImplements}, wantErr: "requires derived_claim -> source_claim"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			artifact := canonicalTestArtifact(t)
			for i := range artifact.Nodes {
				for _, id := range tc.sources {
					if artifact.Nodes[i].ID == id {
						artifact.Nodes[i].Kind = CanonicalSourceClaim
					}
				}
			}
			tc.edge.ID = "edge:test"
			tc.edge.ProvenanceRef = "provenance:a"
			artifact.Edges = append(artifact.Edges, tc.edge)
			err := artifact.Validate()
			if tc.wantErr == "" && err != nil {
				t.Fatalf("Validate() error = %v, want nil", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("Validate() error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestCanonicalArtifactRejectsRepeatedRelationTriple(t *testing.T) {
	artifact := canonicalTestArtifact(t)
	repeated := artifact.Edges[0]
	repeated.ID = "edge:repeated"
	artifact.Edges = append(artifact.Edges, repeated)
	if err := artifact.Validate(); err == nil || !strings.Contains(err.Error(), "repeats derived_from") {
		t.Fatalf("Validate() error = %v, want repeated relation triple", err)
	}
}
