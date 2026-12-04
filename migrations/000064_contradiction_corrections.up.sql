-- Reviewed stop-use and restoration of one admitted contradiction edge. The
-- edge, its proposal, decision and original receipt are never rewritten: an
-- active withdraw event only removes the pair from current-use evaluation.
CREATE TABLE canonical_contradiction_edge_events (
    event_id text PRIMARY KEY,
    request_id text NOT NULL UNIQUE CHECK (octet_length(request_id) BETWEEN 1 AND 200),
    target_id text NOT NULL REFERENCES canonical_graph_edges(canonical_edge_id),
    revision bigint NOT NULL CHECK (revision > 0),
    previous_event_id text REFERENCES canonical_contradiction_edge_events(event_id),
    body text NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 1048576),
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (target_id, revision),
    CONSTRAINT canonical_contradiction_edge_events_digest CHECK (event_id='governance:sha256:' || encode(sha256(convert_to(body,'UTF8')),'hex'))
);
CREATE TRIGGER canonical_contradiction_edge_events_immutable_rows BEFORE UPDATE OR DELETE ON canonical_contradiction_edge_events
FOR EACH ROW EXECUTE FUNCTION external_record_immutable();
CREATE TRIGGER canonical_contradiction_edge_events_immutable_table BEFORE TRUNCATE ON canonical_contradiction_edge_events
FOR EACH STATEMENT EXECUTE FUNCTION external_record_immutable();

CREATE FUNCTION canonical_contradiction_edge_event_guard_v1() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET row_security=off AS $$
DECLARE
    b jsonb := NEW.body::jsonb; d jsonb; req jsonb; basis jsonb; shown jsonb;
    prev_id text; prev_rev bigint; prev_op text; store text; node_a text; node_b text;
    item jsonb; idx bigint;
BEGIN
    PERFORM set_config('search_path',format('pg_catalog, %I, pg_temp',TG_TABLE_SCHEMA),true);
    IF NOT (NEW.body IS JSON WITH UNIQUE KEYS) THEN
        RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='ambiguous governance envelope';
    END IF;
    d := (b->>'display')::jsonb;
    req := d->'request';
    SELECT store_id INTO STRICT store FROM evidence_governance_head WHERE singleton;
    SELECT e.event_id,e.revision,((e.body::jsonb->>'display')::jsonb #>> '{request,operation}') INTO prev_id,prev_rev,prev_op
      FROM canonical_contradiction_edge_events e WHERE e.target_id=NEW.target_id ORDER BY e.revision DESC LIMIT 1;
    IF NEW.revision IS DISTINCT FROM coalesce(prev_rev,0)+1 OR NEW.previous_event_id IS DISTINCT FROM prev_id
       OR (req->>'expected_revision')::bigint IS DISTINCT FROM coalesce(prev_rev,0)
       OR nullif(req->>'previous_event_id','') IS DISTINCT FROM prev_id THEN
        RAISE EXCEPTION USING ERRCODE='40001',MESSAGE='governance revision conflict';
    END IF;
    IF b->>'contract' IS DISTINCT FROM 'evidence-governance-event/v1'
       OR b->>'request_id' IS DISTINCT FROM NEW.request_id OR req->>'target_id' IS DISTINCT FROM NEW.target_id
       OR d->>'store_id' IS DISTINCT FROM store OR d->>'contract' IS DISTINCT FROM 'evidence-governance-review/v1'
       OR b->>'decision' IS DISTINCT FROM 'approved'
       OR coalesce(length(btrim(b->>'reviewer_id')),0) NOT BETWEEN 1 AND 200
       OR coalesce(length(btrim(b->>'reason')),0) NOT BETWEEN 1 AND 2000
       OR b->>'subject' IS DISTINCT FROM 'governance-review:sha256:' || encode(sha256(convert_to(b->>'display','UTF8')),'hex') THEN
        RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='governance review binding mismatch';
    END IF;
    SELECT g.from_node_id,g.to_node_id INTO node_a,node_b FROM canonical_graph_edges g
      WHERE g.canonical_edge_id=NEW.target_id AND g.relation='contradicts';
    IF NOT FOUND OR req->>'kind' IS DISTINCT FROM 'contradiction_withdrawal'
       OR coalesce(req->>'operation','') NOT IN ('withdraw','restore') THEN
        RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='invalid contradiction edge target or operation';
    END IF;
    basis := coalesce(nullif(req->'basis_spans','null'::jsonb),'[]'::jsonb);
    shown := coalesce(nullif(d->'basis','null'::jsonb),'[]'::jsonb);
    IF jsonb_typeof(basis) IS DISTINCT FROM 'array' OR jsonb_typeof(shown) IS DISTINCT FROM 'array'
       OR jsonb_array_length(basis) IS DISTINCT FROM jsonb_array_length(shown) THEN
        RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='contradiction edge basis mismatch';
    END IF;
    IF req->>'operation'='restore' THEN
        IF prev_op IS DISTINCT FROM 'withdraw' OR jsonb_array_length(basis)<>0 THEN
            RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='restore requires an active edge withdrawal and no basis';
        END IF;
        RETURN NEW;
    END IF;
    -- Releasing a reviewed conflict needs an argument pinned to retained text
    -- of the two endpoints (including their AND ancestry), not a bare reason.
    IF prev_op IS NOT DISTINCT FROM 'withdraw' OR jsonb_array_length(basis) NOT BETWEEN 1 AND 32 THEN
        RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='edge withdrawal requires an active edge and one to 32 basis spans';
    END IF;
    FOR item,idx IN SELECT value,ordinality FROM jsonb_array_elements(basis) WITH ORDINALITY LOOP
        IF NOT EXISTS (
            WITH RECURSIVE ancestry(id) AS (
                VALUES (node_a),(node_b)
                UNION SELECT p.parent_node_id FROM ancestry x
                  JOIN canonical_derivations dv ON dv.node_id=x.id JOIN canonical_derivation_parents p USING(derivation_id))
            SELECT 1 FROM ancestry x
              JOIN canonical_graph_nodes n ON n.canonical_node_id=x.id
              JOIN proposal_occurrences po ON po.proposal_occurrence_id=n.origin_proposal_occurrence_id
              JOIN extraction_attempts ea USING(extraction_attempt_id) JOIN extraction_runs r USING(extraction_run_id)
              JOIN extraction_views v ON v.source_snapshot_id=r.source_snapshot_id
              JOIN span_catalog_entries s ON s.extraction_view_id=v.extraction_view_id
             WHERE v.extraction_view_id=item->>'extraction_view_id' AND s.span_id=item->>'span_id'
               AND shown->(idx-1)::int->>'extraction_view_id'=v.extraction_view_id
               AND shown->(idx-1)::int->>'span_id'=s.span_id
               AND shown->(idx-1)::int->>'quoted_text_hash'=s.quoted_text_hash) THEN
            RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='basis must cite a retained span of an endpoint source';
        END IF;
    END LOOP;
    RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION canonical_contradiction_edge_event_guard_v1() FROM PUBLIC;
CREATE TRIGGER canonical_contradiction_edge_events_review_guard BEFORE INSERT ON canonical_contradiction_edge_events FOR EACH ROW EXECUTE FUNCTION canonical_contradiction_edge_event_guard_v1();
CREATE TRIGGER evidence_governance_touch BEFORE INSERT OR UPDATE OR DELETE OR TRUNCATE ON canonical_contradiction_edge_events FOR EACH STATEMENT EXECUTE FUNCTION evidence_governance_touch_v1();

-- Reviewed reopening of one terminal non-admitted contradiction pair. The
-- rejected or audit-only proposal, its decision and receipt are never
-- rewritten: a reopening only lets one further proposal round exist for the
-- same pair, which then needs its own complete contradiction review.
CREATE TABLE canonical_contradiction_pair_reopenings (
    event_id text PRIMARY KEY,
    request_id text NOT NULL UNIQUE CHECK (octet_length(request_id) BETWEEN 1 AND 200),
    target_id text NOT NULL UNIQUE REFERENCES canonical_contradiction_proposals(canonical_contradiction_proposal_id),
    revision bigint NOT NULL CHECK (revision = 1),
    previous_event_id text CHECK (previous_event_id IS NULL),
    body text NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 1048576),
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT canonical_contradiction_pair_reopenings_digest CHECK (event_id='governance:sha256:' || encode(sha256(convert_to(body,'UTF8')),'hex'))
);
CREATE TRIGGER canonical_contradiction_pair_reopenings_immutable_rows BEFORE UPDATE OR DELETE ON canonical_contradiction_pair_reopenings
FOR EACH ROW EXECUTE FUNCTION external_record_immutable();
CREATE TRIGGER canonical_contradiction_pair_reopenings_immutable_table BEFORE TRUNCATE ON canonical_contradiction_pair_reopenings
FOR EACH STATEMENT EXECUTE FUNCTION external_record_immutable();

CREATE FUNCTION canonical_contradiction_pair_reopening_guard_v1() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET row_security=off AS $$
DECLARE
    b jsonb := NEW.body::jsonb; d jsonb; req jsonb; basis jsonb; shown jsonb;
    store text; node_a text; node_b text; outcome text; item jsonb; idx bigint;
BEGIN
    PERFORM set_config('search_path',format('pg_catalog, %I, pg_temp',TG_TABLE_SCHEMA),true);
    IF NOT (NEW.body IS JSON WITH UNIQUE KEYS) THEN
        RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='ambiguous governance envelope';
    END IF;
    d := (b->>'display')::jsonb;
    req := d->'request';
    SELECT store_id INTO STRICT store FROM evidence_governance_head WHERE singleton;
    IF (req->>'expected_revision')::bigint IS DISTINCT FROM 0 OR coalesce(req->>'previous_event_id','')<>'' THEN
        RAISE EXCEPTION USING ERRCODE='40001',MESSAGE='governance revision conflict';
    END IF;
    IF b->>'contract' IS DISTINCT FROM 'evidence-governance-event/v1'
       OR b->>'request_id' IS DISTINCT FROM NEW.request_id OR req->>'target_id' IS DISTINCT FROM NEW.target_id
       OR d->>'store_id' IS DISTINCT FROM store OR d->>'contract' IS DISTINCT FROM 'evidence-governance-review/v1'
       OR b->>'decision' IS DISTINCT FROM 'approved'
       OR coalesce(length(btrim(b->>'reviewer_id')),0) NOT BETWEEN 1 AND 200
       OR coalesce(length(btrim(b->>'reason')),0) NOT BETWEEN 1 AND 2000
       OR b->>'subject' IS DISTINCT FROM 'governance-review:sha256:' || encode(sha256(convert_to(b->>'display','UTF8')),'hex') THEN
        RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='governance review binding mismatch';
    END IF;
    SELECT p.node_a_id,p.node_b_id,p.admission_outcome INTO node_a,node_b,outcome FROM canonical_contradiction_proposals p
      WHERE p.canonical_contradiction_proposal_id=NEW.target_id FOR KEY SHARE;
    IF NOT FOUND OR outcome NOT IN ('rejected','audit_only') OR req->>'kind' IS DISTINCT FROM 'contradiction_reopening'
       OR req->>'operation' IS DISTINCT FROM 'reopen' OR d #>> '{contradiction,proposal_id}' IS DISTINCT FROM NEW.target_id THEN
        RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='only a rejected or audit-only contradiction pair can be reopened';
    END IF;
    basis := coalesce(nullif(req->'basis_spans','null'::jsonb),'[]'::jsonb);
    shown := coalesce(nullif(d->'basis','null'::jsonb),'[]'::jsonb);
    -- Setting aside a reviewed non-admission needs an argument pinned to
    -- retained text of the two endpoints (including their AND ancestry).
    IF jsonb_typeof(basis) IS DISTINCT FROM 'array' OR jsonb_typeof(shown) IS DISTINCT FROM 'array'
       OR jsonb_array_length(basis) IS DISTINCT FROM jsonb_array_length(shown)
       OR jsonb_array_length(basis) NOT BETWEEN 1 AND 32 THEN
        RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='pair reopening requires one to 32 displayed basis spans';
    END IF;
    FOR item,idx IN SELECT value,ordinality FROM jsonb_array_elements(basis) WITH ORDINALITY LOOP
        IF NOT EXISTS (
            WITH RECURSIVE ancestry(id) AS (
                VALUES (node_a),(node_b)
                UNION SELECT p.parent_node_id FROM ancestry x
                  JOIN canonical_derivations dv ON dv.node_id=x.id JOIN canonical_derivation_parents p USING(derivation_id))
            SELECT 1 FROM ancestry x
              JOIN canonical_graph_nodes n ON n.canonical_node_id=x.id
              JOIN proposal_occurrences po ON po.proposal_occurrence_id=n.origin_proposal_occurrence_id
              JOIN extraction_attempts ea USING(extraction_attempt_id) JOIN extraction_runs r USING(extraction_run_id)
              JOIN extraction_views v ON v.source_snapshot_id=r.source_snapshot_id
              JOIN span_catalog_entries s ON s.extraction_view_id=v.extraction_view_id
             WHERE v.extraction_view_id=item->>'extraction_view_id' AND s.span_id=item->>'span_id'
               AND shown->(idx-1)::int->>'extraction_view_id'=v.extraction_view_id
               AND shown->(idx-1)::int->>'span_id'=s.span_id
               AND shown->(idx-1)::int->>'quoted_text_hash'=s.quoted_text_hash) THEN
            RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='basis must cite a retained span of an endpoint source';
        END IF;
    END LOOP;
    RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION canonical_contradiction_pair_reopening_guard_v1() FROM PUBLIC;
CREATE TRIGGER canonical_contradiction_pair_reopenings_review_guard BEFORE INSERT ON canonical_contradiction_pair_reopenings FOR EACH ROW EXECUTE FUNCTION canonical_contradiction_pair_reopening_guard_v1();
CREATE TRIGGER evidence_governance_touch BEFORE INSERT OR UPDATE OR DELETE OR TRUNCATE ON canonical_contradiction_pair_reopenings FOR EACH STATEMENT EXECUTE FUNCTION evidence_governance_touch_v1();

-- One first-round proposal per pair, and at most one further round per
-- reopened proposal. Only the database links a round to its predecessor, and
-- only for the identity derived from that predecessor's reopening event.
ALTER TABLE canonical_contradiction_proposals
    ADD COLUMN reopens_proposal_id text,
    ADD CONSTRAINT canonical_contradiction_proposals_reopens_key UNIQUE (reopens_proposal_id),
    ADD CONSTRAINT canonical_contradiction_proposals_reopens_fkey FOREIGN KEY (reopens_proposal_id) REFERENCES canonical_contradiction_proposals(canonical_contradiction_proposal_id),
    DROP CONSTRAINT canonical_contradiction_propos_node_a_id_node_b_id_relation_key,
    ADD CONSTRAINT canonical_contradiction_proposals_round_key UNIQUE NULLS NOT DISTINCT (node_a_id, node_b_id, relation, reopens_proposal_id);

CREATE FUNCTION canonical_contradiction_proposal_round_v1() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET row_security=off AS $$
DECLARE prev text; reopening text;
BEGIN
    PERFORM set_config('search_path',format('pg_catalog, %I, pg_temp',TG_TABLE_SCHEMA),true);
    IF TG_OP='UPDATE' THEN
        IF NEW.reopens_proposal_id IS DISTINCT FROM OLD.reopens_proposal_id THEN
            RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='contradiction proposal round is immutable';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.reopens_proposal_id IS NOT NULL THEN
        RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='contradiction proposal round is assigned by the database';
    END IF;
    SELECT r.target_id,r.event_id INTO prev,reopening FROM canonical_contradiction_pair_reopenings r
      JOIN canonical_contradiction_proposals p ON p.canonical_contradiction_proposal_id=r.target_id
     WHERE p.node_a_id=NEW.node_a_id AND p.node_b_id=NEW.node_b_id AND p.relation=NEW.relation
       AND NOT EXISTS (SELECT 1 FROM canonical_contradiction_proposals q WHERE q.reopens_proposal_id=p.canonical_contradiction_proposal_id);
    IF FOUND AND NEW.canonical_contradiction_proposal_id='contradiction-proposal:' || encode(sha256(
        convert_to('canonical_contradiction_reopened_proposal','UTF8') || decode('00','hex') || convert_to(reopening,'UTF8')),'hex') THEN
        NEW.reopens_proposal_id := prev;
    END IF;
    RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION canonical_contradiction_proposal_round_v1() FROM PUBLIC;
CREATE TRIGGER canonical_contradiction_proposal_round BEFORE INSERT OR UPDATE ON canonical_contradiction_proposals FOR EACH ROW EXECUTE FUNCTION canonical_contradiction_proposal_round_v1();
