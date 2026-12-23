package securityincidents

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/fields"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/servicenow"
)

// Table is Security Incident Response's table of security incidents (the instance feature
// names it too, to tell whether the application is installed).
const Table = "sn_si_incident"

const (
	// depth is more tables than any real hierarchy has: a loop in sys_db_object stops there.
	depth = 10
	// defaultDisplay is the field a table's records are shown by when the dictionary names
	// none.
	defaultDisplay = "name"
	// userTable is people, who are found by their user ID and email as well as by name.
	userTable = "sys_user"
)

// sysID is a record's sys_id: 32 hexadecimal digits.
var sysID = regexp.MustCompile(`^[0-9a-f]{32}$`)

var overrideFields = []string{"element", "default_value", "default_value_override", "read_only", "read_only_override",
	"mandatory", "mandatory_override"}

// IsSysID reports whether text is a record's sys_id (32 hexadecimal digits).
func IsSysID(text string) bool { return sysID.MatchString(text) }

// Client is security incidents through the Table API: their fields, the incidents
// themselves, and making one. What it reads of the instance's tables it reads once.
type Client struct {
	tables      *servicenow.Tables
	hierarchies map[string][]string
	displays    map[string]string
}

// New is a client for the instance tables reads.
func New(tables *servicenow.Tables) *Client {
	return &Client{tables: tables, hierarchies: map[string][]string{}, displays: map[string]string{}}
}

// Hierarchy is table and the tables it extends, nearest first: sn_si_incident, sm_order,
// task.
func (c *Client) Hierarchy(ctx context.Context, table string) ([]string, error) {
	if err := servicenow.CheckTable(table); err != nil {
		return nil, err
	}
	if held, known := c.hierarchies[table]; known {
		return held, nil
	}
	var found []string
	for name := table; name != "" && !slices.Contains(found, name) && len(found) < depth; {
		query, err := servicenow.Condition("name", name, "")
		if err != nil {
			return nil, err
		}
		row, exists, err := c.tables.First(ctx, "sys_db_object", query, "name", "super_class.name")
		if err != nil {
			return nil, err
		}
		if !exists {
			break
		}
		found = append(found, name)
		name = fields.Text(row, "super_class.name")
	}
	if len(found) == 0 {
		missing := errs.NotFoundf("this instance has no %s table", table)
		if table == Table {
			missing = missing.WithHint("Security Incident Response is not installed: see snow instance")
		}
		return nil, missing
	}
	c.hierarchies[table] = found
	return found, nil
}

// Fields are every field a security incident has, by name: each as the table nearest the
// security incident defines it, with that table's overrides and choices.
func (c *Client) Fields(ctx context.Context) ([]Field, error) {
	hierarchy, err := c.Hierarchy(ctx, Table)
	if err != nil {
		return nil, err
	}
	tables := strings.Join(hierarchy, ",")
	defined, err := c.tables.Records(ctx, "sys_dictionary", servicenow.Query{Query: "nameIN" + tables + "^active=true", Fields: dictionaryFields})
	if err != nil {
		return nil, err
	}
	overrides, err := c.tables.Records(ctx, "sys_dictionary_override", servicenow.Query{Query: "name=" + Table, Fields: overrideFields})
	if err != nil {
		return nil, err
	}
	choices, err := c.tables.Records(ctx, "sys_choice", servicenow.Query{
		Query: "nameIN" + tables + "^inactive=false^language=en", Fields: choiceFields})
	if err != nil {
		return nil, err
	}
	found := nearestFields(defined, hierarchy)
	for _, override := range overrides {
		name := fields.Text(override, "element")
		if one, known := found[name]; known {
			found[name] = one.Overridden(override)
		}
	}
	for name, offered := range nearestChoices(choices, hierarchy) {
		if one, known := found[name]; known {
			found[name] = one.WithChoices(offered)
		}
	}
	names := make([]string, 0, len(found))
	for name := range found {
		names = append(names, name)
	}
	slices.Sort(names)
	sorted := make([]Field, len(names))
	for index, name := range names {
		sorted[index] = found[name]
	}
	return sorted, nil
}

// Listing is which security incidents to list: the open ones unless All, those assigned to
// whoever is signed in with Mine, those matching the encoded Query, and at most Limit of
// them (0 for no limit).
type Listing struct {
	All   bool
	Mine  bool
	Query string
	Limit int
}

// SecurityIncidents are the security incidents asked for, newest first.
func (c *Client) SecurityIncidents(ctx context.Context, asked Listing) ([]SecurityIncident, error) {
	if strings.ContainsAny(asked.Query, "\r\n") {
		return nil, errs.Inputf("an encoded query is one line")
	}
	var parts []string
	if !asked.All {
		parts = append(parts, "active=true")
	}
	if asked.Mine {
		parts = append(parts, "assigned_to=javascript:gs.getUserID()")
	}
	if asked.Query != "" {
		parts = append(parts, asked.Query)
	}
	parts = append(parts, "ORDERBYDESCopened_at")
	rows, err := c.tables.Records(ctx, Table, servicenow.Query{Query: strings.Join(parts, "^"), Fields: incidentFields, Limit: asked.Limit, DisplayValue: true})
	if err != nil {
		return nil, err
	}
	found := make([]SecurityIncident, len(rows))
	for index, row := range rows {
		found[index] = SecurityIncidentFrom(row)
	}
	return found, nil
}

// OpenWith is the newest open security incident whose short description is this, or nil.
func (c *Client) OpenWith(ctx context.Context, shortDescription string) (*SecurityIncident, error) {
	query, err := servicenow.Condition("short_description", shortDescription, "")
	if err != nil {
		return nil, err
	}
	found, err := c.SecurityIncidents(ctx, Listing{Query: query, Limit: 1})
	if err != nil || len(found) == 0 {
		return nil, err
	}
	return &found[0], nil
}

// DisplayField is the field table's records are shown by: the one its dictionary (or a
// table it extends) marks as the display, else name.
func (c *Client) DisplayField(ctx context.Context, table string) (string, error) {
	if held, known := c.displays[table]; known {
		return held, nil
	}
	hierarchy, err := c.Hierarchy(ctx, table)
	if err != nil {
		return "", err
	}
	rows, err := c.tables.Records(ctx, "sys_dictionary", servicenow.Query{
		Query: "nameIN" + strings.Join(hierarchy, ",") + "^display=true", Fields: []string{"name", "element"}})
	if err != nil {
		return "", err
	}
	marked := nearestName(rows, hierarchy)
	if marked == "" {
		marked = defaultDisplay
	}
	c.displays[table] = marked
	return marked, nil
}

// Reference is the record of table that text names, as its sys_id and the name it is shown
// by. text is a sys_id, or the record's display value (a group's or a person's name); a
// person may be named by user ID or email too. Nothing but space names nobody: asked as it
// is, it would find whoever has no email.
func (c *Client) Reference(ctx context.Context, table, text string) (id, shown string, err error) {
	display, err := c.DisplayField(ctx, table)
	if err != nil {
		return "", "", err
	}
	nobody := errs.NotFoundf("no %s record is %s", table, util.PythonRepr(text)).
		WithHint("give its %s exactly, or its sys_id", display)
	if util.PythonStrip(text) == "" {
		return "", "", nobody
	}
	query, err := referenceQuery(table, display, text)
	if err != nil {
		return "", "", err
	}
	rows, err := c.tables.Records(ctx, table, servicenow.Query{Query: query, Fields: []string{"sys_id", display}, Limit: 2})
	switch {
	case err != nil:
		return "", "", err
	case len(rows) == 0:
		return "", "", nobody
	case len(rows) > 1:
		return "", "", errs.Ambiguousf("more than one %s record is %s", table, util.PythonRepr(text)).WithHint("give its sys_id instead")
	}
	if shown = fields.Text(rows[0], display); shown == "" {
		shown = text
	}
	return fields.Text(rows[0], "sys_id"), shown, nil
}

// referenceQuery is the encoded query for the records of table that text names.
func referenceQuery(table, display, text string) (string, error) {
	if IsSysID(text) {
		return servicenow.Condition("sys_id", text, "")
	}
	names := []string{display}
	if table == userTable {
		names = append(names, "user_name", "email")
	}
	conditions := make([]string, len(names))
	for index, name := range names {
		var err error
		if conditions[index], err = servicenow.Condition(name, text, ""); err != nil {
			return "", err
		}
	}
	return strings.Join(conditions, "^OR"), nil
}

// IsMember reports whether the user with sys_id user is a member of the group with sys_id
// group.
func (c *Client) IsMember(ctx context.Context, user, group string) (bool, error) {
	byUser, err := servicenow.Condition("user", user, "")
	if err != nil {
		return false, err
	}
	byGroup, err := servicenow.Condition("group", group, "")
	if err != nil {
		return false, err
	}
	_, found, err := c.tables.First(ctx, "sys_user_grmember", byUser+"^"+byGroup, "sys_id")
	return found, err
}

// Create makes a security incident from values (each field's stored value).
func (c *Client) Create(ctx context.Context, values map[string]string) (SecurityIncident, error) {
	record, err := c.tables.Insert(ctx, Table, values)
	if err != nil {
		return SecurityIncident{}, err
	}
	made := SecurityIncidentFrom(record)
	if made.SysID == "" {
		return SecurityIncident{}, errs.APIf("ServiceNow: the new security incident came back without a sys_id")
	}
	return made, nil
}

// nearestFields has each field once, as the table nearest the start of hierarchy defines
// it. A row with no element is the table's own record, not a field.
func nearestFields(rows []servicenow.Record, hierarchy []string) map[string]Field {
	chosen := map[string]Field{}
	for _, row := range rows {
		one := FieldFrom(row)
		place := slices.Index(hierarchy, one.Table)
		if one.Name == "" || place < 0 {
			continue
		}
		if held, known := chosen[one.Name]; !known || place < slices.Index(hierarchy, held.Table) {
			chosen[one.Name] = one
		}
	}
	return chosen
}

// nearestChoices has each field's choices, from the table nearest the start of hierarchy
// that has any: a table's own choices for a field replace those of the table it extends.
func nearestChoices(rows []servicenow.Record, hierarchy []string) map[string][]Choice {
	chosen := map[string][]Choice{}
	places := map[string]int{}
	for _, row := range rows {
		name, place := fields.Text(row, "element"), slices.Index(hierarchy, fields.Text(row, "name"))
		if name == "" || place < 0 {
			continue
		}
		held, known := places[name]
		if known && place > held {
			continue
		}
		if !known || place < held {
			places[name], chosen[name] = place, nil
		}
		chosen[name] = append(chosen[name], ChoiceFrom(row))
	}
	return chosen
}

// nearestName is the element of the row from the table nearest the start of hierarchy, the
// first by name when that table has more than one; empty when there is none.
func nearestName(rows []servicenow.Record, hierarchy []string) string {
	best, nearest := "", len(hierarchy)
	for _, row := range rows {
		name, place := fields.Text(row, "element"), slices.Index(hierarchy, fields.Text(row, "name"))
		if name == "" || place < 0 {
			continue
		}
		if place < nearest || (place == nearest && name < best) {
			best, nearest = name, place
		}
	}
	return best
}
