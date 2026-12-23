package snowfake

import "strconv"

// The records Security Incident Response brings: two groups (Ana is in the first), Bob,
// and the open security incident.
const (
	GroupID      = "8a4dde73c6112278017a6a4baf547aa7"
	OtherGroupID = "287ebd7da9fe198100f92cc8d1d2154e"
	BobID        = "62826bf03710200044e0bfc8bcbe5df1"
	SIRID        = "46d44a4b2f13000044e0bfc8fb99b6fd"
)

// column is a sys_dictionary row, with overrides.
func column(table, element, label, kind string, overrides Row) Row {
	row := Row{
		"name": table, "element": element, "column_label": label, "internal_type": kind, "reference": "", "mandatory": "false",
		"read_only": "false", "max_length": "40", "default_value": "", "choice": "0", "display": "false", "active": "true",
	}
	for key, value := range overrides {
		row[key] = value
	}
	return row
}

// choices are sys_choice rows of a field: each pair a value and its label.
func choices(table, element, dependsOn string, pairs ...[2]string) []Row {
	rows := make([]Row, 0, len(pairs))
	for place, pair := range pairs {
		rows = append(rows, Row{
			"name": table, "element": element, "value": pair[0], "label": pair[1], "sequence": strconv.Itoa(place),
			"dependent_value": dependsOn, "inactive": "false", "language": "en",
		})
	}
	return rows
}

// AddSecurityIncidents gives f Security Incident Response, and is f: the table and the two
// it extends, their fields and choices, groups and their members, and two security
// incidents.
func (f *Fake) AddSecurityIncidents() *Fake {
	add := func(table string, rows ...Row) { f.Tables[table] = append(f.Tables[table], rows...) }
	add("sys_db_object",
		Row{"name": "sn_si_incident", "super_class.name": "sm_order"},
		Row{"name": "sm_order", "super_class.name": "task"},
		Row{"name": "task", "super_class.name": ""},
		Row{"name": "sys_user_group", "super_class.name": ""})
	add("sys_dictionary",
		column("task", "", "Task", "collection", nil),
		column("task", "number", "Number", "string", Row{"display": "true"}),
		column("task", "sys_created_on", "Created", "glide_date_time", nil),
		column("task", "short_description", "Short description", "string", Row{"max_length": "160", "choice": "2"}),
		column("task", "description", "Description", "string", Row{"max_length": "4000"}),
		column("task", "state", "State", "integer", Row{"choice": "3", "default_value": "1"}),
		column("task", "active", "Active", "boolean", Row{"default_value": "true"}),
		column("task", "closed_at", "Closed", "glide_date_time", nil),
		column("task", "contact_type", "Contact type", "string", Row{"choice": "1"}),
		column("task", "assignment_group", "Assignment group", "reference", Row{"reference": "sys_user_group"}),
		column("task", "assigned_to", "Assigned to", "reference", Row{"reference": "sys_user"}),
		column("task", "opened_by", "Opened by", "reference", Row{"reference": "sys_user", "default_value": "javascript:gs.getUserID()"}),
		column("task", "watch_list", "Watch list", "glide_list", Row{"reference": "sys_user"}),
		column("task", "work_notes", "Work notes", "journal_input", Row{"max_length": ""}),
		column("sm_order", "category", "Category", "string", Row{"choice": "1"}),
		column("sm_order", "subcategory", "Subcategory", "string", Row{"choice": "1"}),
		column("sn_si_incident", "severity", "Severity", "integer", Row{"choice": "3", "default_value": "2"}),
		column("sn_si_incident", "risk", "Risk", "integer", Row{"choice": "1"}),
		column("sn_si_incident", "information_impact", "Information Impact", "glide_list", Row{"choice": "1"}),
		column("sn_si_incident", "attack_vector", "Attack Vector", "glide_list", nil),
		column("sn_si_incident", "confidence_score", "Confidence score", "decimal", Row{"read_only": "true"}),
		column("sn_si_incident", "risk_score", "Risk score", "integer", nil),
		column("sn_si_incident", "enforce_restriction", "Enforce restriction", "boolean", nil),
		column("sn_si_incident", "incident_detection_date", "Incident Detection Date", "glide_date_time", nil),
		column("sn_si_incident", "source_ip", "Source IP", "string", Row{"max_length": "12"}),
		column("sn_si_incident", "alert_sensor", "Alert Sensor", "reference", Row{"reference": "sys_user_group", "choice": "1"}),
		column("sys_user", "name", "Name", "string", Row{"display": "true"}),
		column("sys_user_group", "name", "Name", "string", Row{"display": "true"}),
		column("old_table", "severity", "Severity", "string", nil),
		column("sn_si_incident", "retired", "Retired", "string", Row{"active": "false"}))
	add("sys_dictionary_override",
		Row{"name": "sn_si_incident", "element": "state", "default_value": "javascript:x()", "default_value_override": "true",
			"read_only_override": "false"},
		Row{"name": "sn_si_incident", "element": "closed_at", "read_only": "true", "read_only_override": "true", "mandatory": "true",
			"mandatory_override": "true"},
		Row{"name": "sn_si_incident", "element": "gone", "read_only": "true", "read_only_override": "true"})
	for _, rows := range [][]Row{
		choices("task", "state", "", [2]string{"1", "Open"}, [2]string{"3", "Closed Complete"}),
		choices("sn_si_incident", "state", "", [2]string{"10", "Draft"}, [2]string{"16", "Analysis"}, [2]string{"3", "Closed"}),
		choices("task", "contact_type", "", [2]string{"email", "Email"}, [2]string{"phone", "Phone"}),
		choices("sn_si_incident", "contact_type", "", [2]string{"siem", "SIEM"}, [2]string{"email", "Email"}),
		choices("sn_si_incident", "severity", "", [2]string{"1", "1 - High"}, [2]string{"2", "2 - Medium"}, [2]string{"3", "3 - Low"}),
		choices("sn_si_incident", "risk", "", [2]string{"1", "Very High"}, [2]string{"2", "High"}, [2]string{"3", "Moderate"}),
		choices("sn_si_incident", "category", "", [2]string{"Phishing", "Phishing"},
			[2]string{"Reconnaissance activity", "Reconnaissance activity"}),
		choices("sn_si_incident", "subcategory", "Phishing", [2]string{"35", "Spear phishing"}, [2]string{"25", "Scam e-mail activity"}),
		choices("sn_si_incident", "subcategory", "Reconnaissance activity", [2]string{"35", "Unauthorized monitoring"},
			[2]string{"21", "Port scanning"}),
		choices("sn_si_incident", "information_impact", "", [2]string{"privacy_breach", "Privacy Breach"},
			[2]string{"integrity_loss", "Integrity Loss"}),
		choices("other_table", "severity", "", [2]string{"9", "Nine"}),
	} {
		add("sys_choice", rows...)
	}
	add("sys_user", UserRecord(Row{"sys_id": BobID, "user_name": "bob", "name": "Bob Builder", "email": "bob@corp.example"}))
	add("sys_user_group",
		Row{"sys_id": GroupID, "name": "Security Incident Response"},
		Row{"sys_id": OtherGroupID, "name": "Network"},
		Row{"sys_id": "11111111111111111111111111111111", "name": "Twins"},
		Row{"sys_id": "22222222222222222222222222222222", "name": "Twins"})
	add("sys_user_grmember", Row{"sys_id": "33333333333333333333333333333333", "user": UserID, "group": GroupID})
	add("sn_si_incident",
		Row{"sys_id": SIRID, "number": "SIR0010001", "short_description": "Port scan from the internet", "state": "Analysis",
			"severity": "2 - Medium", "priority": "3 - Moderate", "risk": "Moderate", "category": "Reconnaissance activity",
			"subcategory": "Port scanning", "assignment_group": "Security Incident Response", "assigned_to": "Ana Analyst",
			"opened_at": "2026-12-19 10:00:00", "active": "true"},
		Row{"sys_id": "44444444444444444444444444444444", "number": "SIR0010002", "short_description": "Lost laptop", "state": "Closed",
			"severity": "3 - Low", "priority": "4 - Low", "risk": "Moderate", "category": "Equipment loss", "subcategory": "",
			"assignment_group": "", "assigned_to": "", "opened_at": "2026-12-01 10:00:00", "active": "false"})
	return f
}
