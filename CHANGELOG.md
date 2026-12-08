# Changelog

## Unreleased — current baseline

The current development build requires schema **67** and role policy **v13**.
This summary covers implemented changes since the dated entries below; it is
not a release announcement.

### Downstream impact

Every entry that changes a field, enum value, default or precondition a
consumer parses or relies on must be listed here, with the old and new value
and what a consumer has to do.

- Paged lexical candidates (#39, no migration; schema stays 67, role policy
  v13): new read-only intake tool `list_intake_conflict_candidates`
  (`intake-conflict-candidate-pages/v1`) lists the lexical route of
  `suggest_intake_conflicts` (`admitted_lexical` or `pending_lexical`) page by
  page in database order with an opaque `next_cursor`, `page_size` 1–1000
  (default 100), `total`, `returned`, `dropped`, `complete`, `ended_by_size`
  and `lexical_input_truncated`. A page ends early (`ended_by_size`) to keep the
  encoded reply within 1 MiB and always processes at least one row. The
  `intake` and `legacy-operator` profiles list one more tool (the internal ingestion
  registry has 45 tools, was 44); a client that pins the intake tool list must
  add it. `suggest_intake_conflicts` and `review-conflict-candidates/v2` replies
  are byte-identical to before.
- Lineage review candidates (#29, no migration; schema stays 67, role policy
  v13): `get_initial_lineage_registration_review` and `get_supersession_review`
  now return the outer `conflict_candidates` advisory
  (`review-conflict-candidates/v2`), as source, endpoint and historical reviews
  already do. Registration scans the claim's origin occurrence; supersession
  scans only the replacement occurrence, not the replaced claims. The key is new
  at the top level of the reply; with it removed, reviews and subjects are
  byte-identical to before. It is not part of any subject, binding or receipt.
  A failing candidate lookup now fails the getter. Both getters run the
  candidate query (two full scans per target) inside their 60 s tool timeout.
- Schema 67 (registering a withdrawn claim, #37): `get_query_contract` returns
  `expected_migration: 000067_initial_lineage_registration_withdrawn.up.sql`
  (was `000066_identifier_subword_search.up.sql`); role policy stays v13, so
  only `ahe-migrate` is needed. `get_initial_lineage_registration_review` and
  `apply_reviewed_initial_lineage_registration` no longer refuse a claim whose
  latest withdrawal event is `withdraw` (before: `withdrawn claim cannot
  register`). The claim stays `excluded` with `withdrawn`; once registered, the
  other claims of its source object are no longer `incomplete_currentness`
  because of it. A review of a currently withdrawn claim has the new field
  `current_withdrawal` (one sentence naming the latest withdrawal event); it is
  omitted otherwise, so reviews of claims never withdrawn or restored keep their
  bytes and subjects. The field is not part of the binding or subject. Contract
  versions and ID prefixes are unchanged, so a v1/v2 registration no longer
  implies the claim was not withdrawn at registration; read
  `grounding.related_governance.withdrawal`. The registration trigger now refuses
  a row whose grounding withdrawal history differs from the claim's current one
  (event count or latest event ID). A registered claim that is later restored may
  become current. Migration 67 adds trigger function
  `canonical_initial_lineage_registration_apply_v3` and points the registration
  trigger to it; the v2 function stays installed and unused.
- Schema 66 (identifier subword search, #40): `get_query_contract` returns
  `expected_migration: 000066_identifier_subword_search.up.sql` (was
  `000065_initial_lineage_registration_v2.up.sql`); role policy stays v13, so
  no role upgrade is needed, only `ahe-migrate`. Migration 66 only creates a GIN
  expression index on `proposal_occurrences` (built without `CONCURRENTLY`, so
  writes wait during the build); it changes no row and no function. The
  `search_evidence_records` response keeps `schema_version`
  `evidence-search-v2` and gains the field `identifier_candidates`
  (`candidates`, `count`, `limit`, `truncated`, `limitation`). Each candidate has
  `rank`, `record` (the same record shape as a match) and `retrieval_basis`
  (`method`, `surface`, `query_subword_phrases`). It lists sentences where the
  query appears only as adjacent subwords of an identifier (`AaaBbbCcc` inside
  `getAaaBbbCcc`), never repeats a sentence in `matches` (also not one cut off
  by `limit`), and is bounded by the request `limit` with its own `truncated`.
  `matches`, `count`, their order, `truncated`, `candidate_count` and
  `search_complete_within_surface` are unchanged. `query_execution.attempts`
  has one more entry, strategy `identifier_subword`, so `query_count` is one
  higher than before and an attempt may carry the new field `skipped_reason`
  (only when the query has no ASCII subwords). `completion_reason` is unchanged
  when the exact route has matches; with none it is
  `identifier_subword_candidates_found` when candidates exist (before:
  `bounded_retrieval_no_match`) and `bounded_retrieval_no_match` when not. A
  consumer that treated an empty `matches` as no result must also read
  `identifier_candidates`, and one that checks `query_count` or the attempt list
  must accept the extra entry. Candidates are not exact matches, their order is
  not reliability, and none found is not absence. `statement_text` is never
  modified. The grounded brief modes, `suggest_intake_conflicts`,
  `get_evidence_use_state` and `check_current_evidence_plan` return the same
  bytes.
- Schema 65 (initial lineage registration v2, #38): `get_query_contract`
  returns `expected_migration: 000065_initial_lineage_registration_v2.up.sql`
  (was `000064_contradiction_corrections.up.sql`); role policy stays v13, so
  no role upgrade is needed, only `ahe-migrate`. `get_initial_lineage_registration_review`
  no longer refuses a claim only because its source object has other admitted
  claims. Before, the review failed with `initial registration requires complete
  singleton unclassified object manifest`; now the system picks the form. An
  object with only that claim returns the unchanged v1 review (same fields and
  bytes). An object with other admitted claims returns a v2 review: the new
  fields `contract_version` (`core-initial-lineage-registration/v2`) and
  `object_claims` (every other admitted claim with statement, external
  revision, slot or `unclassified`, and superseded flag), a subject starting
  `initial-lineage-review:v2:` and a different limitations text. The two tools'
  input schemas and the registration receipt fields are unchanged; a v2
  receipt carries `contract_version` `core-initial-lineage-registration/v2`. A
  consumer that parsed the review as always v1 must accept the new optional
  fields and subject prefix. `get_evidence_use_state`,
  `check_current_evidence_plan` and `get_canonical_supersession_currentness`
  return the same bytes for a database without a v2 registration. A review
  or approval refused for a used slot, an existing membership or a withdrawn
  claim now says why and where to go next. An approval whose object gained a
  claim after the review is refused with `initial registration review changed;
  obtain a new exact review` (before, `…not singleton`). Migration 65 only
  replaces the registration trigger function; it changes no existing row.
- Shared raw evidence spans (#35, #36): admission no longer refuses a claim
  because one of its quoted spans was first materialized by an admission that
  quoted a different span set. Before, `admit_reviewed_source_claim` returned
  `canonical_admission_invariant … conflicts with the expected semantic body`
  and `admit_reviewed_supersession` returned `supersession_invariant: reused
  raw evidence node … differs from the replacement admission materialization`
  unless both proposals quoted exactly the same spans in the same order; now
  both succeed and the later claim reuses the existing `raw_evidence` node.
  The shared node is not rewritten: its `provenance.origin_refs` still lists
  the first materializer's spans, so a reader must not take that list as the
  spans of every claim it supports; use each claim's own source refs. A
  different extractor name on a shared span is still refused. No schema, role
  policy, tool inventory or tool schema changes; consumers have nothing to
  re-pin. Claims that were reduced to non-overlapping lines to work around
  the refusal are not changed.
- Contradiction endpoints: `get_contradiction_review`,
  `apply_reviewed_contradiction`, `get_contradiction_reopening_review` and
  `apply_reviewed_contradiction_reopening` now refuse a new request unless both
  endpoints are `source_claim` or `derived_claim`, with
  `unsupported_admission`. Before, any existing canonical node was accepted,
  including `raw_evidence` and `candidate`. Pairs already stored are not
  re-checked on read: their receipts, history and edge withdrawal work as
  before, and recorded reopenings stay readable and replay exactly. A pair
  between other kinds can no longer be reopened, and one already reopened
  cannot be reviewed in its new round. The rule is enforced by the domain API
  only; the database guards do not check endpoint kinds. No schema, role policy
  or tool schema changes.
- Schema 64 / role policy v13 (reviewed contradiction corrections: edge
  withdrawal and pair reopening):
  `get_query_contract` returns `expected_migration:
  000064_contradiction_corrections.up.sql` (was
  `000063_evidence_query_english_all_words.up.sql`) and `role_policy:
  ahe-mcp-database-role-policy/v13` (was `v12`). Consumers that pin this
  response must re-pin it. `get_evidence_governance_history` accepts the new
  `kind` value `contradiction_withdrawal`, with the `contradicts` edge ID as
  `target_id`; this changes its input schema, so consumers that pin exact
  schema bytes must re-pin it. A `contradicts` edge whose newest reviewed edge
  event is `withdraw` is no longer listed under `contradictions` in
  `get_evidence_use_state`, `check_current_evidence_plan` and the bundled
  use state, and no longer yields `active_contradiction` or
  `unknown_conflict_peer` for its endpoints; a later `restore` lists it again.
  Field names, reason codes and `evidence-use-projection/v2` are unchanged.
  The edge stays in the canonical graph and in relation reads. Only the new
  `contradiction-withdrawal-reviewer` ingestion profile can write these
  events, through `get_contradiction_withdrawal_review` and
  `apply_reviewed_contradiction_withdrawal`; every other profile reads the
  table only. A rejected or audit-only contradiction pair can now be reopened
  once per round by the new `contradiction-reopening-reviewer` profile
  (`get_contradiction_reopening_review`,
  `apply_reviewed_contradiction_reopening`), citing retained source spans.
  `get_evidence_governance_history` also accepts `kind:
  contradiction_reopening` with the reopened proposal ID as `target_id`.
  After a reopening, `get_contradiction_review` returns a new pending round
  with a different proposal ID and an added `display.reopened_from` object;
  one pair can therefore have several contradiction proposals, at most one
  of them admitted. Reopening alone changes no use state. New pending
  contradiction review displays carry a reworded `limitations` sentence, so
  their subjects differ from ones computed by an older build; stored receipts
  are unchanged. Apart from the Query changes listed above
  (`get_query_contract` response and the `get_evidence_governance_history`
  `kind` enum), the tool inventories and input schemas of the existing Query
  and ingestion profiles are unchanged.
- `d542450` (schema 62): governance assessments report
  `projection_version: evidence-use-projection/v2` instead of `v1`. v2 adds the
  `historical_derivation` and `unknown_derivation_use_class` reasons on excluded
  or blocked derived claims. v1 is no longer returned, because it lacks that
  exclusion. Consumers that pinned `v1` must accept `v2`. This entry was
  missing when the change landed.
- An admitted external source claim with no recognized currentness is blocked
  with `unclassified_currentness`. An unchanged singleton claim can pass only
  after reviewed initial lineage registration (migration 60) or a fresh-v2
  replacement. No input schema shows this precondition; follow
  [current-use guidance](docs/CURRENT_USE_GUIDANCE.md).
- `9766081`: the optional `use_state_mode` field changed the input schemas of
  `get_evidence_record`, `open_canonical_read_view` and `get_evidence_use_state`.
  `44aa980`: the `revision` description changed the input schema of
  `submit_external_source`. Consumers that pin exact schema bytes must review
  and re-pin these four tools; no new field is required. These entries were
  missing when the changes landed.
- Evidence ID limits rose from 32 to 64: `root_node_ids` in
  `open_canonical_read_view`, `canonical_ids` in `get_evidence_use_state` and
  each action's `basis_ids` in `check_current_evidence_plan` now accept 1–64
  IDs. `check_current_evidence_plan` now also rejects an action with more than
  64 basis IDs at runtime; before, only the schema stated the limit. The
  `maxItems` change alters these three input schemas, so consumers that pin
  exact schema bytes must review and re-pin them. The canonical read still
  enforces its node and edge limits (1,024 and 4,096), so a read with many
  roots can still be refused. The proposition member inventory limit stays
  at 32.
- Governance reads are now scoped to the requested IDs (#34). Before, every
  `get_evidence_use_state`, `open_canonical_read_view`, exact-record use state,
  `check_current_evidence_plan` and derived admission guard loaded the whole
  store and failed with `governance node limit exceeded` once it held more than
  10,000 canonical nodes. They now load the requested IDs, their AND ancestry,
  incident contradictions and each conflict peer's own state; the 10,000-node
  bound applies to that scope and its error names the limit. Assessment
  outcomes and reasons are unchanged. Three things a consumer may rely on
  changed: the full-mode `snapshot` now holds only that scope;
  `state_digest` is computed from it, so one cut yields different digests for
  different IDs and a digest is not a store-wide change detector; and
  malformed rows outside the scope no longer fail the read. The response
  schema is unchanged. Tool descriptions now say "governance snapshot" instead
  of "whole-store snapshot".
- `c1b455a`: conflict candidates are selected per match route instead of from
  the first `scan_limit` canonical IDs. `suggest_intake_conflicts` returns
  `contract: intake-conflict-suggestions/v2` (was `v1`) and the bundled review
  advisory returns `review-conflict-candidates/v2` (was `v1`). Coverage adds
  `selection_method`, `lexical_selected`, `lexical_truncated`,
  `object_selected`, `object_truncated`, `slot_selected` and `slot_truncated`.
  `scanned_claims` now counts route-selected claims instead of every scanned
  claim, `scan_truncated` means a route was truncated, and
  `lexical_candidates_truncated` counts only route-selected claims. Input
  schemas and `scan_limit` bounds are unchanged; nothing is persisted with the
  old labels. Consumers that compare the contract strings must accept `v2`.
  Both v2 responses also add `pending_suggestions` and `pending_coverage`
  (other pending source statement proposals, selected by lexical overlap and
  same object, not evidence), and each review target adds
  `pending_byte_budget_omitted`. The review advisory now removes pending
  candidates before admitted ones when it exceeds 128 KiB. Consumers that
  reject unknown fields must accept them. Lexical overlap now needs two shared
  terms counted under `structural-term-count/v1` instead of any two shared
  terms: terms containing hiragana do not count, and overlapping Han bigrams of
  one word count once, so a single shared word such as 提款卡 no longer matches.
  No word list is used. `lexical_overlap` matches add `counted_terms`, both
  coverages add `lexical_count_rule`, and ranking uses the counted number. On a
  private multilingual sample of 6,328 recorded conflict checks (not included
  in this repository) this drops about 20% of lexical-only candidates.
- Migration 63 (schema 63): the English query stages (deterministic recovery
  morphology and relaxation, the experimental Han baseline and multisurface
  English lexemes) use `ahe_english_all_words`, English stemming that keeps
  PostgreSQL's stop words, instead of `english`. Before, `not`, `no`, `only`,
  `before`, `after`, `should`, `can`, `all` and similar words were dropped, so
  "refunds must not be completed" matched "refunds must be completed". Now
  every query word must match for a morphology hit; a statement missing one,
  including `the` or `for`, falls back to a related candidate. Normalizer labels
  change from `postgresql-simple-english-v1`,
  `postgresql-simple-english-han-literal-v1` and
  `unicode-han-bigram-postgresql-english-v1` to the matching `-all-words-`
  labels, and attempts report `text_search_configuration:
  ahe_english_all_words` instead of `english`. Query plan labels are unchanged
  because the stage logic is unchanged. `get_query_contract` now reports
  `expected_migration` 000063, so pinned contract bytes change. No grant or
  server file is needed. The migration also drops the now unused
  `proposal_occurrences_statement_english_search_idx`.
- `suggest_intake_conflicts` defaults `scan_limit` to 1000 (was 250), the same
  bound the bundled review advisory uses. Since `c1b455a` the lexical route scans
  every claim regardless of `scan_limit`, which only bounds how many claims each
  route selects, so the lower default saved no work. `limit` and `scan_limit`
  now have descriptions stating their defaults, so consumers that pin exact
  input-schema bytes must re-pin this tool. Send `scan_limit` explicitly to keep
  the old bound.
- Query admission filter default: `search_evidence_records`,
  `list_evidence_records` and `get_grounded_evidence_brief` without
  `admission_outcome` now return `not_pending` (was every outcome): pending
  proposals extracted from sources are omitted; repository proposals are
  unchanged. New accepted values `not_pending` and `all`; `all` restores the old
  behavior. The `admission_outcome` description changed, so consumers that pin
  exact input-schema bytes must re-pin these three tools. Brief response schema
  labels are unchanged although the default changed; a consumer that relied on
  pending matches must send `all` or `pending`. Records and brief matches add
  `admitted_evidence`, and rejected/audit-only records add `decision` with the
  recorded reason. Initialize instructions and tool descriptions now state that
  only admitted records are evidence.
- `open_canonical_read_view` now returns every in-scope edge between the
  selected nodes. `max_depth` bounds which nodes are selected; before, edges
  between two nodes first reached at the last depth were never read, so a view
  could omit such an edge with `truncated: false`, and a derived node and its
  parent both first reached at the last depth failed the whole open. These
  edges count against `max_edges`; `truncated` is true when the budget omits
  any. With `max_depth: 0` and positive `max_edges`, edges among the roots are
  now returned. `max_edges: 0` (allowed only with `max_depth: 0`) still
  requests a node-only view with `truncated: false`, as before. The same rule
  applies to the bounded `graph` that core-records `get_proposition_members`
  returns (depth 8, 1024 nodes, 4096 edges), so it can carry more edges and
  report `graph_truncated: true` sooner. For the same input, a view can now
  contain more edges, so its `snapshot_id` and handle can differ, and some
  opens that failed now succeed. Input schemas are unchanged. The
  `open_canonical_read_view` description now states the existing rule that a
  derived or candidate node needs every AND parent and `derived_from` edge
  inside the view, or the open fails; consumers that pin exact tool-list bytes
  must re-pin it.
- `CanonicalArtifact.Validate` now also rejects a repeated `(from, to,
  relation)` and edges that break the endpoint rules PostgreSQL guarantees:
  `supports_claim` raw evidence → source claim, `supersedes` and `references`
  between two different source claims, `implements` derived claim → source
  claim, `contradicts` with `from < to`. Stored data already satisfies them, so
  PostgreSQL read views are unchanged; an artifact assembled elsewhere that
  breaks them is now rejected.
- `find_canonical_path` reports `relation_scope` deduplicated and sorted, the
  set the search actually used, instead of echoing the request.

### Changes

- Added the read-only `get_query_contract` tool (Query now has 30 tools). It
  publishes projection versions, use policies, expected migration and role
  policy as stable, pinnable bytes. Existing tool input schemas are unchanged,
  so existing pins stay valid. Golden response samples and consumer-owned
  fixtures under `internal/evidencequerymcp/testdata/` run in ordinary tests.
  See [downstream contract](docs/QUERY_DELIVERY.md#downstream-contract-and-version-agreement).
- `ahe-query-mcp` now returns short usage `instructions` in its MCP initialize
  result, so a model connected from any repository sees the read-only boundary,
  the contract check, the use-state check and recheck, and where reason codes are
  explained. Ingest and adapter servers send none. Tool schemas and contract bytes
  are unchanged.

- Added optional `assessment_only` Query responses for use-state, exact records
  and open graph views. Full mode remains the default; evaluation and full-state
  digests are unchanged.
- Source-review transport v2 and derived/historical review getters now bundle
  bounded live conflict candidates from the same read transaction, outside the
  exact approval subject and receipt. Existing receipt/replay authority is
  unchanged. See [response and advisory contracts](docs/QUERY_DELIVERY.md).

- Added migrations 50–52 for external proposition identity, traceable binding
  corrections/withdrawals/restorations, and immutable external checks and
  representations. These records do not admit evidence or prove semantic
  equivalence.
- Added migrations 53–54 for consistency watches, diagnostic history, proof
  artifacts and record-integrity guards. They brought Query to 26 read-only tools;
  the separate `core-records` profile exposes six record/configuration tools.
- Added the explicitly started `ahe-consistency-worker`: external Boolean
  declarations, currentness policy, checked SAT/UNSAT, conflict localization
  and recomputation with durable polling events. It does not extract meaning
  or repair canonical evidence. See [consistency operation](docs/CONSISTENCY.md).
- Added the [experimental v0 logic resolver](logicresolver/README.md), with
  CaDiCaL/DRAT and a bounded linear Z3 adapter. The Product consistency path
  uses SAT; Z3 UNSAT results have no independently checked proof.
- Added migration 55 for explicitly typed candidate hypotheses and optional
  contradiction-source bindings while preserving prior admission history.
- Added migration 56 / policy v8 for reviewed supersession and endpoint
  disposition, then migration 57 for up to 32 reviewed AND parents while
  retaining historical receipts.
- Added migration 58 / policy v9 for withdrawal, source assessments and
  current-use guards. Its three Query tools bring the current inventory to 29.
- Added migration 59 / policy v10 for exact-reviewed contradiction decisions
  and read-only intake conflict suggestions; intake now exposes six tools.
- Added migration 60 / policy v11 for independently reviewed initial lineage
  registration of an unchanged singleton external claim and joint closure
  proofs. Existing claims, admissions, v2 receipts and derived parents remain
  unchanged. See [registration and limits](docs/INITIAL_LINEAGE_REGISTRATION.md).
- Aligned native/reviewed v2, references and derived writer lock order. Pending
  fresh reviewed v2 acquires governance; its historical replay keeps complete
  verification without that fresh fence. Joint authority and snapshot data are
  reused only within their owning transaction, with current-use checks retained.
- Added runtime-role upgrades that retain the existing group/LOGIN pair.
  Existing installations require the documented migration and role checks;
  see [upgrade instructions](INSTALL.md#upgrade).
- Updated practical multisurface retrieval to plan v2. Its public query-mode
  name remains `practical_multisurface_lexical_v1`, paired with response schema
  `grounded-evidence-brief-v7`; default queries remain unchanged.

## Unreleased — 2026-09-16

- Added separate MCP profiles for local Git/Go intake and exact-reviewed
  code/derived-specification endpoints, with receipts and Query readback.
- Added migration 49 and role policy v5. Endpoint and relation approval remain
  separate.

## Unreleased — 2026-09-15

- Added a separate exact-review MCP profile for bounded `implements` and
  `references` admission, with independent receipts and Query readback.
- Added native schema migrations 47–48 and isolated relation-reviewer role
  policy. Existing deployments require separate migration qualification.

## dev — 2026-09-12

- Added read-only evidence briefs with lexical query recovery, source citations
  and lifecycle information.
- Added separate exact source-claim review tools for `admit`, `reject` and
  `audit_only`, with explicit decisions and reasons.
- Removed machine-specific paths from public files and Git history; added a CI
  path check. Existing clones should be re-cloned; do not merge old history back.
