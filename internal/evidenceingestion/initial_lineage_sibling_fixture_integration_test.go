//go:build integration

package evidenceingestion

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidencesupersession"
	"github.com/Yui-Qi-Tang/ahe-mcp/internal/evidenceuse"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TEST APPROVAL STUB: every approval in the sibling-registration tests is a
// simulated decision on synthetic sentences in one disposable schema. It is not
// a human approval and proves nothing about an operational evidence store.
const siblingStub = "TEST APPROVAL STUB"

// siblingSentences are the synthetic svc-config sentences of issue #38.
var siblingSentences = map[string]string{
	"T1": "The request timeout is 30 seconds.", "P1": "The connection pool size is 10.",
	"L1": "The log level is info.", "R1": "The primary region is east.",
	"T2": "The request timeout is 45 seconds.", "P2": "The connection pool size is 20.",
	"L2": "The log level is warn.", "R2": "The primary region is west.",
	"X": "The maximum retry count is 3.", "Y": "The request body limit is 4 MiB.", "X2": "The maximum retry count is 5.",
}

var (
	siblingOlds  = []string{"T1", "P1", "L1", "R1"}
	siblingHeads = []string{"T2", "P2", "L2", "R2"}
	siblingSlots = map[string]string{"T": "timeout", "P": "pool", "L": "log", "R": "region"}
)

type siblingDoc struct {
	snapshot, view, span, receipt string
}

// sibling builds one source object with several admitted claims. Names refer to
// siblingSentences; one revision may carry several sentences, one per line.
type sibling struct {
	t      *testing.T
	ctx    context.Context
	pool   *pgxpool.Pool
	object string
	ids    map[string]string
	docs   map[string]siblingDoc
	serial int
}

func newSibling(t *testing.T, object string) *sibling {
	t.Helper()
	ctx, pool := integrationPoolWithMigrations(t)
	return &sibling{t: t, ctx: ctx, pool: pool, object: object, ids: map[string]string{}, docs: map[string]siblingDoc{}}
}

// forObject is a second source object in the same database, with its own claims.
func (s *sibling) forObject(object string) *sibling {
	return &sibling{t: s.t, ctx: s.ctx, pool: s.pool, object: object, ids: map[string]string{}, docs: map[string]siblingDoc{}, serial: s.serial + 100}
}

func (s *sibling) next(label string) string {
	s.serial++
	return label + "-" + strings.ToLower(s.object) + "-" + string(rune('a'+s.serial%26)) + "-" + itoa(s.serial)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func (s *sibling) envelope(receipt, revision string, names ...string) ExternalSourceEnvelopeV1 {
	var content strings.Builder
	for _, name := range names {
		content.WriteString(siblingSentences[name] + "\n")
	}
	e := validExternalSourceEnvelope(receipt)
	e.ObjectID = s.object
	e.Revision = revision
	e.Content = content.String()
	e.ObservedAt = "2026-12-07T00:00:00Z"
	e.SourceUpdatedAt = ""
	return e
}

// source captures one external revision holding the named sentences.
func (s *sibling) source(revision string, names ...string) {
	s.t.Helper()
	receipt := s.next("src")
	src, err := CaptureExternalSource(s.ctx, s.pool, s.envelope(receipt, revision, names...))
	if err != nil {
		s.t.Fatalf("capture %s: %v", revision, err)
	}
	for _, name := range names {
		var span string
		for _, sp := range src.Spans {
			if strings.TrimSpace(sp.QuotedText) == siblingSentences[name] {
				span = sp.SpanID
			}
		}
		if span == "" {
			s.t.Fatalf("no exact span for %s", name)
		}
		s.docs[name] = siblingDoc{snapshot: src.SourceSnapshotID, view: src.ExtractionViewID, span: span, receipt: receipt}
	}
}

// observe records a second delivery of the same revision and content, the new
// observation a registration review must cite.
func (s *sibling) observe(revision string, names ...string) string {
	s.t.Helper()
	receipt := s.next("obs")
	if _, err := CaptureExternalSource(s.ctx, s.pool, s.envelope(receipt, revision, names...)); err != nil {
		s.t.Fatalf("observe %s: %v", revision, err)
	}
	return receipt
}

func (s *sibling) extract(name string) IngestResult {
	s.t.Helper()
	d := s.docs[name]
	res, err := SubmitExtractorOutput(s.ctx, s.pool, ExtractorOutputInput{
		RequestID: s.next("ext"), SourceSnapshotID: d.snapshot, ExtractionViewID: d.view,
		ExtractorDefinition: ExtractorDefinitionInput{Name: "sibling-integration-extractor", Version: "v1"},
		Output:              FrozenExtractorOutput{Proposals: []ExtractorProposalOutput{{ProposalLocalID: name, StatementText: siblingSentences[name], EvidenceRefs: []string{d.span}}}},
	})
	if err != nil {
		s.t.Fatalf("extract %s: %v", name, err)
	}
	return res
}

// admit is the ordinary admission of one sentence.
func (s *sibling) admit(name string) {
	s.t.Helper()
	res := s.extract(name)
	adm, err := AdmitPendingProposal(s.ctx, s.pool, AdmissionInput{ProposalOccurrenceID: res.ProposalOccurrenceID, DecisionBy: siblingStub, DecisionReason: siblingStub + ": ordinary admission of " + name})
	if err != nil {
		s.t.Fatalf("admit %s: %v", name, err)
	}
	s.ids[name] = adm.CanonicalRef
}

func (s *sibling) basis(slot string) SupersessionLineageBasis {
	b := supersessionIntegrationBasis()
	b.ObjectID, b.SlotID = s.object, slot
	return b
}

func (s *sibling) regBasis(slot string) evidencesupersession.Basis {
	b := s.basis(slot)
	return evidencesupersession.Basis{SourceSystem: b.SourceSystem, SourceNamespace: b.SourceNamespace, ObjectType: b.ObjectType, ObjectID: b.ObjectID, SlotKind: b.SlotKind, SlotID: b.SlotID}
}

// replace is one native fresh-v2 replacement of old by the pending new sentence.
func (s *sibling) replace(newName, oldName, slot string) SupersessionReviewReceipt {
	s.t.Helper()
	carrier := s.extract(newName)
	sr, err := LoadSupersessionReview(s.ctx, s.pool, SupersessionReviewRequest{ProposalOccurrenceID: carrier.ProposalOccurrenceID, Basis: s.basis(slot), TargetNodeIDs: []string{s.ids[oldName]}})
	if err != nil {
		s.t.Fatalf("supersession review %s: %v", newName, err)
	}
	out, err := AdmitReviewedSupersession(s.ctx, s.pool, ReviewedSupersessionInput{RequestID: s.next("rep"), Review: sr.Display.Request, ExpectedSubject: sr.Subject, Decision: "approved", ReviewerID: siblingStub, DecisionReason: siblingStub + ": genuine new revision of " + oldName})
	if err != nil {
		s.t.Fatalf("supersession %s: %v", newName, err)
	}
	s.ids[newName] = out.Admission.CanonicalRef
	return out
}

// buildClosed makes issue #38's closed state: four r1 claims admitted, then
// four r2 claims each replacing one of them natively. Nothing about X yet.
func (s *sibling) buildClosed() {
	s.t.Helper()
	s.source("r1", siblingOlds...)
	for _, name := range siblingOlds {
		s.admit(name)
	}
	s.source("r2", siblingHeads...)
	for i, name := range siblingHeads {
		s.replace(name, siblingOlds[i], siblingSlots[name[:1]])
	}
}

// admitNew admits a sentence from its own new revision, the issue's X.
func (s *sibling) admitNew(name, revision string) {
	s.t.Helper()
	s.source(revision, name)
	s.admit(name)
}

func (s *sibling) request(name, revision, slot string) InitialLineageRegistrationRequest {
	s.t.Helper()
	return InitialLineageRegistrationRequest{ClaimID: s.ids[name], ObservationReceiptID: s.observe(revision, name), Basis: s.regBasis(slot)}
}

func (s *sibling) decision(req InitialLineageRegistrationRequest, subject, id string) InitialLineageRegistrationDecision {
	return InitialLineageRegistrationDecision{RequestID: id, Review: req, ExpectedSubject: subject, Decision: "approved", ReviewerID: siblingStub, Reason: siblingStub + ": first membership in a new slot"}
}

// register obtains one review and approves it, failing the test on any refusal.
func (s *sibling) register(name, revision, slot string) (InitialLineageRegistrationReview, InitialLineageRegistrationReceipt) {
	s.t.Helper()
	req := s.request(name, revision, slot)
	review, err := LoadInitialLineageRegistrationReview(s.ctx, s.pool, req)
	if err != nil {
		s.t.Fatalf("registration review of %s: %v", name, err)
	}
	receipt, err := ApplyInitialLineageRegistration(s.ctx, s.pool, s.decision(req, review.Subject, s.next("reg")))
	if err != nil {
		s.t.Fatalf("registration of %s: %v", name, err)
	}
	return review, receipt
}

// use reads the native currentness status and the plan check of one claim.
func (s *sibling) use(name string) (status string, accepted bool) {
	s.t.Helper()
	id := s.ids[name]
	var snap evidenceuse.Snapshot
	if err := withReadOnlyTx(s.ctx, pgxDB{pool: s.pool}, func(tx sqlTx) error {
		var err error
		snap, err = loadEvidenceUseSnapshot(s.ctx, tx, []string{id})
		return err
	}); err != nil {
		s.t.Fatalf("use snapshot of %s: %v", name, err)
	}
	status = string(snap.Nodes[id].Currentness.Status)
	plan, err := CheckCurrentEvidencePlan(s.ctx, s.pool, evidenceuse.CurrentActionV1, []evidenceuse.ActionBasis{{ActionID: "sibling-" + name, BasisIDs: []string{id}}})
	if err != nil {
		s.t.Fatalf("plan check of %s: %v", name, err)
	}
	return status, plan.Accepted
}

func (s *sibling) wantUsable(names ...string) {
	s.t.Helper()
	for _, name := range names {
		if status, ok := s.use(name); !ok {
			s.t.Errorf("%s not usable (currentness %s)", name, status)
		}
	}
}

func (s *sibling) wantBlocked(names ...string) {
	s.t.Helper()
	for _, name := range names {
		if status, ok := s.use(name); ok {
			s.t.Errorf("%s usable, want blocked (currentness %s)", name, status)
		}
	}
}

func (s *sibling) wantSuperseded(names ...string) {
	s.t.Helper()
	for _, name := range names {
		if status, _ := s.use(name); status != "superseded" {
			s.t.Errorf("%s currentness %q, want superseded", name, status)
		}
	}
}

// snapshot keeps every row of every base table of the test schema as JSON text,
// so two snapshots can be compared row by row.
func (s *sibling) snapshot() map[string]map[string]int {
	s.t.Helper()
	rows, err := s.pool.Query(s.ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema=current_schema() AND table_type='BASE TABLE' ORDER BY 1`)
	if err != nil {
		s.t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			s.t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	out := make(map[string]map[string]int, len(tables))
	for _, table := range tables {
		r, err := s.pool.Query(s.ctx, `SELECT to_jsonb(t)::text FROM `+pgx.Identifier{table}.Sanitize()+` t`)
		if err != nil {
			s.t.Fatal(err)
		}
		out[table] = map[string]int{}
		for r.Next() {
			var row string
			if err := r.Scan(&row); err != nil {
				s.t.Fatal(err)
			}
			out[table][row]++
		}
		r.Close()
		if err := r.Err(); err != nil {
			s.t.Fatal(err)
		}
	}
	return out
}

// diffSnapshots lists, per table, the rows only in before (gone or changed) and only in after (new).
func diffSnapshots(before, after map[string]map[string]int) (removed, added map[string]int) {
	removed, added = map[string]int{}, map[string]int{}
	for table := range after {
		for row, n := range after[table] {
			if d := n - before[table][row]; d > 0 {
				added[table] += d
			}
		}
		for row, n := range before[table] {
			if d := n - after[table][row]; d > 0 {
				removed[table] += d
			}
		}
	}
	return removed, added
}

func hasAll(text string, parts ...string) bool {
	return !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(text, p) })
}
