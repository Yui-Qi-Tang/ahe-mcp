# Query response detail and review conflict context

These contracts control material returned to a consumer. They do not change
admission authority, current-use policies, retained sources or execution rights.

## Assessment-only Query responses

`get_evidence_use_state`, `get_evidence_record` and `open_canonical_read_view`
accept optional `use_state_mode`:

| Value | Response |
|---|---|
| Omitted or `full` | Existing response, including the complete use-state snapshot when present. |
| `assessment_only` | Unchanged complete assessment, plus `evidence-use-summary/v1` context; the governance snapshot is omitted. |

For example:

```json
{"canonical_ids":["canon-node:example"],"policy":"current-action/v1","use_state_mode":"assessment_only"}
```

For `get_evidence_use_state`, the result is the summary itself. Record and open-view
responses contain `use_state_summary` instead of `use_state`; their existing record,
source/provenance and bounded graph artifact remain available. A pending occurrence
without a use projection has neither field. Null, empty and unknown explicit modes
are rejected. The mode is not a policy selector.

The summary retains every assessed root/AND-ancestor decision, reason, evaluation
time and the original `state_digest`. Its `snapshot_context` identifies the omitted
complete snapshot's version, store, cut and counts, and explicitly says:

- `snapshot_omitted: true`;
- `digest_scope: complete_snapshot`;
- `digest_recomputable_from_response: false`;
- `global_absence_inference_allowed: false`.

Use `full` when a machine consumer needs the complete snapshot to recompute the
digest. Do not feed a summary to a Snapshot evaluator or treat it as a pruned but
complete graph. The open-view cache/handle still retains the full native state;
changing transport mode does not redefine the handle's authority or graph scope.
Separate calls may observe different cuts.

Native evaluation loads only the scope the requested IDs need (their AND
ancestry, incident contradictions and conflict peers) and applies the same
policies. That scope is bounded to 10,000 nodes; this option does not promise a
fixed response size for arbitrarily large relevant ancestry. Exact source/record content can itself be large. Before current use,
recheck all declared bases with `check_current_evidence_plan` under the same policy.

## Admission filter default and record status

`search_evidence_records`, `list_evidence_records` and
`get_grounded_evidence_brief` accept `admission_outcome` values `not_pending`,
`all`, `pending`, `rejected`, `audit_only` and `admitted`. Omitted means
`not_pending`: unreviewed pending candidates extracted from sources are left out.
Repository proposals stay visible and follow `lifecycle_scope`, because their
lifecycle is generation activation rather than admission. `all` restores every
outcome. The applied value is echoed in `query_execution.filters` and in
`recovery_options`.

Every proposal record and brief match carries `admitted_evidence`, true only for
admitted records. Rejected and audit-only records carry `decision`
(`admission_decision_id`, `decision_by`, `decision_reason`). A decision reason can
concern the extraction rather than the claim, so a declined record is not a
statement that the claim is false or prohibited.

## Automatically delivered review candidates

`get_source_claim_review` (transport contract `source-claim-review-mcp/v2`),
`get_endpoint_review`, `get_historical_derivation_review`,
`get_initial_lineage_registration_review` and `get_supersession_review`
automatically return outer `conflict_candidates` context. Source review scans its
selected statement; derived review scans that statement and statement origins in
its complete bounded ancestry. Repository-code review returns
`status: not_applicable`. Initial lineage registration review scans the claim's
origin occurrence. Supersession review scans only the replacement statement's
occurrence: the replaced claims are not scanned, so their existing contradiction
relations are not in this advisory. Read them separately, for example with
`suggest_intake_conflicts` on each replaced claim's origin occurrence.

The context is computed in the same read-only repeatable-read transaction as the
review. It identifies the store, governance revision and PostgreSQL read snapshot.
Every distinct target has its proposal/canonical coordinates, matching candidates
and coverage. Matching and order are the same as `suggest_intake_conflicts`:
direct relations, slot/object identity and lexical overlap, where lexical overlap needs two shared terms
counted under `structural-term-count/v1` (no word list; hiragana terms do not
count and overlapping bigrams of one word count once). Each target selects claims per match route
(`routed-candidate-selection/v1`: at most 1,000 each for lexical overlap, same
object and same slot, plus direct-relation endpoints) and returns at most 20
candidates. Complete
ancestry limits remain in force, with at most 65 advisory targets permitted.
A truncated lexical route can be read to its end with the intake tool
`list_intake_conflict_candidates` on the target's occurrence; the advisory
itself does not page or point to it.

Each target also carries `pending_suggestions` and `pending_coverage`: other
pending statement proposals from successful source extraction, selected by
lexical overlap and same external object (at most 1,000 each) and ranked by the
same matcher, at most 20 returned. They are unreviewed and not evidence; they
have no slot or relation. Deciding the reviewed proposal decides none of them.
Rejected, audit-only, admitted and repository proposals are not in this list.
This closes the gap where two proposals reviewed from one batch would not see
each other in admitted `suggestions`.

The complete encoded advisory is at most 128 KiB. To fit, whole lowest-ranked
candidates are removed from the most populated target first, with deterministic
tie handling; every pending candidate is removed before any admitted one.
Candidate text is never shortened. Each target retains
`matched_claims` (among its route-selected claims), actual `returned_claims`, scan/return
truncation and `byte_budget_omitted`, the pending counterparts
`matched_proposals`, `returned_proposals` and `pending_byte_budget_omitted`, and
the effective `return_limit`; `max_targets` and
`max_bytes` state the total limits. `byte_budget_truncated` summarizes byte
omissions. Zero returned candidates with omissions is not an empty search.

Source review additionally budgets the advisory against its complete 1 MiB
response envelope. If even the full target metadata cannot fit alongside the exact
review, the getter fails; it does not trim the approval display or hide targets.
SQL, permissions, RLS and material errors likewise fail the getter, rather than
returning a successful empty candidate list.

### Advisory and exact approval are separate

The explicit binding is `advisory_not_bound_to_review_subject_or_receipt`, and the
observation is `current_read_snapshot`. Show the entire exact approval display
and the advisory with its limits. Candidates are not contradiction verdicts;
an empty bounded observation does not establish absence of conflict.

The existing display, subject, decision receipt and exact retry contract are
unchanged. Candidate changes alone do not invalidate approval. The decision
receipt does **not** prove which candidates the reviewer saw; retain the complete
getter response separately when that observation needs an audit record. Even a
saved response does not prove human reading or recognition.

On an endpoint/historical/supersession `exact_replay_only` read, the approval
display remains historical, while the outer advisory describes the new read cut.
Do not attribute today's candidates to the original approval. Writers do not scan
candidates while reconstructing or replaying the exact decision.

The initial lineage registration subject binds the governance revision. Any new
admission, including one that adds a candidate, therefore changes that subject
and requires a new review; the advisory itself is not part of the subject.

The initial lineage registration review applies its 1 MiB checks before the
advisory is added, so the advisory, with its own 128 KiB limit, is not counted
against them.

No tools, write privileges, migrations or role-policy grants are added. Relation
and contradiction getters do not yet bundle this context; use the existing
separately authorized intake suggestion flow for their statement endpoints. Never
enable a legacy profile to obtain missing capabilities.

## Downstream contract and version agreement

These rules fix how a consumer such as Pouch learns what Query returns. They do
not change evidence governance, policies or eligibility.

### Published versions

`get_query_contract` takes `{}` and reads no database. It returns
`ahe-query-contract/v1`:

| Field | Meaning |
|---|---|
| `projection_versions` | Assessment `projection_version` values this binary returns. Currently `evidence-use-projection/v2` only. |
| `use_policies` | Accepted `policy` values for the governance tools. |
| `expected_migration` | Newest migration embedded in this binary. The attached database may differ. |
| `role_policy` | Database role policy version this binary expects. |
| `limitations` | What the contract does not cover. |

The response has no time or store field, so one binary always returns the same
bytes. An operator can pin their SHA-256 the same way input schemas are pinned.
Because the bytes include `expected_migration` and `role_policy`, every new
migration or role policy changes them, and the operator reviews and re-pins the
contract on each such upgrade.

The consumer keeps its accepted versions in operator-owned configuration. At
startup it compares them with this response. If they disagree, it reports a
contract mismatch with both sides' versions, not unavailability. Each governance
response still carries `projection_version`; a consumer should check it on every
call, because the server can change between startup and a later call.

`evidence-use-projection/v1` is not served again. It lacks the
`historical_derivation` exclusion added in v2, so returning it would weaken the
current-use gate. A consumer pinned to v1 receives v2 and must stop with a
mismatch.

### Model instructions

`ahe-query-mcp` also returns short usage `instructions` in its MCP initialize
result for a connected model: the read-only boundary, the contract check, the
use-state check and recheck, and where reason codes are explained. They are
guidance, not part of the contract, the golden samples or any pin. A test keeps
every tool and policy they name present in Query.

### Change rules

- Consumers pin the exact bytes of tool input schemas. Any change to an
  existing tool's input schema, including a new optional field, therefore
  breaks pinned consumers until they re-pin. List it under `Downstream impact`.
- Adding a new tool does not change existing pins. A consumer that calls it
  must pin it.
- Changing or removing a response field, an enum value, a default or a
  precondition is breaking. It needs a new version label where one exists, and
  a `Downstream impact` entry with the old and new values and what the consumer
  must do.
- Adding a response field is compatible for consumers that ignore unknown
  fields. It still changes the golden samples below and needs an entry.
- A breaking change to a governance rule does not keep the old version alive
  when that would relax the rule. The consumer then receives an explicit
  mismatch instead.

### Golden samples and consumer fixtures

`internal/evidencequerymcp/testdata/golden/` holds exact response bytes for
`get_evidence_use_state`, `check_current_evidence_plan` and
`get_query_contract`, built without a database from a synthetic blocked root.
`TestGoldenResponseSamples` fails when those bytes change. Add the
`Downstream impact` entry, then rewrite the files with
`go test ./internal/evidencequerymcp -run TestGoldenResponseSamples -update-golden`.
Consumers may copy these files into their own default tests.

`internal/evidencequerymcp/testdata/consumer_contracts/` holds files that
each consumer owns. A file records the request fields it sends and the response
paths, projection versions, outcome values and digest prefix it parses.
`TestConsumerContracts` fails when an AHE change would break that parser. Update
a file only together with the matching consumer change.

Both check transport shape only. Semantic preconditions, such as
`unclassified_currentness` needing initial lineage registration, appear as
reason codes; see [current-use guidance](CURRENT_USE_GUIDANCE.md).
