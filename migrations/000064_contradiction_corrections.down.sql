DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM canonical_contradiction_edge_events) OR EXISTS(SELECT 1 FROM canonical_contradiction_pair_reopenings)
    OR EXISTS(SELECT 1 FROM canonical_contradiction_proposals WHERE reopens_proposal_id IS NOT NULL) THEN
  RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='cannot roll back populated contradiction correction history';
 END IF;
END $$;
-- Explicit operator rollback; never run as a runtime role.
DROP TRIGGER canonical_contradiction_proposal_round ON canonical_contradiction_proposals;
DROP FUNCTION canonical_contradiction_proposal_round_v1();
ALTER TABLE canonical_contradiction_proposals
    DROP CONSTRAINT canonical_contradiction_proposals_round_key,
    DROP COLUMN reopens_proposal_id,
    ADD CONSTRAINT canonical_contradiction_propos_node_a_id_node_b_id_relation_key UNIQUE (node_a_id, node_b_id, relation);
DROP TABLE canonical_contradiction_pair_reopenings;
DROP FUNCTION canonical_contradiction_pair_reopening_guard_v1();
DROP TABLE canonical_contradiction_edge_events;
DROP FUNCTION canonical_contradiction_edge_event_guard_v1();
