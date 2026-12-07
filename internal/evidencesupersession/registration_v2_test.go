package evidencesupersession

import (
	"errors"
	"slices"
	"testing"
)

// v2 object: claim a is already in slot "description" (registered when the
// object had only a, so by v1); claim c is then registered into slot "retry"
// by v2 beside it.
func testRegistrationV2(t *testing.T, basis Basis, claim string, head ClosureHead, objectClaims []ObjectClaimClassification) RegistrationRecord {
	t.Helper()
	r := testRegistration(t, basis, claim, head)
	manifest, err := RegistrationObjectManifestHash(basis, claim, objectClaims)
	if err != nil {
		t.Fatal(err)
	}
	r.Payload.ContractVersion = InitialRegistrationContractV2
	r.Payload.Binding.CreationObjectManifestHash = manifest
	rebindRegistrationV2(t, &r)
	return r
}

func rebindRegistrationV2(t *testing.T, r *RegistrationRecord) {
	t.Helper()
	subject, err := r.Payload.Binding.SubjectIDFor(InitialRegistrationContractV2)
	if err != nil {
		t.Fatal(err)
	}
	r.Payload.ReviewSubjectID = subject
	id, err := r.Payload.ID()
	if err != nil {
		t.Fatal(err)
	}
	r.ID = id
}

func testSiblingCut(t *testing.T) (cut JointCutInput, other JointCutInput) {
	t.Helper()
	basisA := testBasis()
	basisC := basisA
	basisC.SlotID = "retry"
	keyA, _ := basisA.Key()
	keyC, _ := basisC.Key()
	head := ClosureHead{ChainKey: ChainKey}
	ra := testRegistration(t, basisA, "canon-node:a", head)
	rc := testRegistrationV2(t, basisC, "canon-node:c", head, []ObjectClaimClassification{{NodeID: "canon-node:a", LineageKey: keyA}, {NodeID: "canon-node:c"}})
	objectClaims := []ObjectClaimClassification{{NodeID: "canon-node:a", LineageKey: keyA}, {NodeID: "canon-node:c", LineageKey: keyC}}
	cut = JointCutInput{ContractVersion: JointCutContractV1, StoreID: "store:test", LineageKey: keyC, Basis: basisC, Head: head,
		Registrations: []RegistrationRecord{ra, rc}, ObjectClaims: objectClaims,
		Members: []JointMemberRecord{{NodeID: "canon-node:c", LineageKey: keyC, Origin: MembershipOrigin{Kind: MembershipRegistration, EventID: rc.ID}}}}
	other = cloneJoint(t, cut)
	other.LineageKey, other.Basis = keyA, basisA
	other.Members = []JointMemberRecord{{NodeID: "canon-node:a", LineageKey: keyA, Origin: MembershipOrigin{Kind: MembershipRegistration, EventID: ra.ID}}}
	return cut, other
}

// A v2 registration beside an earlier v1 one on the same object replays in
// either catalog order, because the catalog is ordered by event ID only.
func TestJointV2RegistrationBesideV1OnSameObject(t *testing.T) {
	cut, other := testSiblingCut(t)
	for _, order := range []string{"v1 first", "v2 first"} {
		c, o := cloneJoint(t, cut), cloneJoint(t, other)
		if order == "v2 first" {
			slices.Reverse(c.Registrations)
			slices.Reverse(o.Registrations)
		}
		got, err := ProjectJointCurrentness(c)
		if err != nil {
			t.Fatalf("%s: slot retry: %v", order, err)
		}
		assertJointNode(t, got, "canon-node:c", CurrentnessCurrent)
		got, err = ProjectJointCurrentness(o)
		if err != nil {
			t.Fatalf("%s: slot description: %v", order, err)
		}
		assertJointNode(t, got, "canon-node:a", CurrentnessCurrent)
	}
}

// T13: a v2 record relabelled as v1 is refused, whether or not the relabelled
// payload is re-bound to a v1 subject.
func TestJointRejectsV2RecordRelabelledAsV1(t *testing.T) {
	cut, _ := testSiblingCut(t)
	for _, rebind := range []bool{false, true} {
		c := cloneJoint(t, cut)
		i := slices.IndexFunc(c.Registrations, func(r RegistrationRecord) bool { return r.Payload.ContractVersion == InitialRegistrationContractV2 })
		c.Registrations[i].Payload.ContractVersion = InitialRegistrationContractV1
		if rebind {
			// A v1 subject cannot even be formed: the v2 manifest is not the singleton manifest.
			if _, err := c.Registrations[i].Payload.Binding.SubjectID(); err == nil {
				t.Fatal("v1 subject formed for a v2 binding")
			}
			continue
		}
		if _, err := ProjectJointCurrentness(c); !errors.Is(err, ErrInvalidClosureCut) {
			t.Fatalf("relabelled v2 record accepted (rebind=%v): %v", rebind, err)
		}
	}
}

func TestJointV2RegistrationStillNeedsFreshClaimAndLineage(t *testing.T) {
	cut, _ := testSiblingCut(t)
	cases := map[string]func(*JointCutInput){
		"second v2 for the same lineage": func(c *JointCutInput) {
			r := testRegistrationV2(t, c.Basis, "canon-node:d", c.Head, []ObjectClaimClassification{{NodeID: "canon-node:a"}, {NodeID: "canon-node:d"}})
			c.Registrations = append(c.Registrations, r)
		},
		"second v2 for the same claim": func(c *JointCutInput) {
			b := c.Basis
			b.SlotID = "third"
			r := testRegistrationV2(t, b, "canon-node:c", c.Head, []ObjectClaimClassification{{NodeID: "canon-node:a"}, {NodeID: "canon-node:c"}})
			c.Registrations = append(c.Registrations, r)
		},
		"v1 after v2 on the same object at a later anchor": func(c *JointCutInput) {
			b := c.Basis
			b.SlotID = "later"
			r := testRegistration(t, b, "canon-node:e", c.Head)
			r.Payload.Binding.Anchor = RegistrationAnchor{ChainKey: ChainKey, Revision: 1, HeadEventID: new(string)}
			*r.Payload.Binding.Anchor.HeadEventID = testEventID("a")
			rebindRegistration(t, &r)
			c.Registrations = append(c.Registrations, r)
		},
	}
	for name, mutate := range cases {
		c := cloneJoint(t, cut)
		mutate(&c)
		if _, err := ProjectJointCurrentness(c); !errors.Is(err, ErrInvalidClosureCut) {
			t.Fatalf("%s accepted: %v", name, err)
		}
	}
}

func TestRegistrationObjectManifestHash(t *testing.T) {
	basis := testBasis()
	key, _ := basis.Key()
	ok := []ObjectClaimClassification{{NodeID: "canon-node:a", LineageKey: key}, {NodeID: "canon-node:c"}}
	want, err := closureObjectManifestHash(basis, ok)
	if err != nil {
		t.Fatal(err)
	}
	got, err := RegistrationObjectManifestHash(basis, "canon-node:c", ok)
	if err != nil || got != want {
		t.Fatalf("hash = %q, %v; want the closure manifest hash", got, err)
	}
	single, err := RegistrationObjectManifestHash(basis, "canon-node:c", []ObjectClaimClassification{{NodeID: "canon-node:c"}})
	if v1, _ := RegistrationCreationManifestHash(basis, "canon-node:c"); err != nil || single != v1 {
		t.Fatalf("singleton list hash differs from the v1 hash: %v", err)
	}
	bad := map[string][]ObjectClaimClassification{
		"empty":             nil,
		"target missing":    {{NodeID: "canon-node:a", LineageKey: key}},
		"target classified": {{NodeID: "canon-node:a"}, {NodeID: "canon-node:c", LineageKey: key}},
		"unordered":         {{NodeID: "canon-node:c"}, {NodeID: "canon-node:a", LineageKey: key}},
		"duplicate":         {{NodeID: "canon-node:a"}, {NodeID: "canon-node:a"}, {NodeID: "canon-node:c"}},
		"bad lineage key":   {{NodeID: "canon-node:a", LineageKey: "lineage"}, {NodeID: "canon-node:c"}},
		"bad node id":       {{NodeID: "node-a"}, {NodeID: "canon-node:c"}},
	}
	for name, claims := range bad {
		if _, err := RegistrationObjectManifestHash(basis, "canon-node:c", claims); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	over := make([]ObjectClaimClassification, MaxClosureObjectClaims+1)
	if _, err := RegistrationObjectManifestHash(basis, "canon-node:c", over); !errors.Is(err, ErrClosureLimitExceeded) {
		t.Errorf("over limit: %v", err)
	}
}

func TestRegistrationSubjectsAreVersionBound(t *testing.T) {
	r := testRegistration(t, testBasis(), "canon-node:c", ClosureHead{ChainKey: ChainKey})
	v1, err := r.Payload.Binding.SubjectID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Payload.Binding.SubjectIDFor("core-initial-lineage-registration/v3"); err == nil {
		t.Fatal("unknown contract accepted")
	}
	// The same singleton binding under v2 gives a different subject with the v2 prefix.
	v2, err := r.Payload.Binding.SubjectIDFor(InitialRegistrationContractV2)
	if err != nil || v1 == v2 || v2[:len("initial-lineage-review:v2:")] != "initial-lineage-review:v2:" {
		t.Fatalf("v1=%s v2=%s err=%v", v1, v2, err)
	}
}
