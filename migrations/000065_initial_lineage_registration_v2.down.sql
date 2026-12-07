DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM canonical_initial_lineage_registrations WHERE body::jsonb->>'contract_version'='core-initial-lineage-registration/v2') THEN
  RAISE EXCEPTION USING ERRCODE='23514',MESSAGE='cannot roll back populated initial registration v2 history';
 END IF;
END $$;
DROP TRIGGER canonical_initial_registration_apply ON canonical_initial_lineage_registrations;
CREATE TRIGGER canonical_initial_registration_apply BEFORE INSERT ON canonical_initial_lineage_registrations
 FOR EACH ROW EXECUTE FUNCTION canonical_initial_lineage_registration_apply_v1();
DROP FUNCTION canonical_initial_lineage_registration_apply_v2();
