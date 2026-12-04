package migrations

const contradictionEdgeMigration = "000064_contradiction_corrections.up.sql"

func init() {
	const proposals = "canonical_contradiction_proposals"
	guards := map[string]string{
		"canonical_contradiction_edge_events":     "canonical_contradiction_edge_event_guard_v1",
		"canonical_contradiction_pair_reopenings": "canonical_contradiction_pair_reopening_guard_v1",
	}
	for _, name := range []string{guards["canonical_contradiction_edge_events"], guards["canonical_contradiction_pair_reopenings"], "canonical_contradiction_proposal_round_v1"} {
		requiredFixedCoreFunctions = append(requiredFixedCoreFunctions, requiredFixedCoreFunction{Migration: contradictionEdgeMigration, Name: name, Result: "trigger", SecurityDefiner: true, Config: []string{"search_path=pg_catalog", "row_security=off"}, RequirePublicExecuteRevoked: true})
	}
	requiredFixedCoreTriggers = append(requiredFixedCoreTriggers, requiredFixedCoreTrigger{Migration: contradictionEdgeMigration, Table: proposals, Name: "canonical_contradiction_proposal_round", Function: "canonical_contradiction_proposal_round_v1", TriggerType: 1 | 2 | 4 | 16})
	requiredFixedCoreColumns = append(requiredFixedCoreColumns, requiredFixedCoreColumn{Migration: contradictionEdgeMigration, Table: proposals, Name: "reopens_proposal_id", DataType: "text"})
	for _, c := range []requiredFixedCoreConstraint{
		{Name: proposals + "_reopens_key", Type: "u", Definition: "UNIQUE (reopens_proposal_id)"},
		{Name: proposals + "_reopens_fkey", Type: "f", Definition: "FOREIGN KEY (reopens_proposal_id) REFERENCES " + proposals + "(canonical_contradiction_proposal_id)"},
		{Name: proposals + "_round_key", Type: "u", Definition: "UNIQUE NULLS NOT DISTINCT (node_a_id, node_b_id, relation, reopens_proposal_id)"},
	} {
		c.Migration, c.Table = contradictionEdgeMigration, proposals
		requiredFixedCoreConstraints = append(requiredFixedCoreConstraints, c)
	}
	for table, guard := range guards {
		for _, t := range []requiredFixedCoreTrigger{
			{Name: "evidence_governance_touch", Function: "evidence_governance_touch_v1", TriggerType: 2 | 4 | 8 | 16 | 32},
			{Name: table + "_immutable_rows", Function: "external_record_immutable", TriggerType: 1 | 2 | 8 | 16},
			{Name: table + "_immutable_table", Function: "external_record_immutable", TriggerType: 2 | 32},
			{Name: table + "_review_guard", Function: guard, TriggerType: 1 | 2 | 4},
		} {
			t.Migration, t.Table = contradictionEdgeMigration, table
			requiredFixedCoreTriggers = append(requiredFixedCoreTriggers, t)
		}
		for _, c := range []requiredFixedCoreColumn{
			{Name: "event_id", DataType: "text", NotNull: true}, {Name: "request_id", DataType: "text", NotNull: true}, {Name: "target_id", DataType: "text", NotNull: true},
			{Name: "revision", DataType: "bigint", NotNull: true}, {Name: "previous_event_id", DataType: "text"}, {Name: "body", DataType: "text", NotNull: true},
			{Name: "recorded_at", DataType: "timestamp with time zone", NotNull: true, Default: "clock_timestamp()"},
		} {
			c.Migration, c.Table = contradictionEdgeMigration, table
			requiredFixedCoreColumns = append(requiredFixedCoreColumns, c)
		}
		constraints := []requiredFixedCoreConstraint{
			{Name: table + "_pkey", Type: "p", Definition: "PRIMARY KEY (event_id)"},
			{Name: table + "_request_id_key", Type: "u", Definition: "UNIQUE (request_id)"},
			{Name: table + "_body_check", Type: "c", Definition: "CHECK (((octet_length(body) >= 1) AND (octet_length(body) <= 1048576)))"},
			{Name: table + "_request_id_check", Type: "c", Definition: "CHECK (((octet_length(request_id) >= 1) AND (octet_length(request_id) <= 200)))"},
			{Name: table + "_digest", Type: "c", Definition: "CHECK ((event_id = ('governance:sha256:'::text || encode(sha256(convert_to(body, 'UTF8'::name)), 'hex'::text))))"},
		}
		if table == "canonical_contradiction_edge_events" {
			constraints = append(constraints,
				requiredFixedCoreConstraint{Name: table + "_target_id_revision_key", Type: "u", Definition: "UNIQUE (target_id, revision)"},
				requiredFixedCoreConstraint{Name: table + "_previous_event_id_fkey", Type: "f", Definition: "FOREIGN KEY (previous_event_id) REFERENCES " + table + "(event_id)"},
				requiredFixedCoreConstraint{Name: table + "_target_id_fkey", Type: "f", Definition: "FOREIGN KEY (target_id) REFERENCES canonical_graph_edges(canonical_edge_id)"},
				requiredFixedCoreConstraint{Name: table + "_revision_check", Type: "c", Definition: "CHECK ((revision > 0))"})
		} else {
			constraints = append(constraints,
				requiredFixedCoreConstraint{Name: table + "_target_id_key", Type: "u", Definition: "UNIQUE (target_id)"},
				requiredFixedCoreConstraint{Name: table + "_target_id_fkey", Type: "f", Definition: "FOREIGN KEY (target_id) REFERENCES " + proposals + "(canonical_contradiction_proposal_id)"},
				requiredFixedCoreConstraint{Name: table + "_revision_check", Type: "c", Definition: "CHECK ((revision = 1))"},
				requiredFixedCoreConstraint{Name: table + "_previous_event_id_check", Type: "c", Definition: "CHECK ((previous_event_id IS NULL))"})
		}
		for _, c := range constraints {
			c.Migration, c.Table = contradictionEdgeMigration, table
			requiredFixedCoreConstraints = append(requiredFixedCoreConstraints, c)
		}
	}
}
