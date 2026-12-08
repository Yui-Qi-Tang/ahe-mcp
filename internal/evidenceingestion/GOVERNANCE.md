# Evidence governance — Issue #18, Batches 1 and 2

Schema 58 and role policy v9 add native append-only stop-use and source review.
These contracts preserve original evidence, admission, source bytes, relations,
AND parents and historical receipts. Code approval does not authorize a real
review decision or an operational migration.

## Separate semantics

- `withdraw` prevents new current use of one admitted source/derived claim;
  `restore` clears that withdrawal alone. Neither decides truth. Optional
  independently admitted correction IDs are navigation, not replacement edges; see the
  [removed-subject example](../../docs/CURRENT_USE_GUIDANCE.md#withdrawing-a-claim-whose-subject-was-later-removed).
- An explicit reviewed contradiction pair blocks current use while the other
  endpoint is explicitly current and not withdrawn. A blocked peer cannot make
  its own conflict disappear. Components do not imply additional pairs.
- Supersession keeps the existing same-object, six-field lineage and verbatim
  fresh-v2 contract. A withdrawn replacement does not revive its predecessor.
- Source assessments bind one exact snapshot/hash and original declarations.
  Retained-byte integrity, source correspondence, declared coverage
  and statement support are separate findings. A statement-support finding does
  not establish provenance or automatically withdraw every bound claim.
  Missing originally declared source revision makes historical comparison inconclusive.
  Comparison snapshots and their retained bytes are shown in the native display.
  Each finding names its assessed field. An optional corrected fidelity/coverage
  value annotates a failed declaration; it never changes the original envelope
  or supplies a positive check. Schema acceptance remains separate from these
  human-reviewed findings. Comparison material identities remain visible to the human reviewer; matching
  revision text alone does not prove correspondence.
  Re-grounding requires independent capture/admission; no text-match relinking.

External collectors assign source revisions, including content digests. The
`provider_revision` wire field and `provider-revision-correspondence/v1` criterion
retain their historical names for compatibility; they do not authenticate the
issuer. Correspondence still assesses the original `content_fidelity`
declaration against the exact source snapshot and comparison materials. A digest
or matching revision is a binding, not a positive finding. Existing findings
retain their original displays, methods, materials and limitations. For external
sources, a missing original `external_revision` stays missing; another stored
version field cannot supply it retroactively.

Updated governance review wording changes the subject of a new review, including
withdrawal displays and affected batch manifests. Obtain a fresh display and decision for an uncommitted old
subject. Committed receipts retain their original bytes and support only the
unchanged historical retry; they are not rebuilt with the new wording.

## Native review and authority

Provision `withdrawal-reviewer` and `source-assessment-reviewer` separately.
Each profile can SELECT the verified store and INSERT only its own event table;
neither can mutate sources, canonical nodes, admission, parents or the other
profile's events. The launcher supplies the reviewer ID. As for existing native
writers, these are trusted Go review routes, not DB authentication of a human.

Use `get_withdrawal_review` / `get_source_assessment_review`, display the entire
unchanged subject, then submit the returned request to the corresponding
`apply_reviewed_*` with an explicit approval, human reason and stable request ID.
The display includes the non-secret store identity, exact target, retained
source material, prior event chain, expected revision/previous event and effect.
Old condensed/mislabeled sources remain withdrawable without a new verbatim
intake precondition. A changed subject or per-target CAS requires new review.

Review preparation reserves space for the complete serialized event, including
JSON escaping and the maximum legal decision fields, within the DB's 1 MiB limit.
An event stores the exact serialized display, subject, decision/reviewer/reason,
request identity and predecessor. Row updates, deletion and truncation are
forbidden. Exact retries return the original receipt even after later governance
changes; changed arguments cannot reuse a request. Source resolutions explicitly
name earlier events on the same snapshot and reassess every criterion in each
referenced event; an unrelated pass cannot erase an omitted failing dimension. Unresolved conflicting findings remain
visible; a later timestamp or pass does not silently erase an earlier failure.

## Query, cache and consumers

For returned reason codes, conditional review flows and stop conditions, use
the [current-use guidance](../../docs/CURRENT_USE_GUIDANCE.md). A reason code
does not authorize a write or promise that a supported repair exists.

`get_evidence_record` (canonical ID or an admitted proposal occurrence), `open_canonical_read_view` and
`get_evidence_use_state` expose `evidence-use-projection/v2` from one unfiltered
repeatable-read cut. Admission, withdrawal, source findings, currentness, time,
actual incident pairs and recursive AND dependencies remain separate. Original
external declarations are labeled as declarations. All claims actually bound to
an assessed source inherit the assessment, including statements that happen to
be correct. No object-ID-wide heuristic is used.

The adapter loads the scope that assessing the requested IDs reads: those IDs,
their complete AND ancestry, every contradiction incident to that closure, each
conflict peer's own state (not its ancestry), and the sources, lineages and
withdrawals of those nodes. Store size outside that scope does not bound a read.
Each scope is bounded to 10,000 nodes, 100,000 parent rows and 100,000 incident
contradictions, plus 10,000 events per target. This is deliberately conservative:
RLS, missing authority, cycles or exceeded limits yield an error/unknown, never
an empty complete result. Display depth does not bound governance ancestry or
incident conflict peers. Do not raise a completeness flag on a truncated query.
The snapshot and its `state_digest` describe that scope, so the same cut yields
different digests for different requested IDs. Rows outside the scope are not
validated by that read.

New read-view handles include the governance digest, so event-only changes
produce new handles while existing cached views remain immutable historical
reads. A cached view, prior receipt, verification report or SAT result is not a
new-use permit.

For use as a current action basis, select an explicit versioned purpose in
`get_evidence_use_state` and `check_current_evidence_plan`: `current-action/v1` or
`grounded-current-action/v1`. The grounded purpose additionally requires passing
retained-byte integrity, source correspondence and coverage checks; missing, disputed
or inconclusive mandatory checks block use. Neither an omitted policy nor an
unknown/historical policy is a default clearance. After generating a plan/SAT
result, call `check_current_evidence_plan` with the same purpose, every action and
its explicit canonical basis IDs. The server rereads state and evaluates all AND
ancestors; one failed premise cannot be hidden inside a derived wrapper.
`accepted=false` is a governance rejection, not UNSAT. `accepted=true` means
the declared basis IDs pass the selected policy at the assessed state and time.
The action manifest contains action IDs and basis IDs, not executable action
content. A pass does not validate the action, establish semantic entailment or
detect omitted premises. Existing consistency/SAT profiles retain diagnostic
semantics and must not stand in for this action gate.

New public `derived_spec` requests require `derivation.use_policy`; the exact
review binds that selected policy and the scoped governance material in its
native display. Omission is retained only for replay of historical terminal
requests that predate this field.
The public `derived_spec` endpoint review includes the scoped use policy/state,
and `AdmitReviewedEndpoint` rechecks both parents and its own bound source inside
the committing transaction. Unclassified source currentness blocks new current
admission. Internal legacy historical materialization remains internal and
confers no current-use authority; public runtimes do not enable that route.
A caller cannot downgrade the public action/derived gate with a historical flag.
This gate limits the public entry point to current-use derived admission; it
does not redefine every admitted canonical record as currently usable. Human
review must still judge the derived claim's support, scope and conditions.
The gate is an additional governance check, not an entailment proof.

Every relevant canonical, admission, supersession, source and extraction binding
write first updates the same store head via statement triggers. Current derived
admission obtains this lock before reloading native review and retains it through
commit. Thus phantom edges, new ordinary claims and source findings serialize
with the check. A stale RR snapshot fails/retries rather than using stale state.
The review subject covers scoped state, not unrelated global revisions.

The guarantee concerns governance data through this transaction and eligibility
at the recorded assessment time. Wall-clock expiry can advance independently;
there is no lease for future execution. External actions after commit require a
separate coordination contract. Historical replay performs no new admission.

### Consumer responsibilities

AHE owns the recorded governance state, its policy evaluation and the guard on
its own committing transaction. Consumers use those authoritative assessments;
they must not turn unknown state into currentness or replace the guard with a
prior local check. Consumers own the mapping from evidence to actual actions:

- Select the policy required by the intended use and supply every action's
  complete basis. Omitting a premise or changing the purpose to obtain a pass
  does not make the action supported.
- Check that the evidence supports the action under its actual scope and
  conditions. Review of the canonical derived claim remains a separate
  obligation before admission; action review cannot repair an unsupported claim.
- Recheck required external revisions/content and current governance before
  current use. Coordinate subsequent external execution, including intervening
  changes and expiry; AHE supplies no execution lease or cross-system atomicity.
- Keep historical cache reuse separate from current-use clearance. An unchanged
  verification report can remain valid for its original inputs while current
  eligibility changes. Neither a cache hit, SAT result nor admission receipt
  replaces the current basis check.

For example, `D = AND(A, B)` may be admitted while its parents are eligible.
Withdrawing A later preserves D's admission and receipt, but blocks D's current
use through its ancestry. An admitted-only consumer would still be wrong to
execute using D. Verify each consumer's actual read and execution path; passing
the admission guard or the AHE integration suite does not establish that an
external consumer enforces this boundary. Historical inspection and consistency
diagnosis remain distinct uses; they do not authorize a new current-use write.

## Interim records and batch migration

`InterimGovernanceRecord` (`interim-evidence-governance/v1`) separates exclusion,
source assessment and verification records. Keep it append-only by record ID,
revision and predecessor hash. Include store/claim/hash/occurrence or exact source
coordinates, purpose/scope/reason/outcome, original versus actually checked
materials, historical human reviewer/time, limitations and explicit missing
fields. Checker name/version/time are required when a checker was used. A purely
human exclusion needs no invented checker, check run, criterion or freshness
rule. Source findings and verification records require the actual checked
materials, criterion/version and check time; verification also needs its
freshness rule. Genuinely unavailable history remains an explicit missing field
and blocks migration. Keep the original local record.

`prepare_*_batch` accepts `items: [{record, reason}]`, keeping each original
historical reason separate from the proposed reason for this new decision. It
is read-only: it checks coordinates, hashes, gaps and duplicates, and returns
an `evidence-governance-batch/v1` manifest, its subject and native reviews.
The manifest binds the exact ordered item set (including blocked/verification
records), original records/fingerprints, proposed reasons, native operations,
subjects and stable request IDs. Show it together with the unchanged native
displays. Manifests are limited to 50 items and 256 KiB; split larger review sets.
Local historical approval does not approve this display or impersonate the new
launcher reviewer. Verification-only reports cause no governance write.

`apply_reviewed_*_batch` requires the unchanged `manifest`,
`expected_manifest_subject` and only the explicitly approved `approved_items`.
Copy the returned manifest without rewriting its historical JSON. Its input
schema accepts the serialized history's null optional arrays and exact zero
native request for an omitted operation. This preserves existing record hashes
and batch subjects; it does not authorize a native operation. Executable native
requests and approved decisions retain the strict profile schema. Blocked and
verification-only records stay in the manifest but cannot be applied.
Changing the set, material, native subject or proposed reason requires new
review. Each item has
its own transaction and reports applied/replayed/conflict/failed (or committed
with readback failure). Receipt bodies retain the local record/revision/hash
reference plus the batch subject; retain the original manifest for audit and
Query reads back each history. Retry uncertain results with exactly
the same inputs. The original manifest can replay committed items or apply an
unaffected item whose native subject is still unchanged. A stale item must be
prepared/reviewed anew, independently of other successful items.
No batch atomicity or implicit approval is assumed. Keep local
enforcement until native readback and the actual current-use consumer both pass.

`evidenceuse.ReuseVerification` requires the same claim/hash, criterion/version,
scope and complete material set, plus a live consumer-owned revision/content
recheck on every prospective hit. Stored hashes alone never hit. A semantic
cache hit cannot clear withdrawal/source findings or skip the final action gate.
No new provider-fetch authority is implied by a cache record.

## Acceptance evidence

The synthetic integration suite covers append-only history, CAS/replay, scoped
source resolution, AND propagation, missing visibility, permission boundaries,
stale RR rejection, batch manifest tampering, mixed per-item outcomes and actual
Query/MCP/derived consumers. Real concurrent DB sessions test both
commit orders for withdrawal, ancestor/own-source correction, contradiction,
supersession and new classification/source binding. Tests observe actual lock
blockers and verify either admission rejection or subsequent loss of current use.
Both governance profiles validate minimal prepare inputs and the actual returned
mixed manifest against their published MCP schemas before an unchanged apply
and exact replay. Fixtures include human-only exclusion, source findings,
verification-only reports and blocked records; Query confirms only approved
native events were appended.
Migration/readiness checks verify exact function
bodies, triggers, columns and constraints. Rollback refuses populated governance
history. Private run records under `lab/issue-18` identify the checkout, test
selection and limitations. The implemented Batch 3 and 4 contracts are described
below.

## Independent contradiction review (Batch 3)

`contradiction-review/v1` binds the exact two admitted records, their available
retained sources (including source-backed AND ancestry), optional grounded
rationale occurrence, rationale, declared scope/conditions, producer, symmetric
`contradicts` effect, store ID and governance revision. No semantic verdict is
inferred. A bounded display that cannot fit its receipt is refused, not truncated.
Getters are read-only: an abandoned preview does not consume a pair. Applying an
explicit independent decision creates the existing pair-v1 proposal and terminal
decision atomically with `reviewed-contradiction/v1` receipt, and with one edge on
approval only. Existing pending pairs require identical legacy payload; native
scope/conditions are additional exact review material, not a new pair identity.

Only `contradiction-reviewer` exposes this path. Its role can INSERT the immutable
receipt command, with no direct canonical/proposal/decision DML. The fixed SQL
trigger restricts effects to that pair. A deferred decision-to-receipt FK makes
receipt collision/ignore or later transaction failure roll back all effects.
Repeatable-read reconstruction takes the shared governance lock before lookup;
exact request replay precedes current-state checks. Changed inputs/reviewer/reason
or terminal re-decisions conflict. A global revision change conservatively stales
an uncommitted review, including unrelated changes; it does not invalidate the
historical receipt. Two concurrent exact retries preserve one original decision.

Query exposes native receipt/display through the existing contradiction proposal
and relation provenance records. Endpoints remain admitted; this relation alone
neither decides which endpoint is false nor changes withdrawal/supersession.
Current-use consumers still apply Batch 2's conflict policy. Component membership
never manufactures pairwise edges. A terminal decision is never rewritten.

### Contradiction pair reopening (schema 64)

A rejected or audit-only pair can be reviewed again after governance kind
`contradiction_reopening` (`operation=reopen`, `expected_revision=0`) is approved
for that proposal ID with 1–32 `basis_spans`, under the same span rule as edge
withdrawal below. Each proposal round is reopened at most once. The event
creates no edge and changes no use state. The next contradiction review of the
pair is a new round: its proposal ID is derived from the reopening event, the
database alone sets `reopens_proposal_id`, and the display carries
`reopened_from`. That round is decided, receipted and replayed like any other;
if it is rejected it can in turn be reopened. Legacy terminal pairs without a
native receipt can be reopened the same way. Reopening, like a new review,
requires both endpoints to be `source_claim` or `derived_claim`: a stored pair
with any other endpoint kind cannot be reopened (`unsupported_admission`), while
reopenings already recorded stay readable and replay exactly. The domain API
enforces this, not the database guard. The separately provisioned
`contradiction-reopening-reviewer` exposes `get_contradiction_reopening_review`
and `apply_reviewed_contradiction_reopening` and is the only profile with INSERT
on `canonical_contradiction_pair_reopenings`.

### Contradiction edge withdrawal (schema 64)

An erroneously approved `contradicts` edge is corrected by an append-only event
chain on the edge, never by deleting or rewriting it. Governance kind
`contradiction_withdrawal` targets the canonical edge ID with `operation`
`withdraw` or `restore`, strictly alternating under the usual revision CAS.
A withdraw must cite 1–32 `basis_spans`: exact persisted spans of the sources of
either endpoint, including AND ancestry. The database guard checks that each
span exists, belongs to such a source and matches the displayed hash; whether the
spans show the approval was mistaken is the reviewer's judgment. A restore takes
no basis and requires an active withdrawal. While the newest event is a withdraw,
current-use assessment omits the edge, so it no longer yields
`active_contradiction`; the edge, its approval and receipts stay readable, and
`get_evidence_governance_history` returns the chain. Nothing is retroactive:
admissions refused while the pair was active must be submitted again.

The separately provisioned `contradiction-withdrawal-reviewer` profile exposes
`get_contradiction_withdrawal_review` and `apply_reviewed_contradiction_withdrawal`
and is the only profile with INSERT on `canonical_contradiction_edge_events`.
It has no batch tools, and cannot approve pairs, reopen pairs or withdraw
claims. `supersedes` edges are outside this contract.

## Bounded intake conflict suggestions (Batch 4)

`suggest_intake_conflicts` accepts one successful persisted statement occurrence,
`limit` (default 20, maximum 100), `scan_limit` (default 1000, maximum 1000), and an
optional six-field `basis`. The output contract is
`intake-conflict-suggestions/v2`. At one read-only repeatable-read cut it selects
admitted source/derived claims per match route (`routed-candidate-selection/v1`):
lexical overlap, same external object and same declared slot each keep at most
`scan_limit` claims, and direct relations add their endpoints. Lexical selection
keeps the claims sharing the most countable terms (terms without hiragana),
then canonical ID. The existing matcher
then evaluates the union. It reports the selected (`scanned_claims`), matched and
returned counts, each route's selected count and truncation, scan/result
truncation, relation and slot bounds, lexical truncation, available
object/anchor/slot basis and store/revision.

Candidates include exact claim/proposal/source coordinates, original statement,
external identity and each matching basis. Object matching requires all four
non-placeholder provider coordinates; unrelated `unknown` values do not coalesce.
Slot matches use persisted lineage membership or a clearly labelled caller hint
whose object matches the proposal's source; a hint does not assign that proposal
to a lineage. Existing-relation matches show only actual direct
contradicts/supersedes edges of an admitted input, including direction and
provenance. Pending inputs have no relation anchor. No transitive clique is built.

Lexical matching uses lowercase words and Han bigrams, at most 256 distinct terms
per statement and at least two counted shared terms. The counting rule
(`lexical_count_rule: structural-term-count/v1`) uses no word list: terms
containing hiragana (Japanese particles and inflection) do not count, and
overlapping bigrams of one word count once, so 提款卡 (提款, 款卡) is one term
while 詐騙 and 電話 are two. `shared_terms` still lists every shared term and
`counted_terms` gives the counted number. A rule that adds word lists needs a
new label. Ranking prioritizes direct relations, slot, object, then counted
shared terms; it is not truth confidence. A truncated route can
miss relevant claims, and other records, omitted extraction and external
revisions are not searched. The SQL lexical route counts only countable query
terms and does not merge overlapping bigrams, so its count is never below the
matcher's; selection order under truncation can therefore differ slightly from
the final ranking. The SQL lexical route splits and case-folds text
with the same Unicode tables as the Go matcher, independent of the database
collation. `lexical_candidates_truncated` counts route-selected
claims whose own vocabulary exceeded 256 terms (v1 counted every scanned claim).
The SQL route compares uncapped claim text, so such a claim can be selected and
still fail the capped matcher, exactly as it did under v1. RLS/inaccessible query failure is an error rather than an empty result.

`pending_suggestions` separately lists other pending statement proposals from
successful source extraction (the source-statement test of migration 51),
excluding the input occurrence. Lexical overlap and same external object each
select at most `scan_limit` proposals, by the same SQL term split and ordering;
there is no slot or relation route, because pending proposals have neither. The
same matcher and ranking apply, at most `limit` are returned, and
`pending_coverage` reports selected, matched and returned counts and
truncation. These are unreviewed candidates, not evidence. Rejected,
audit-only, admitted and repository proposals are not listed, and a decision on
the input proposal decides none of them.
No suggestions is never proof of no conflict. Suggestions do not create any
proposal, relation, admission, withdrawal, source assessment or supersession;
an independent exact human review remains necessary for every relation decision.

### Paged lexical candidates

`list_intake_conflict_candidates` reads one route of the lexical selection to
its end, one page per call, so a truncated `lexical_truncated` or
`results_truncated` route can be read completely. It is a separate read-only
tool in the same profiles as `suggest_intake_conflicts`, whose requests and
replies, and the review-bundled `review-conflict-candidates/v2`, are unchanged.

The request takes `proposal_occurrence_id`, `route` (`admitted_lexical` for
admitted source/derived claims, `pending_lexical` for other pending source
statement proposals), an optional `cursor` and `page_size` (1–1000, default
100). The output contract is `intake-conflict-candidate-pages/v1`. Rows are the
lexical route's rows with at least two shared countable terms, in the same
database order (shared terms descending, then ID) and with the same SQL term
split as the bounded route, but without the 1000-row cap. One statement reads
`page_size + 1` rows after the cursor and counts the whole route (`total`).
Each row then goes through the existing matcher; a row that fails the
two-counted-term rule is counted in `dropped` and not listed, so
`returned + dropped` is the number of rows the page processed. The encoded reply
(the MCP tool response before transport wrapping) is kept within 1 MiB: when
the next listed item would exceed it, the page ends early with `ended_by_size`
true and `next_cursor` after the last processed row, so no row is repeated or
skipped. Every page processes at least one row; a single item larger than the
budget is returned alone. No statement byte limit in the domain layer rules
this out, and an item also carries its matches' edge provenance. Each listed item has the same shape and
`matches` as `suggestions` or `pending_suggestions`, including object, slot,
relation and lexical bases; slot matches use recorded lineage membership only
(no caller hint). Pages keep database order, not the suggestion score order.
Object, slot and relation routes are not paged.

`next_cursor` is an opaque encoding of the page's last row (shared count and ID)
bound to the proposal occurrence and route; it is absent and `complete` is true
on the last page. A cursor of another occurrence or route, or a malformed one,
is rejected as invalid input. Each page runs in its own read-only
repeatable-read transaction and returns `store_id` and `governance_revision`;
pages are not one snapshot. An admitted claim's text is immutable, so its
position never changes; a claim admitted during paging appears only if it sorts
after the current position, and a pending proposal decided during paging leaves
later pages. A changed `governance_revision` shows that state moved; whether to
read again is the reviewer's decision. A proposal with fewer than two countable
terms has an empty complete route. `lexical_input_truncated` is true on every
page when the proposal has more than 256 distinct terms; the route then uses only
the first 256, so claims sharing only later terms are not listed. Every page scans the whole table, so its
time does not depend on its position; paging bounds the reply, not the work.
