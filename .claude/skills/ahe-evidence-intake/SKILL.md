---
name: ahe-evidence-intake
description: Collect exact Jira, Confluence, or other external provider objects, produce scope-preserving span-grounded evidence, and apply explicit decisions through exact source review. Use for external evidence intake, not news briefs, read-only queries, or repository code extraction.
---

# AHE External Evidence Intake

Use this workflow to turn connector-observed provider objects into reviewable
AHE proposals without moving connector logic or admission judgment into AHE
Core. For existing-evidence lookup, relation traversal or state interpretation,
use [the query skill](../ahe-evidence-query/SKILL.md) instead. The workflow below
uses real human decisions. Test approval stubs are confined to explicitly
authorized isolated experiments under the
[experiment protocol](../ahe-evidence-query/references/experiments.md).

The primary agent performs collection, intake, review preparation and readback
under the [shared division of work](../../../CLAUDE.md#agent-division-of-work).
Subagents may only return text challenging supplied material; they may not use
tools, research, read/write files or data, execute, or delegate further. A human
evidence decision does not change that division or authorize subagent operations.

## Engineering Evidence Is Not a Brief

For engineering intake, do not replace the requested evidence with a model's
short summary, selected highlights, or a sequence of summary chunks. Preserve
the in-scope requirements, conditions, exceptions, decisions, and status details
as readable grounded claims. Keeping the original body elsewhere does not
compensate for information omitted from the evidence being proposed.

Keep the two workflows separate. Brief provides a short reading orientation
for explicitly selected news/public events; it is not engineering extraction
or a completeness assessment. Do not convert provider content to `manual_text`
to bypass the external source contract, connector or capability. Repository code and git
extraction remain separate workflows.

## Preconditions

- Use the source scope from the current user request. When invoked explicitly,
  `$ARGUMENTS` may contain the source references and scope.
- Confirm that the required source connector and the trusted AHE ingestion MCP
  are available. Use the read-only AHE query MCP for proposal enumeration,
  source context and final readback when available. Exact native source review
  comes from `get_source_claim_review` in the separately authorized reviewer
  profile; Query context is not a substitute for that review display.
- Inspect the current MCP tool schemas before the first call. Treat the schemas
  as authoritative; this skill defines workflow and safety constraints, not a
  frozen JSON contract.
- If the source connector or required AHE tool is unavailable, stop and report
  the missing capability. Do not substitute a model-generated source.
- The standard executable requires an explicitly selected profile; it has no
  default. Use the [current profile inventory](../../../INSTALL.md#installation-scope)
  and discover the installed tools. For this intake sequence, use `intake` and
  the separate `source-claim-reviewer`. Intake exposes
  `submit_external_source`, `get_extractor_input`, and `submit_extractor_output`.
  A separately authorized reviewer exposes `get_source_claim_review`,
  `admit_reviewed_source_claim`, and `record_reviewed_source_claim_disposition`.
  Independent implementation/reference review uses a separately authorized
  `relation-reviewer`, described below. Legacy admission/disposition,
  generic derived-node writers are not enabled. Supersession and contradiction
  require their separately provisioned exact-review profiles.
  Exact-reviewed endpoints use the separately authorized profile below. Do not
  enable a legacy profile, change a launcher, or use direct SQL to work around
  a missing capability. See [installation scope](../../../INSTALL.md#bounded-external-intake-mcp-installation).

## Collect One Provider Object

Process each Jira issue, Confluence page, or other provider object as its own
source intake operation.

1. Read the object through the available connector.
2. Preserve the exact connector-observed text or JSON as `content`. Do not use a
   summary, paraphrase, inferred reconstruction, or rendered text copied from a
   model response.
3. Preserve the actual source system, namespace, object type, object ID, title,
   location, available source timestamps, content format and observation time.
   Record the actual connector identity.
4. Supply `revision` using the external collector's version or snapshot
   identification method. Provider versions and content digests are both allowed;
   AHE does not require provider issuance or prescribe a numbering algorithm.
   Do not label a collector-issued identifier as provider-issued.
5. Describe coverage honestly:
   - `full_document` has no limitations.
   - `exact_excerpt` and `truncated_document` state what was omitted in
     `limitations`.
   - Never infer global absence from partial collection.

Do not include credentials, access tokens, connector secrets, or private chat
content in the envelope or metadata.

For example, a stable API URL can identify the source object, with
`revision = "sha256:" + SHA256(response_body)` computed outside AHE over the
exact submitted UTF-8 body. Keep the object identity stable across observations.
No provider update timestamp, extra revision-kind field or archiving service is
required. AHE computes its own content hash independently of this opaque revision.
The digest identifies bytes; it does not establish provenance, coverage,
freshness or semantic replacement. A response containing per-request values
will have a different digest when those bytes change; retain those bytes.

## User-Controlled Granularity and Current Limits

The user chooses collection scope and desired claim granularity. Use the scope
already authorized; do not ask for it again. Each proposal must still state one
clear, supported claim and preserve its conditions, exceptions and uncertainty.
User-selected subsets are valid. If fitting a limit would materially narrow the
requested scope, explain the omission and obtain the user's choice before
submitting that narrower source. Do not silently substitute selected highlights
for a requested complete extraction.

The current external-intake contract is deliberately bounded:

- Source content is at most 512 KiB of UTF-8 bytes and 4,096 physical lines.
- External sources use `external-document-line-v1`, including
  `application/json`. Compact JSON is one span; escaped `\n` is not a physical
  newline. The caller cannot supply alternate span boundaries or JSON pointer
  selectors.
- A source-claim review display is at most 128 KiB for the complete serialized
  review package, including quotes, JSON escaping and metadata. A source or
  excerpt below that size is not automatically reviewable; the native getter
  must produce the complete valid display before a human decision.

Select a reviewable source scope before intake. Use a smaller genuine provider
object when it meets the task, or a user-authorized exact contiguous byte
excerpt with `coverage=exact_excerpt`. State the retained section and omitted
material in `limitations`; keep any known original position in review notes or
limitations without inventing unsupported MCP fields. Partial collection does
not establish global absence or complete extraction. If the task requires the
whole object and it cannot fit, report the unmet scope rather than treating an
excerpt as completion.

Preserve the selected bytes exactly. Do not replace them with decoded JSON/HTML
text, pretty-print, insert newlines, join disjoint excerpts, summarize or
reserialize them to create smaller spans. `application/json` requires the
submitted content itself to be valid JSON. For an exact raw fragment that is
not standalone JSON, use a
truthful supported format such as `text/plain` and disclose its JSON origin;
do not manufacture JSON wrappers. This is still external intake, not
`manual_text` or a model-generated source.

Keep the real source-object identity and the externally assigned revision. Different excerpts, or an
excerpt and the full body, can conflict under the same object/revision. Changing
only the request ID cannot fix that conflict. The external numbering method
must distinguish different captured content; identical content with different
source-level metadata can still conflict. Do not invent chunk object IDs,
overwrite the stored source, or silently replace an earlier excerpt. Diagnose
the conflict and follow the external numbering method for any new delivery.

For issue #25, the product decision is to keep these limits and let the user
control acquisition scope and claim granularity. Opening automatic JSON
segmentation, caller-defined catalogs or configurable/higher limits adds
identity, exact-review and replay complexity without sufficient benefit for this
workflow. Those extensions are not adopted capabilities. Do not enable or build
them as an intake workaround; preserve existing views, claims, review subjects
and receipts. Never trim a native display or bypass its approval boundary.

## Fix the Source in AHE

1. Create one non-secret request ID for the intended delivery. Retain it for an
   exact retry of the same payload. Never reuse it with changed payload data.
2. Call `submit_external_source` with schema version
   `external-source-envelope-v1` and the exact collected source.
3. Retain the returned source snapshot ID, extraction view ID, hashes, receipt
   timestamps, revision, and replay state.
4. If AHE reports that the same source-object/revision already exists with different
   content or provenance, stop. Re-read the connector data and revision; do not
   work around the conflict by changing only the request ID.

A repeated observation of unchanged content may use a new request ID and create
a new receipt over the same immutable snapshot. Changed content must carry a
new external revision and a new request ID. New IDs do not approve claims or
establish an independently reviewed replacement.

## Produce Grounded Proposals

1. Call `get_extractor_input` with the returned extraction view ID.
2. Treat the returned source bytes, hashes, and span catalog as authoritative.
3. Create zero or more candidate proposals:
   - Each proposal states one clear claim.
   - Every factual part is supported by cited span IDs.
   - Extract from the persisted source itself, not from a model summary.
     Preserve exact wording where practical. Any necessary wording adjustment
     must preserve meaning, conditions, negation, quantities, scope and unknowns;
     it is not permission to compress distinct facts into highlights.
   - Do not add unsupported facts, semantic change claims, deletion claims, or
     global coverage claims. Do not force a fixed number of summary sentences.
   - Conflicting source material remains conflicting; do not silently reconcile
     it.
   - Compare the proposed set with the requested source scope. List represented
     details and known omissions or unprocessed sections in the review notes.
     Explicitly requested subsets are valid; silently narrowing the requested
     scope is not. Limits or unavailable content must be disclosed, not worked
     around by summarizing or inventing completeness.
4. Call `submit_extractor_output` using a new request ID and the returned source
   snapshot and extraction view IDs.
5. Identify the producer as:
   - name: `claude-code-grounded-extractor`
   - version: `ahe-external-intake-v2`

   These producer fields identify Claude Code. Other agents must use their own
   approved producer identity; Codex uses its agent-specific wrapper overrides.
   Do not attribute another agent's extraction to Claude.
   Treat the version as the proposal-production contract version. Increment it
   when proposal selection or grounding semantics change, not for formatting-only
   edits to this skill.
   Version v2 makes scope-preserving extraction explicit. Preserve existing v1
   attempts and receipts; do not relabel or silently regenerate them.
6. Add bounded, non-secret extractor config only when it improves debugging.
   Supply `producer_session_ref` only if Claude Code exposes a stable opaque
   task or session reference. Omit it rather than inventing one.
7. When no grounded proposal is warranted, submit an empty proposal list and
   report the successful `abstained` result.

Source `coverage` describes what was collected, not how much the extractor
retained. A `full_document` source can still yield incomplete proposals.
Grounding, omission, and fabrication are separate checks: matching quotes and
no observed fabrication do not prove completeness. Coverage review is an
assistant check, not an independently measured recall guarantee. Keep its
notes outside the MCP payload unless the live schema explicitly supports them.

When the query MCP is available, read back the pending proposal records before
building review cards. If `proposal_count` is greater than one, list pending
records for the exact source snapshot; do not assume the single occurrence ID
in the submit response identifies every proposal. If query readback is
unavailable, disclose that limit and do not invent missing occurrence IDs.
An exact review response can supply the complete manifest for a known member;
use each member's own exact review before requesting a decision. Submitted text
or a hand-written card cannot substitute for the native review response.

## Human Review Stop

For each pending proposal, call `get_source_claim_review` with its exact
`extraction_attempt_id` and `proposal_occurrence_id`. Retain the returned
`subject`, complete manifest and exact display. The manifest identifies the
batch; it does not approve other members or prove coverage of the source.
Oversized, incomplete, conflicting or unavailable review material stops the
decision path; do not trim it or fall back to a legacy writer.

Before asking for a decision, inspect and retain the getter's outer
`conflict_candidates`. Source-review v2, derived/historical endpoint, initial
lineage registration and supersession getters automatically include each reviewed
statement and relevant statement ancestor; supersession scans only the replacement
statement, not the replaced claims.
Show each target's candidates and all scan/return/byte limits. This is live,
nonbinding advisory from the review's read snapshot, separate from the exact
display/subject and absent from decision receipts. Each target's
`pending_suggestions` lists other still-pending source statement proposals, for
example from the same batch; show them apart from admitted `suggestions` and
label them unreviewed. A replay display is historical;
its outer advisory is a new observation. See
[response contracts](../../../docs/QUERY_DELIVERY.md).

For older getters or review types without that field, call the separately
authorized `suggest_intake_conflicts` for each statement occurrence and retain
each result, or report that the check is unavailable. Selection is bounded:
each match route (lexical overlap, same object, same slot) keeps at most
`scan_limit` claims (default and maximum 1000). When a lexical route reports
truncation, `list_intake_conflict_candidates` with `route` `admitted_lexical` or
`pending_lexical` reads it to its end; show `total`, `dropped`, and whether
`governance_revision` changed across pages. Keep the
default or largest `scan_limit`, and when a route reports truncation, say that claims beyond it were
not evaluated. Report one of three states for each occurrence, together with the
scan/return limits, truncation and other coverage fields:

- candidates: the candidate claims with their match kinds and source
  coordinates; list `pending_suggestions` separately as unreviewed proposals,
  never as evidence;
- no candidates within the reported limits;
- check failed or unavailable (for example, the tool is not exposed in the
  current profile), with the error. Never report a failure as zero candidates.

Do not skip this step because candidates are only suggestions. The conflict
check is supplementary material, not part of the exact approval display: a
separate failed check or truncation does not by itself stop or permit the decision.
Report it and let the human decide; do not infer either outcome. Point out
candidates whose statements may be incompatible and offer a contradiction
review (see
[Independent Contradiction Review](#independent-contradiction-review-and-intake-suggestions)).
Candidates are not verdicts, and an empty result is not proof of no conflict.
A bundled getter failure means no complete new review was returned; follow the
existing stop rule for unavailable review material. A zero returned count after
byte omission is not a successful empty search. Retain the entire response if
the observed candidates must be audited; the decision receipt does not bind them.

Display the complete native review material for each numbered proposal. A
short navigation card may accompany it, but must not replace the exact display.
Include:

- proposal occurrence ID;
- proposed sentence;
- exact source excerpts and their span IDs;
- source title and location;
- externally assigned source revision;
- coverage and limitations;
- comparison with a prior revision when one is available, otherwise an explicit
  statement that no comparable prior revision was available;
- any uncertainty that affects interpretation;
- the conflict check state for each occurrence (candidates, no candidates
  within the reported limits, candidates omitted by the byte budget,
  `not_applicable` for repository code, or failed/unavailable) and its
  coverage limits;
- the extraction coverage notes, including known omissions, separately from
  the unmodified native display.

If a complete, valid human decision already exists for this exact unchanged
native subject/display, apply it without requesting the same decision again.
The primary agent may use an exact human decision supplied with the task when
all required fields and reviewer bindings are present; this does not authorize
subagent execution. Otherwise ask which proposal
numbers the human approves, rejects, or retains as `audit_only`, and wait for
that explicit decision and reason. A changed subject requires fresh review.
Do not interpret silence, a request to continue analysis, or approval of the
overall task as proposal admission approval. Approval of a selected claim does
not certify the completeness of the entire document's extraction. If a reason
is missing, ask for it; do not invent one.

## Apply the Human Decision

- Before a writer call, retain the exact attempt ID, returned `subject`, human
  decision and reason, and the authorized reviewer launcher binding in the
  permitted private work record. If they cannot be retained for an exact retry,
  stop before writing. Do not put private records or credentials in the repo.
- For explicit approval, call `admit_reviewed_source_claim` with
  `decision=approved`, the attempt ID, the returned `subject` unchanged as
  `expected_subject`, and the human's `decision_reason`.
- For explicit non-admission, use `record_reviewed_source_claim_disposition`
  with the same binding fields and `decision=reject` or `audit_only`.
  `reject` is the request value; the persisted outcome is `rejected`.
- The reviewer identity comes from the authorized launcher. Do not send a
  caller-selected reviewer, forge subject IDs, or add request/session fields
  that the live writer schema does not accept.
- Each call applies only to that displayed proposal. Batch membership,
  a previous approval, or a request to continue is not approval of other claims.
- If the outcome is uncertain, read back when possible and retry only the
  preserved identical subject, decision, reason and reviewer binding. Do not
  obtain a new pending review or resubmit extraction merely to recover a
  decision. Missing saved inputs or conflicting state requires a stop.
- Use Query readback for the final state; report missing readback explicitly.

## Independent Implementation and Reference Review

Use this only when the user authorized relation work and a separately
provisioned `relation-reviewer` is actually available. Do not reconfigure
another profile to obtain write access.

1. Read both admitted endpoints through Query. For `implements`, the current
   writer requires a derived specification and repository-backed Go code, with
   explicit rules for every derived layer and the complete AND ancestry.
   It does not create either endpoint or accept a source specification directly.
   For `references`, both endpoints must have qualified external source
   authority; v1 requires literal `[[ahe-ref:#anchor]]` or snapshot-pinned
   markers and exact `[[ahe-anchor:...]]` targets in the original source.
   Arbitrary URLs, Jira links and inferred mentions are unsupported. Never
   change captured originals or manufacture markers to pass the gate.
2. Discover schemas and call `get_implements_review` or
   `get_references_review`. Show the **complete native display**, including
   source excerpts, code path/revision where applicable, all rules, mapping,
   coverage and limitations. Graph connectivity or a model-written card is
   not a substitute. Also run `suggest_intake_conflicts` on the origin
   occurrence of each statement endpoint (for `implements`, the specification
   and its statement parents) and report the results as in the
   [Human Review Stop](#human-review-stop).
3. Obtain approval of this exact directed relation with a reason. Reuse a
   complete, valid existing human decision for the unchanged native subject;
   otherwise show the review and ask. Approval of the nodes, a prior relation
   or an instruction to continue is not edge approval. Rejection/audit_only
   means no relation write; this
   profile does not persist those relation decisions.
4. Only after explicit approval call `admit_reviewed_implements` or
   `admit_reviewed_references` with the returned `review`, unchanged
   `subject` as `expected_subject`, `decision=approved`, reason and a stable
   request ID. The launcher supplies reviewer identity. Do not submit a
   caller-authored receipt or graph as authority. Save the exact inputs for
   uncertain-outcome retries; a changed subject requires a new human review.
5. Query `get_relation_provenance` and inspect `implements_admission` or
   `references_admission`. Report the edge, independent receipt, replay state
   and limitations. Structural navigation is not truth, causal support,
   transitive implementation or currentness.

## Exact Endpoint Review

With the separately provisioned `endpoint-reviewer`, admit a source-backed
statement as `kind=derived_spec` through `get_endpoint_review` → explicit
human approval → `admit_reviewed_endpoint`. Supply the complete 1–32 sorted
admitted AND parents, explicit method/producer/trace reference and
`derivation.use_policy` (`current-action/v1` or `grounded-current-action/v1`).
The review and admission recheck that policy; diagnose blocked bases with the
[reason code reference](../../../docs/CURRENT_USE_GUIDANCE.md), without changing
policy or omitting parents to pass. Retain source
bytes and qualifications; do not invent a manual source for the derivation.
The same per-node limit applies to independent implements review. Complete AND
ancestry remains bounded to 64 nodes and depth 8, with unchanged byte/display
limits; do not omit parents or invent intermediate claims merely to fit a cap.

Inspect the getter's automatic `conflict_candidates` for the derived statement
and its statement ancestry, and report the results as in the
[Human Review Stop](#human-review-stop). Do not replace it with a hand-selected
subset or call its candidates approved relations.

Show the complete native display and ancestor source context. Nested
source-basis effects are provenance context, not source approval. Copy the
exact request and subject, the human reason and a stable request ID. Reviewer
identity comes from the launcher. Query the resulting node and
`endpoint_admission`. Parser-grounded `kind=repository_code` uses the same
reviewer without derivation.

Repository capture needs its own authorized `repository-intake` launcher,
fixed root/identity and exact commit. It stores tracked Go bytes and parses
pending proposals without running code, fetching data, calling models or
activating a generation. Query returned IDs or `lifecycle_scope=all`.
Neither repository access nor launcher reconfiguration is implied by relation
review permission. For a human `reject` or `audit_only`, call `record_reviewed_endpoint_disposition`
with the unchanged `review`, `expected_subject`, human reason and stable
`request_id`. This terminally records that occurrence and creates no canonical
node or edge. Preserve the complete request for uncertain-outcome retry. Show
`lifecycle` alongside the historical display; `exact_replay_only` requires the
original decision, never a new review. Query its occurrence to read
`endpoint_disposition`. Source disposition is not a workaround for endpoints.

## Exact Historical Derivation Review

Use only a separately provisioned `historical-derivation-reviewer` for an
explicitly requested historical judgment. A new conclusion need not appear in
source text. Retain the actual proposal carrier and complete declared AND parents,
source excerpts, method, producer, trace, scope and limitations; quotes belong to
premises. Never invent a document containing the conclusion.

Call `get_historical_derivation_review` with 1–32 unique sorted parent IDs
and the derivation metadata. Show the entire native display, including governance
states and each derived ancestor's own carrier. Withdrawal, supersession,
contradiction or incomplete extra assessments are disclosed; broken source or
ancestry bindings still reject a fresh write. The system does not judge entailment.
Show and retain its automatic live `conflict_candidates` separately from the
historical approval display/subject, following the same coverage rules above.

After an exact explicit human `approved`, `reject` or `audit_only` decision and
reason, call `apply_historical_derivation_decision` with the unchanged review,
subject and stable request ID. Reviewer comes from the launcher. Do not send
`use_policy`, `use_class` or `reviewer_id`, even empty. History is permanently
ineligible for current use, including required descendants; no promotion exists.
Current gate failure alone does not authorize this different purpose.

Query `get_evidence_governance_history` with `kind=historical_derivation` and the
original proposal occurrence. Preserve exact retry inputs and distinguish terminal
receipt replay from new approval. Qualified manual parents need native optional
`manual_review_profile` at their first source-only capture, not retrofitted metadata.
See [the historical and manual qualification contract](../../../docs/HISTORICAL_DERIVATION.md).

## Reviewed Fresh-v2 Supersession

Use only a separately provisioned `supersession-reviewer`. Keep the new external
source claim pending and select its exact occurrence, complete 1–64 older
external source-claim targets and six-field source-object/slot basis. Call
`get_supersession_review`; show its complete native display, exact new/old
quotes and source revisions, coverage/comparison limits, full target set and
CAS head. Show and retain the outer `conflict_candidates` separately from the
exact review; the replaced claims are not scanned. The stable semantic slot and replacement meaning require human review;
revision order does not establish them. After explicit approval and human reason,
copy the returned `display.request` as `review`, `subject` as `expected_subject`,
and send `admit_reviewed_supersession` with `decision=approved` and stable
`request_id`. Launcher-owned reviewer identity is not a tool argument.

Read the returned receipt and Query currentness with its lineage key. The entire
replacement and receipt commit together. Preserve the original request for
uncertain outcomes; exact replay remains available after later head advancement.
Pending fresh reviewed v2 uses `proposal → governance → supersession head`.
Historical replay keeps its proposal lock and complete exact/native-authority
verification, but does not acquire that fresh governance fence. This exception
does not remove locks from other governance APIs or turn a receipt into current-use
permission; see the [shared contract](../../../CLAUDE.md#reviewed-supersession-and-endpoint-disposition).
A head/subject conflict requires a fresh review and new decision. An
`exact_replay_only` display is historical material. Already ordinarily admitted
new claims, repository code and derived endpoints are outside fresh-v2. Never
substitute legacy tools, generic edges, fake source revisions or SQL.

Choose a documented, stable slot for one independently replaceable fact/aspect
inside the external source object, not for its revision or claim record ID.
Several facts in one function/test may need separate slots. The complete target
set covers the approved replacement scope; it need not include unrelated claims
from that source object. All six basis fields determine the lineage key, while
their semantic suitability still requires human review.

Fresh-v2 requires matching old/new source-object identity in all four provider
fields. A fresh pending replacement retains the same source object and its
externally assigned revision; a new revision alone does not justify replacement.
Do not rewrite connector identity to bridge per-commit IDs, file
moves or a changed ID scheme. An already ordinarily admitted newer claim is not
retrofitted or retired by this flow; disclose any duplicate admitted history.
There is no redundancy marker or cross-object identity-migration operation in
this profile. See [stable slots and existing stores](../../../INSTALL.md#stable-slots-and-existing-stores).

Successful replacement does not guarantee closure or current-use eligibility.
Every admitted external source claim in the source-object manifest needs a
reviewed lineage assignment, possibly in a different semantic slot. Assignment
comes from justified fresh-v2 replacement, or the separately reviewed
initial-registration route below (one claim per review). There is no arbitrary
mark-current writer.
Do not replace unrelated claims together or split a real provider object merely
to close a lineage. Withdrawal alone does not remove an unclassified claim from
the manifest. In fresh-v2, old targets become superseded; reassess the replacement,
and do not revive its predecessors when it is withdrawn. Initial registration
instead retains C and requires reassessing that same C under the complete policy.

For unchanged same-C observations, do not self-target or assign a new revision
merely to claim a semantic replacement.
A separately provisioned `initial-lineage-reviewer` can register first membership
only for an unclassified admitted external source claim and an unused lineage.
The system selects the contract: `core-initial-lineage-registration/v1` when C is
the only admitted claim of its source object, `core-initial-lineage-registration/v2`
when the object has other admitted claims. v2 puts C in a new slot, replaces nothing
and lists every other claim in the review; the slot name is not proof of fit, AHE
does not check compatibility with the other claims, and other unclassified claims
keep the object incomplete. A new version of an existing slot uses
`get_supersession_review`, not this registration.
A withdrawn claim may also register. Registration does not undo the withdrawal;
show the review's `current_withdrawal` line, and note that a later restore may
make the claim current. See
[Registering a withdrawn claim](../../../docs/INITIAL_LINEAGE_REGISTRATION.md#registering-a-withdrawn-claim).
Call `get_initial_lineage_registration_review` with C, the persisted
original snapshot/view receipt and six-field basis; display the entire native
review for independent human approval. Show and retain the outer
`conflict_candidates` separately from the exact review. Copy returned `request` as `review` and
`subject` as `expected_subject`; send `apply_reviewed_initial_lineage_registration`
with `decision=approved`, stable `request_id` and human `decision_reason`.
The launcher supplies identity. Source-admission approval is not this decision.
Keep the exact request for retries; changed subjects need fresh review. C,
its admission and derived parents stay unchanged, as does the v2 head. The repeated
pending occurrence remains pending. Read joint currentness and reassess all
bases; receipt IDs and timestamps do not prove provider recontact or freshness.
See [registration limits and native authority](../../../docs/INITIAL_LINEAGE_REGISTRATION.md).

When Query returns `unclassified_currentness`, `incomplete_currentness` or
another blocked/excluded reason, follow the
[current-use prerequisites and stop conditions](../../../docs/CURRENT_USE_GUIDANCE.md).
If a genuine eligible pending replacement, faithful same-object identity,
complete semantic target set, exact human decision or authorized reviewer is
unavailable, stop that write/current-use path and report the missing condition.
After an authorized change, read currentness and reassess all affected bases
under the same policy; a closed lineage can still have an ambiguous frontier
or fail another gate. Do not treat a reason code as automatic write approval.

## Relations and Repository Extraction Are Separate

Source intake/review does not itself expose endpoint admission. Generic derived
admission and repository activation remain disabled. If the task
needs these capabilities, report the unavailable workflow and stop. Do not
substitute an ordinary statement, generic edge, fake replacement node, legacy
profile, or direct SQL. External revision order alone does not prove semantic
replacement. Internal relation theory remains in
[system design](../../../docs/SYSTEM_DESIGN.md#graph-relations-and-versions); it is not permission to
execute a disabled writer. Repository code extraction is outside this skill.

## Completion Report

Report results per provider object and proposal:

- source snapshot ID and extraction view ID;
- source-object identity and externally assigned revision;
- extraction attempt and proposal occurrence IDs;
- admitted canonical reference and admission decision ID, when admitted;
- rejected, `audit_only`, abstained, replayed, conflicted, or unprocessed state;
- coverage, limitations, and any missing readback capability;
- extraction coverage notes and known omissions, separate from source coverage;
- the exact reviewed subject and resulting decision ID when a decision was made;
- the conflict check state shown for each statement and its limits; the decision
  receipt does not record it, so retain the complete getter response separately
  when that observation needs an audit record;
- any requested relation or repository workflow that was unavailable.

Do not claim that AHE cryptographically or independently verified the human
review conversation. The cooperating agent is responsible for showing the
review cards and waiting for the decision.

## Independent Contradiction Review and Intake Suggestions

The separately provisioned `contradiction-reviewer` exposes
`get_contradiction_review` and `apply_reviewed_contradiction`. Discover their live
schemas. Select both admitted endpoints, grounded rationale when available,
explicit scope/conditions, producer identity and symmetric `contradicts` effect.
Show the entire native display with sources and limitations. Run
`suggest_intake_conflicts` on the origin occurrence of both endpoints and report
the results as in the [Human Review Stop](#human-review-stop); other candidates
may belong to the same disagreement. Node admission is
not relation approval. Only after an explicit human `approved`, `reject` or
`audit_only` decision and reason, copy unchanged `display.request` as `review`
and `subject` as `expected_subject` with a stable request ID. Launcher binds the
reviewer. Preserve exact inputs for retries; changed subjects need new review.
A getter reserves nothing. A decided pair is not reviewed again by itself;
`exact_replay_only` is historical material, not new approval. Never duplicate
nodes to bypass it.

A rejected or audit-only pair is reopened only through the separately
provisioned `contradiction-reopening-reviewer`
(`get_contradiction_reopening_review`, `apply_reviewed_contradiction_reopening`).
Use that pair's contradiction proposal ID as `target_id`, `operation=reopen`, and
`basis_spans` under the same rule as edge withdrawal below. Show the complete
native display with the earlier decision and wait for an explicit human decision
and reason. Reopening creates no edge: afterwards run the ordinary contradiction
review again with a new `proposal_request_id` and show its `reopened_from`.

An erroneously approved `contradicts` edge is corrected only through the
separately provisioned `contradiction-withdrawal-reviewer`
(`get_contradiction_withdrawal_review`, `apply_reviewed_contradiction_withdrawal`).
Use the canonical edge ID as `target_id`. A withdraw must cite `basis_spans`:
exact persisted spans from either endpoint's retained sources that show the
approval was mistaken; never invent or paraphrase them. Show the complete native
display, including the original approval and the cited text, and wait for an
explicit human decision and reason. Withdrawal keeps the edge and both
endpoints, decides no endpoint and does not revisit earlier refusals; a restore
needs its own review. If the tools are absent, stop and report it.

Intake's read-only `suggest_intake_conflicts` can supply bounded candidates from
a persisted statement occurrence. Inspect each matching basis, scan/return limits,
truncation and source coordinates. A caller-declared slot hint is not a lineage
binding. Lexical overlap is not a contradiction verdict; no candidates is not
proof of no conflict. Suggestions never admit, withdraw or supersede evidence.
