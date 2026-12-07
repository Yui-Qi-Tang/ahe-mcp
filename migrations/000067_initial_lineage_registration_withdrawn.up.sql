-- Initial lineage registration accepts a withdrawn claim (issue #37). The v3 trigger function
-- is the v2 function of migration 65 with its withdrawal refusal replaced by one check: the
-- reviewed grounding must carry the complete withdrawal history of the claim as it is now (same
-- number of events and same latest event ID, or none on both sides), so a registration record
-- cannot misstate whether the claim was withdrawn when it was registered. Every other condition
-- and both contract versions (v1, v2) are unchanged. Role policy stays v13. The v2 function
-- stays installed and unused so this migration deletes nothing.
CREATE FUNCTION canonical_initial_lineage_registration_apply_v3() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog SET row_security=off AS $$
DECLARE p jsonb; b jsonb; basis jsonb; a jsonb; g jsonb; n record; snapshot record; receipt record;
 store text; governance_revision bigint; head_revision bigint; head_id text; occupied bigint; catalog_bytes bigint; manifest_count bigint; contract text; prefix text; claims_json text;
 withdrawal_count bigint; withdrawal_last text; withdrawal_history jsonb;
BEGIN
 PERFORM set_config('search_path',format('pg_catalog, %I, pg_temp',TG_TABLE_SCHEMA),true);
 IF NOT (NEW.body IS JSON WITH UNIQUE KEYS) OR NOT (NEW.binding_body IS JSON WITH UNIQUE KEYS) OR NOT (NEW.grounding_body IS JSON WITH UNIQUE KEYS) THEN
  RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='ambiguous initial registration authority';
 END IF;
 p:=NEW.body::jsonb; contract:=p->>'contract_version'; b:=p->'binding'; basis:=b->'lineage_basis';a:=b->'supersession_anchor';g:=NEW.grounding_body::jsonb;
 IF contract IS NULL OR contract NOT IN ('core-initial-lineage-registration/v1','core-initial-lineage-registration/v2') THEN
  RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='unknown initial registration contract version';
 END IF;
 prefix:=CASE contract WHEN 'core-initial-lineage-registration/v1' THEN 'initial-lineage-review:v1:sha256:' ELSE 'initial-lineage-review:v2:sha256:' END;
 IF NEW.body IS DISTINCT FROM initial_registration_payload_json_v1(p)
 OR NEW.binding_body IS DISTINCT FROM '{"contract_version":"'||contract||'","binding":'||initial_registration_binding_json_v1(b)||'}'
 OR b->>'lineage_key' IS DISTINCT FROM 'lineage:v1:sha256:'||encode(sha256(convert_to('{"contract_version":"supersession-lineage/v1","basis":'||initial_registration_basis_json_v1(basis,true)||'}','UTF8')),'hex')
 OR (contract='core-initial-lineage-registration/v1' AND b->>'creation_object_manifest_hash' IS DISTINCT FROM 'object-claim-manifest:v1:sha256:'||encode(sha256(convert_to('{"contract_version":"supersession-closure-cut/v1","coverage_policy":"classified_admitted_source_object_claims/v1","source_object":'||initial_registration_basis_json_v1(basis,false)||',"claims":[{"node_id":'||initial_registration_json_string_v1(b->>'claim_id')||'}]}','UTF8')),'hex'))
 OR (contract='core-initial-lineage-registration/v2' AND coalesce(b->>'creation_object_manifest_hash','') !~ '^object-claim-manifest:v1:sha256:[0-9a-f]{64}$')
 OR coalesce(b->>'grounding_hash','') !~ '^sha256:[0-9a-f]{64}$'
 OR coalesce(b->>'observation_hash','') !~ '^sha256:[0-9a-f]{64}$'
 OR coalesce(b->>'governance_digest','') !~ '^sha256:[0-9a-f]{64}$'
 OR coalesce(b->>'original_admission_id','') !~ '^adm:.+'
 OR coalesce(b->>'original_occurrence_id','') !~ '^occ:.+'
 OR coalesce(b->>'claim_id','') !~ '^canon-node:.+'
 OR EXISTS(SELECT 1 FROM jsonb_object_keys(g) key WHERE key NOT IN ('governance_revision','node','source','related_governance')) THEN
  RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='noncanonical initial registration authority';
 END IF;
 PERFORM evidence_governance_lock_v1('evidence_governance_head'::regclass);
 SELECT store_id,revision INTO STRICT store,governance_revision FROM evidence_governance_head WHERE singleton;
 SELECT revision,head_event_id INTO STRICT head_revision,head_id FROM canonical_supersession_admission_head WHERE chain_key='canonical-supersession/v1';
 IF b->>'store_id' IS DISTINCT FROM store OR b->>'claim_id' IS DISTINCT FROM NEW.claim_id OR b->>'lineage_key' IS DISTINCT FROM NEW.lineage_key
 OR p->>'request_id' IS DISTINCT FROM NEW.request_id
 OR NEW.binding_body::jsonb IS DISTINCT FROM jsonb_build_object('contract_version',p->'contract_version','binding',b)
 OR p->>'review_subject_id' IS DISTINCT FROM prefix || encode(sha256(convert_to(NEW.binding_body,'UTF8')),'hex')
 OR b->>'grounding_hash' IS DISTINCT FROM 'sha256:' || encode(sha256(convert_to(NEW.grounding_body,'UTF8')),'hex')
 OR coalesce(octet_length(btrim(p->>'reviewer')),0) NOT BETWEEN 1 AND 200
 OR coalesce(octet_length(btrim(p->>'reason')),0) NOT BETWEEN 1 AND 2000
 OR a->>'chain_key' IS DISTINCT FROM 'canonical-supersession/v1'
 OR (a->>'revision')::bigint IS DISTINCT FROM head_revision OR a->>'head_event_id' IS DISTINCT FROM head_id
 OR (g->>'governance_revision')::bigint IS DISTINCT FROM governance_revision THEN
  RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='initial registration exact review or anchor mismatch';
 END IF;
 SELECT * INTO STRICT n FROM canonical_graph_nodes WHERE canonical_node_id=NEW.claim_id;
 IF n.node_kind<>'source_claim' OR n.origin_proposal_occurrence_id IS DISTINCT FROM b->>'original_occurrence_id'
 OR NOT EXISTS(SELECT 1 FROM admission_decisions d WHERE d.admission_decision_id=b->>'original_admission_id'
  AND d.proposal_occurrence_id=n.origin_proposal_occurrence_id AND d.canonical_ref=NEW.claim_id AND d.outcome='admitted')
 OR jsonb_typeof(g->'source') IS DISTINCT FROM 'object'
 OR g #>> '{source,review_package,proposal_basis,proposal_occurrence_id}' IS DISTINCT FROM b->>'original_occurrence_id'
 OR g #>> '{node,CanonicalID}' IS DISTINCT FROM NEW.claim_id OR g #> '{node,Payload}' IS DISTINCT FROM n.payload
 OR g #> '{node,OriginProposal,SourceRefs}' IS DISTINCT FROM (SELECT source_refs FROM proposal_occurrences WHERE proposal_occurrence_id=n.origin_proposal_occurrence_id)
 OR g #> '{node,Temporal}' IS DISTINCT FROM n.temporal OR g #> '{node,Provenance}' IS DISTINCT FROM n.provenance
 OR EXISTS(SELECT 1 FROM canonical_supersession_members WHERE canonical_node_id=NEW.claim_id)
 OR EXISTS(SELECT 1 FROM canonical_supersession_lineages WHERE lineage_key=NEW.lineage_key)
 OR EXISTS(SELECT 1 FROM canonical_graph_edges WHERE relation='supersedes' AND to_node_id=NEW.claim_id) THEN
  RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='initial registration requires original unclassified source claim and fresh lineage';
 END IF;
 SELECT count(*),(SELECT w.event_id FROM canonical_withdrawal_events w WHERE w.target_id=NEW.claim_id ORDER BY w.revision DESC LIMIT 1)
 INTO withdrawal_count,withdrawal_last FROM canonical_withdrawal_events WHERE target_id=NEW.claim_id;
 withdrawal_history:=g #> '{related_governance,withdrawal}';
 IF jsonb_typeof(withdrawal_history) IS DISTINCT FROM 'array' THEN
  RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='initial registration grounding does not carry the claim''s current withdrawal history';
 END IF;
 IF jsonb_array_length(withdrawal_history) IS DISTINCT FROM withdrawal_count
 OR withdrawal_history #>> '{-1,event_id}' IS DISTINCT FROM withdrawal_last THEN
  RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='initial registration grounding does not carry the claim''s current withdrawal history';
 END IF;
 SELECT ss.* INTO STRICT snapshot FROM proposal_occurrences po JOIN extraction_attempts ea USING(extraction_attempt_id)
 JOIN extraction_runs er USING(extraction_run_id) JOIN source_snapshots ss USING(source_snapshot_id) WHERE po.proposal_occurrence_id=n.origin_proposal_occurrence_id AND po.admission_outcome='admitted' AND po.canonical_ref=NEW.claim_id;
 SELECT * INTO STRICT receipt FROM external_source_intake_receipts WHERE request_id=b->>'observation_receipt_id';
 IF snapshot.source_system<>'external_document' OR snapshot.source_snapshot_id IS DISTINCT FROM b->>'snapshot_id'
 OR snapshot.origin_metadata->>'external_source_schema' IS DISTINCT FROM 'external-source-envelope-v1'
 OR snapshot.origin_metadata->>'external_content_fidelity' IS DISTINCT FROM 'verbatim'
 OR snapshot.origin_metadata->>'external_source_system' IS DISTINCT FROM basis->>'source_system'
 OR snapshot.origin_metadata->>'external_source_namespace' IS DISTINCT FROM basis->>'source_namespace'
 OR snapshot.origin_metadata->>'external_object_type' IS DISTINCT FROM basis->>'object_type'
 OR snapshot.origin_metadata->>'external_object_id' IS DISTINCT FROM basis->>'object_id'
 OR receipt.source_snapshot_id IS DISTINCT FROM snapshot.source_snapshot_id OR receipt.extraction_view_id IS DISTINCT FROM b->>'view_id'
 OR receipt.receipt_payload_hash IS DISTINCT FROM b->>'observation_hash'
 OR NOT EXISTS(SELECT 1 FROM extraction_views v WHERE v.extraction_view_id=b->>'view_id' AND v.source_snapshot_id=snapshot.source_snapshot_id)
 OR EXISTS(SELECT 1 FROM proposal_occurrences po CROSS JOIN LATERAL jsonb_array_elements(po.source_refs) ref WHERE po.proposal_occurrence_id=n.origin_proposal_occurrence_id AND ref->>'extraction_view_id' IS DISTINCT FROM b->>'view_id') THEN
  RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='initial registration source/observation binding mismatch';
 END IF;
 SELECT count(*),string_agg('{"node_id":'||initial_registration_json_string_v1(cn.canonical_node_id)||CASE WHEN m.lineage_key IS NULL THEN '' ELSE ',"lineage_key":'||initial_registration_json_string_v1(m.lineage_key) END||'}',',' ORDER BY cn.canonical_node_id COLLATE "C")
 INTO manifest_count,claims_json FROM canonical_graph_nodes cn JOIN proposal_occurrences po ON po.proposal_occurrence_id=cn.origin_proposal_occurrence_id
 JOIN extraction_attempts ea USING(extraction_attempt_id) JOIN extraction_runs er USING(extraction_run_id) JOIN source_snapshots ss USING(source_snapshot_id)
 LEFT JOIN canonical_supersession_members m ON m.canonical_node_id=cn.canonical_node_id
 WHERE cn.node_kind='source_claim' AND ss.source_system='external_document'
 AND ss.origin_metadata->>'external_source_system'=basis->>'source_system' AND ss.origin_metadata->>'external_source_namespace'=basis->>'source_namespace'
 AND ss.origin_metadata->>'external_object_type'=basis->>'object_type' AND ss.origin_metadata->>'external_object_id'=basis->>'object_id';
 IF contract='core-initial-lineage-registration/v1' THEN
  IF manifest_count<>1 THEN RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='initial registration object manifest is not singleton'; END IF;
 ELSE
  -- v2 covers an object with other admitted claims: the bound hash must equal the complete claim list read now.
  IF manifest_count<2 OR manifest_count>50000 THEN RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='initial registration v2 requires an object with 2..50000 admitted claims'; END IF;
  IF b->>'creation_object_manifest_hash' IS DISTINCT FROM 'object-claim-manifest:v1:sha256:'||encode(sha256(convert_to('{"contract_version":"supersession-closure-cut/v1","coverage_policy":"classified_admitted_source_object_claims/v1","source_object":'||initial_registration_basis_json_v1(basis,false)||',"claims":['||claims_json||']}','UTF8')),'hex') THEN
   RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='initial registration v2 object manifest does not match the complete admitted claim list';
  END IF;
 END IF;
 -- Canonical record array bytes: brackets + records + separating commas.
 SELECT count(*),coalesce(sum(octet_length('{"event_id":"'||event_id||'","payload":'||body||'}')),0) INTO occupied,catalog_bytes FROM canonical_initial_lineage_registrations;
 catalog_bytes:=2+catalog_bytes+occupied+octet_length('{"event_id":"'||NEW.event_id||'","payload":'||NEW.body||'}');
 IF occupied+1>10000 OR catalog_bytes>16777216 THEN RAISE EXCEPTION USING ERRCODE='54000',MESSAGE='initial registration catalog capacity exceeded'; END IF;
 INSERT INTO canonical_supersession_lineages(lineage_key,contract_version,source_system,source_namespace,object_type,object_id,slot_kind,slot_id)
 VALUES(NEW.lineage_key,'supersession-lineage/v1',basis->>'source_system',basis->>'source_namespace',basis->>'object_type',basis->>'object_id',basis->>'slot_kind',basis->>'slot_id');
 INSERT INTO canonical_supersession_members(canonical_node_id,lineage_key,first_admission_event_id,was_bootstrapped,initial_registration_event_id)
 VALUES(NEW.claim_id,NEW.lineage_key,NULL,false,NEW.event_id);
 RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION canonical_initial_lineage_registration_apply_v3() FROM PUBLIC;
DROP TRIGGER canonical_initial_registration_apply ON canonical_initial_lineage_registrations;
CREATE TRIGGER canonical_initial_registration_apply BEFORE INSERT ON canonical_initial_lineage_registrations
 FOR EACH ROW EXECUTE FUNCTION canonical_initial_lineage_registration_apply_v3();
