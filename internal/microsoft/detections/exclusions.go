package detections

// Exclusions: what a custom detection rule should not alert on, kept apart from its query.
//
// A rule that alerts on a service account doing its job is tuned by editing its query, and
// the reason, the person who asked and the date it should be looked at again are lost in
// the diff. An exclusion keeps them beside the values it leaves out, in a file of its own:
//
//	exclusions:
//	  - kind: accounts                      # one of the rule's entity mapping groups
//	    values: [svc-backup@contoso.com]
//	    rules: [privileged-group-member-added]   # each by its id or file name, or "*"
//	    reason: The backup service adds itself to Backup Operators each night.
//	    expires: "2027-03-31"               # the last day it applies (UTC)
//	    ticket: CHG0012345                  # optional
//	    columns: [TargetAccountUpn]         # optional: only these of its mapped columns
//
// Each value is compared, in any case, with every column the rule maps for that kind, or
// with those of them columns names, so an account can be named as any of its mapped
// columns shows it. The exclusions that apply to a rule become one where appended to its
// query, which a continuous rule may use too:
//
//	| where tolower(tostring(TargetAccountUpn)) !in (@"svc-backup@contoso.com")
//
// The Terraform module appends the same line at deploy, from the same files, and
// fakes/sharedcases' detection-exclusions.json is the contract the two meet. An exclusion
// past its date is not applied, by either.
//
// So:
//
//	loaded := ReadExclusions(paths)             // every entry, and each problem, placed
//	line := ExclusionsWhere(names, columns, loaded.Exclusions, today)
//	ApplyExclusions(query, line)                // the query as it is deployed
//	CheckExclusions(loaded, rules, today)       // expired, unknown rules, unmapped kinds

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/pathlib"
	"github.com/libre-devops/ldo-go-cli/internal/core/pytext"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlcheck"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

var (
	// ExclusionKinds is the Terraform module's entity mapping groups, each a kind of entity
	// a rule can map.
	ExclusionKinds = []string{
		"accounts", "ai_agents", "amazon_resources", "azure_resources", "cloud_applications", "dns",
		"files", "google_cloud_resources", "hosts", "ips", "mail_clusters", "mail_messages",
		"mailboxes", "oauth_applications", "processes", "registry_keys", "registry_values",
		"security_groups", "teams_messages", "urls",
	}
	// ExclusionRequired is the keys every exclusion has.
	ExclusionRequired = []string{"kind", "values", "rules", "reason", "expires"}
	// ExclusionOptional is the keys an exclusion may have too.
	ExclusionOptional = []string{"ticket", "columns"}
)

const (
	// EveryRule is the rule name that stands for every rule.
	EveryRule = "*"
	// ExclusionWarnDays is how close to its date an exclusion is warned of, so it is
	// renewed or let lapse on purpose.
	ExclusionWarnDays = 30
	// ExclusionRule is the rule of every note about an exclusion.
	ExclusionRule = "exclusion"

	// The whitespace the Terraform module's regular expression (RE2's \s) trims from a
	// query's end.
	trailingSpace = " \t\n\f\r"
	dateLayout    = "2006-01-02"
)

var exclusionsShape = "write exclusions: followed by a list of entries, each with " + strings.Join(ExclusionRequired, ", ")

// Place is a line and a column in a file, both from 1.
type Place struct {
	Line   int
	Column int
}

// Exclusion is one entry of an exclusions file, read and checked, with where each part of
// it was written (Places, by key, and rules.0 for a list's first item; "" is the entry).
// Expires is the last day it applies, at midnight UTC.
type Exclusion struct {
	Kind    string
	Values  []string
	Rules   []string
	Reason  string
	Expires time.Time
	Ticket  string
	Columns []string
	Path    string
	Places  map[string]Place
}

// At is where part was written, or the entry when it was not.
func (e Exclusion) At(part string) (line, column int) {
	place, written := e.Places[part]
	if !written {
		place, written = e.Places[""]
	}
	if !written {
		return 1, 1
	}
	return place.Line, place.Column
}

// FileNote is a note, and the file it is about.
type FileNote struct {
	Path string
	Note jsontext.Note
}

// LoadedExclusions is every exclusion files held that could be used, and each problem
// with them, placed at its line and column in its file. An entry with a problem is not
// among the exclusions.
type LoadedExclusions struct {
	Exclusions []Exclusion
	Notes      []FileNote
	Files      int
}

// Errors is the problems that left an entry out.
func (l LoadedExclusions) Errors() []FileNote {
	errors := []FileNote{}
	for _, found := range l.Notes {
		if found.Note.Severity == "error" {
			errors = append(errors, found)
		}
	}
	return errors
}

// ReadExclusions is the exclusions in every file paths names, each checked as it is
// written.
func ReadExclusions(paths []string) LoadedExclusions {
	loaded := LoadedExclusions{Exclusions: []Exclusion{}, Notes: []FileNote{}, Files: len(paths)}
	for _, path := range pathlib.Texts(paths) {
		readExclusionsFile(path, &loaded)
	}
	return loaded
}

func readExclusionsFile(path string, loaded *LoadedExclusions) {
	note := func(line, column int, message string) {
		loaded.Notes = append(loaded.Notes, FileNote{path, exclusionNote(Place{line, column}, "error", message)})
	}
	file, err := textfiles.Read(path)
	if err != nil {
		note(1, 1, err.Error())
		return
	}
	scanned := yamlreader.Scan(file.Text)
	if scanned.Err != nil || scanned.Places == nil {
		loaded.Notes = append(loaded.Notes, FileNote{path, notReadNote(ExclusionRule, scanned.Err)})
		return
	}
	if len(scanned.Documents) > 1 {
		// Terraform's yamldecode refuses the whole file, so nothing in it would deploy.
		line, column := scanned.Places.At(1, value.Path{}, false)
		note(line, column, "an exclusions file holds one document, and Terraform refuses a second: move its "+
			"entries into the list above, or a file of their own")
		return
	}
	document, _ := objectOf(scanned.Documents[0])
	entries, isList := valueOf(document, "exclusions").([]any)
	if !isList {
		note(1, 1, "no exclusions: "+exclusionsShape)
		return
	}
	extras := slices.DeleteFunc(document.Keys(), func(key string) bool { return key == "exclusions" })
	sort.Strings(extras)
	for _, extra := range extras {
		line, column := scanned.Places.At(0, value.Path{extra}, true)
		note(line, column, "unknown key "+extra+": "+exclusionsShape)
	}
	// Each value written plain, by where it is: Terraform reads some as other than text.
	plain := map[Place]string{}
	for _, found := range scanned.Plains {
		if !found.Key {
			plain[Place{found.Line, found.Column}] = found.Text
		}
	}
	for index, entry := range entries {
		reader := newEntryReader(path, scanned.Places, index, plain)
		exclusion, usable := reader.read(entry)
		sort.SliceStable(reader.notes, func(first, second int) bool { return before(reader.notes[first], reader.notes[second]) })
		for _, found := range reader.notes {
			loaded.Notes = append(loaded.Notes, FileNote{path, found})
		}
		if usable {
			loaded.Exclusions = append(loaded.Exclusions, exclusion)
		}
	}
}

func exclusionNote(place Place, severity, message string) jsontext.Note {
	return jsontext.Note{Line: place.Line, Column: place.Column, Severity: severity, Rule: ExclusionRule, Message: message}
}

// entryReader reads one entry, saying where each problem in it is.
type entryReader struct {
	path   string
	places *yamlreader.Places
	index  int
	plain  map[Place]string
	notes  []jsontext.Note
	where  map[string]Place
}

func newEntryReader(path string, places *yamlreader.Places, index int, plain map[Place]string) *entryReader {
	reader := &entryReader{path: path, places: places, index: index, plain: plain}
	reader.where = map[string]Place{"": reader.keyAt()}
	return reader
}

// at is where the value path names in the entry was written.
func (r *entryReader) at(path ...any) Place {
	line, column := r.places.At(0, append(value.Path{"exclusions", r.index}, path...), false)
	return Place{line, column}
}

// keyAt is where the key path names in the entry was written, or the entry with no path.
func (r *entryReader) keyAt(path ...any) Place {
	line, column := r.places.At(0, append(value.Path{"exclusions", r.index}, path...), true)
	return Place{line, column}
}

func (r *entryReader) problem(place Place, message string) {
	r.notes = append(r.notes, exclusionNote(place, "error", message))
}

func (r *entryReader) read(found any) (Exclusion, bool) {
	entry, isObject := objectOf(found)
	if !isObject {
		r.problem(r.where[""], "an exclusion is a mapping: "+exclusionsShape)
		return Exclusion{}, false
	}
	r.keys(entry)
	kind, hasKind := r.kind(entry)
	values := r.texts(entry, "values")
	rules := r.rules(entry)
	reason := r.text(entry, "reason")
	expires, hasDate := r.date(entry)
	ticket, columns := "", []string{}
	if entry.Has("ticket") {
		ticket = r.text(entry, "ticket")
	}
	if entry.Has("columns") {
		columns = r.columns(entry)
	}
	if len(r.notes) > 0 || !hasKind || !hasDate {
		return Exclusion{}, false
	}
	return Exclusion{kind, values, rules, reason, expires, ticket, columns, r.path, r.where}, true
}

func (r *entryReader) keys(entry yamltext.Ordered) {
	allowed := strings.Join(append(slices.Clone(ExclusionRequired), ExclusionOptional...), ", ")
	for _, key := range entry.Keys() {
		if !slices.Contains(ExclusionRequired, key) && !slices.Contains(ExclusionOptional, key) {
			r.problem(r.keyAt(key), "unknown key "+key+": an exclusion has "+allowed)
		}
	}
	for _, key := range ExclusionRequired {
		if !entry.Has(key) {
			r.problem(r.where[""], "the exclusion has no "+key)
		} else {
			r.where[key] = r.at(key)
		}
	}
}

func (r *entryReader) kind(entry yamltext.Ordered) (string, bool) {
	held, has := entry.Get("kind")
	if !has {
		return "", false
	}
	kind, isString := held.(string)
	every := strings.Join(ExclusionKinds, ", ")
	switch {
	case !isString:
		r.problem(r.where["kind"], "kind is an entity mapping group, one of "+every)
	case slices.Contains(ExclusionKinds, kind):
		return kind, true
	default:
		nearest := " (one of " + every + ")"
		if close, found := util.Closest(kind, ExclusionKinds); found && close != "" {
			nearest = ": did you mean " + close + "?"
		}
		r.problem(r.where["kind"], kind+" is not an entity mapping group"+nearest)
	}
	return "", false
}

func (r *entryReader) text(entry yamltext.Ordered, key string) string {
	held, has := entry.Get(key)
	if !has {
		return ""
	}
	if !isText(held) {
		r.problem(r.at(key), key+" is text, and not empty")
		return ""
	}
	return held.(string)
}

func (r *entryReader) list(entry yamltext.Ordered, key string) []any {
	held, has := entry.Get(key)
	if !has {
		return nil
	}
	items, isList := held.([]any)
	if !isList || len(items) == 0 {
		r.problem(r.at(key), key+" is a list, and not empty")
		return nil
	}
	return items
}

func (r *entryReader) texts(entry yamltext.Ordered, key string) []string {
	found := []string{}
	for number, held := range r.list(entry, key) {
		place := r.at(key, number)
		r.where[fmt.Sprintf("%s.%d", key, number)] = place
		text, _ := held.(string)
		truth, isBoolean := yamlcheck.TerraformBoolean(r.plain[place])
		switch {
		case !isText(held):
			r.problem(place, "each of "+key+" is text, and not empty: quote a number")
		case strings.ContainsAny(text, "\n\r"):
			r.problem(place, "each of "+key+" is one line")
		case isBoolean:
			// The module, reading the file with yamldecode, is given true or false, and
			// refuses it: what is left out must be what was written.
			r.problem(place, fmt.Sprintf("%s is %t to Terraform's yamldecode, not text: quote it", text, truth))
		default:
			found = append(found, text)
		}
	}
	return found
}

func (r *entryReader) rules(entry yamltext.Ordered) []string {
	rules := r.texts(entry, "rules")
	if slices.Contains(rules, EveryRule) && len(rules) > 1 {
		r.problem(r.where["rules"], `"`+EveryRule+`" means every rule: write it alone`)
	}
	return rules
}

func (r *entryReader) date(entry yamltext.Ordered) (time.Time, bool) {
	held, has := entry.Get("expires")
	if !has {
		return time.Time{}, false
	}
	if text, isString := held.(string); isString {
		if day, isDate := dateOf(text); isDate {
			return day, true
		}
	}
	r.problem(r.where["expires"], "expires is a date, such as 2027-03-31, not "+pytext.Repr(held))
	return time.Time{}, false
}

// dateOf is the day text writes as four digits, two and two (2027-03-31), and whether
// there is such a day in the years 1 to 9999, as Python's date has them.
func dateOf(text string) (time.Time, bool) {
	if len(text) != len(dateLayout) {
		return time.Time{}, false
	}
	for index, char := range []byte(text) {
		if dash := index == 4 || index == 7; dash != (char == '-') || !dash && (char < '0' || char > '9') {
			return time.Time{}, false
		}
	}
	day, err := time.Parse(dateLayout, text)
	return day, err == nil && day.Year() >= 1
}

func (r *entryReader) columns(entry yamltext.Ordered) []string {
	columns := r.texts(entry, "columns")
	written, _ := valueOf(entry, "columns").([]any)
	// Numbered as written, so that each is placed at its own item, past any left out.
	for number, held := range written {
		column, isString := held.(string)
		if isString && slices.Contains(columns, column) && !isColumnName(column) {
			r.problem(r.where[fmt.Sprintf("columns.%d", number)], column+" is not a column name")
		}
	}
	return columns
}

// isColumnName reports whether text is a name Kusto takes with no quoting: letters,
// digits and _, not starting with a digit.
func isColumnName(text string) bool {
	if text == "" || !isNameStart(rune(text[0])) {
		return false
	}
	return strings.IndexFunc(text, func(char rune) bool { return !isNameChar(char) }) < 0
}

// Rules ----------------------------------------------------------------------------------

// RuleNames is the names an exclusion may give a rule: its id, as the Terraform module
// keys it (the rule's id field, or else its file name), and its file name.
func RuleNames(path string, spec yamltext.Ordered) []string {
	stem := pathlib.Stem(pathlib.Text(path))
	id := ""
	switch given := valueOf(spec, "id").(type) {
	case string:
		id = given
	default:
		if value.IsWhole(given) {
			id = pytext.Repr(value.Normal(given))
		}
	}
	if trimSpace(id) == "" || id == stem {
		return []string{stem}
	}
	return []string{id, stem}
}

// EntityColumns is the columns a rule maps, by kind: each ..._column of each of its entity
// mappings, in the order written.
func EntityColumns(spec yamltext.Ordered) map[string][]string {
	found := map[string][]string{}
	for _, kind := range mapping(valueOf(mapping(valueOf(spec, "alert")), "entity_mappings")) {
		items, _ := kind.Value.([]any)
		for _, item := range items {
			for _, pair := range mapping(item) {
				column, isString := pair.Value.(string)
				if strings.HasSuffix(pair.Key, "_column") && isString && trimSpace(column) != "" &&
					!slices.Contains(found[kind.Key], column) {
					found[kind.Key] = append(found[kind.Key], column)
				}
			}
		}
	}
	return found
}

// dayOf is the day when is in, by its own zone, at midnight UTC: what an exclusion's date
// is compared with. An exclusion's date is a day in UTC, so a caller gives a time in UTC.
func dayOf(when time.Time) time.Time {
	year, month, day := when.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// ActiveExclusions is the exclusions still in force on the day today is in: those whose
// date has not passed.
func ActiveExclusions(exclusions []Exclusion, today time.Time) []Exclusion {
	today = dayOf(today)
	active := []Exclusion{}
	for _, exclusion := range exclusions {
		if !exclusion.Expires.Before(today) {
			active = append(active, exclusion)
		}
	}
	return active
}

// AppliesTo reports whether the exclusion names the rule with names, or every rule.
func (e Exclusion) AppliesTo(names []string) bool {
	return slices.Contains(e.Rules, EveryRule) || slices.ContainsFunc(names, func(name string) bool {
		return slices.Contains(e.Rules, name)
	})
}

// Compared is the columns of a rule mapping columns that the exclusion compares its
// values with: those mapped for its kind, narrowed to those it names.
func (e Exclusion) Compared(columns map[string][]string) []string {
	compared := []string{}
	for _, column := range columns[e.Kind] {
		if len(e.Columns) == 0 || slices.Contains(e.Columns, column) {
			compared = append(compared, column)
		}
	}
	return compared
}

// ExclusionsWhere is the where leaving out what the exclusions in force on today say, for
// the rule with names mapping columns: each column once, in order of name, each with every
// value it is compared with, lowercased, in order; nothing when none apply.
func ExclusionsWhere(names []string, columns map[string][]string, exclusions []Exclusion, today time.Time) string {
	byColumn := map[string]map[string]bool{}
	for _, exclusion := range ActiveExclusions(exclusions, today) {
		if !exclusion.AppliesTo(names) {
			continue
		}
		for _, column := range exclusion.Compared(columns) {
			if byColumn[column] == nil {
				byColumn[column] = map[string]bool{}
			}
			for _, held := range exclusion.Values {
				byColumn[column][Lowered(held)] = true
			}
		}
	}
	tests := []string{}
	for _, column := range inOrder(byColumn) {
		tests = append(tests, leftOut(column, inOrder(byColumn[column])))
	}
	if len(tests) == 0 {
		return ""
	}
	return "| where " + strings.Join(tests, " and ")
}

func inOrder[held any](found map[string]held) []string {
	keys := make([]string, 0, len(found))
	for key := range found {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Lowered is value as Kusto's tolower writes it, which is what the appended line compares
// it with: each character lowered on its own, so a capital sigma is the same small sigma
// wherever it stands, and the dotted capital I (U+0130) kept. Checked against the Kusto
// emulator for every letter with a lowercase form: a letter newer than the engine's
// Unicode tables (those Unicode 16 and 17 added) is kept as it is, as the engine keeps it.
func Lowered(text string) string {
	return strings.Map(func(char rune) rune {
		if char == dottedCapitalI {
			return char
		}
		return lowerChar(char)
	}, text)
}

// leftOut is the test keeping a row whose column is none of values, in any case. tostring
// lets it compare a column of any type, and an empty one is kept.
func leftOut(column string, values []string) string {
	listed := make([]string, len(values))
	for index, held := range values {
		listed[index] = `@"` + strings.ReplaceAll(held, `"`, `""`) + `"`
	}
	return "tolower(tostring(" + column + ")) !in (" + strings.Join(listed, ", ") + ")"
}

// ApplyExclusions is query with line appended on a line of its own, as it is deployed: the
// query unchanged when there is no line.
func ApplyExclusions(query, line string) string {
	if line == "" {
		return query
	}
	return strings.TrimRight(query, trailingSpace) + "\n" + line
}

// Checking against the rules --------------------------------------------------------------

// RuleFile is a rule's file and what it holds.
type RuleFile struct {
	Path string
	Spec yamltext.Ordered
}

// knownRule is the names an exclusion may give a rule, and the columns it maps, by kind.
type knownRule struct {
	names   []string
	columns map[string][]string
}

// CheckExclusions is what is wrong with exclusions that could be read, given every rule
// they could name: an exclusion past its date, or near it; a rule named that there is not,
// or that maps nothing of the exclusion's kind; and a column named that no rule it applies
// to maps.
func CheckExclusions(loaded LoadedExclusions, rules []RuleFile, today time.Time) []FileNote {
	today = dayOf(today)
	known := make([]knownRule, len(rules))
	for index, rule := range rules {
		known[index] = knownRule{RuleNames(rule.Path, rule.Spec), EntityColumns(rule.Spec)}
	}
	found := []FileNote{}
	for _, exclusion := range loaded.Exclusions {
		notes := dated(exclusion, today)
		named := misnamed(exclusion, known)
		if len(named) == 0 {
			// A column is only worth checking against rules that are there and map the kind.
			named = unmapped(exclusion, known)
		}
		for _, note := range append(notes, named...) {
			found = append(found, FileNote{exclusion.Path, note})
		}
	}
	return found
}

// dated is what an exclusion's date says of it on today: past, or near.
func dated(exclusion Exclusion, today time.Time) []jsontext.Note {
	line, column := exclusion.At("expires")
	place, expires := Place{line, column}, exclusion.Expires.Format(dateLayout)
	left := daysBetween(today, exclusion.Expires)
	switch {
	case left < 0:
		return []jsontext.Note{exclusionNote(place, "error",
			"expired on "+expires+", so it is not applied: renew it with a new date and reason, or delete it")}
	case left == 0:
		return []jsontext.Note{exclusionNote(place, "warning", "expires today, on "+expires+": renew it, or let it lapse")}
	case left <= ExclusionWarnDays:
		return []jsontext.Note{exclusionNote(place, "warning",
			fmt.Sprintf("expires in %d day(s), on %s: renew it, or let it lapse", left, expires))}
	}
	return nil
}

// daysBetween is how many days after first second is, both at midnight UTC: counted from
// the calendar, since a span of four thousand years does not fit a time.Duration.
func daysBetween(first, second time.Time) int {
	return int((second.Unix() - first.Unix()) / 86400)
}

// misnamed is a rule the exclusion names that there is not, or that maps nothing it
// compares; for every rule, that none does.
func misnamed(exclusion Exclusion, known []knownRule) []jsontext.Note {
	compares := func(rule knownRule) bool { return len(exclusion.Compared(rule.columns)) > 0 }
	if slices.Contains(exclusion.Rules, EveryRule) {
		if slices.ContainsFunc(known, compares) {
			return nil
		}
		line, column := exclusion.At("rules")
		return []jsontext.Note{exclusionNote(Place{line, column}, "error", "no rule maps "+mappedBy(exclusion))}
	}
	every := []string{}
	for _, rule := range known {
		every = append(every, rule.names...)
	}
	found := []jsontext.Note{}
	for number, name := range exclusion.Rules {
		line, column := exclusion.At(fmt.Sprintf("rules.%d", number))
		// A name can be one rule's id and another's file name: it is applied to each, so it
		// is a problem only when none of them maps what it compares, as the module has it.
		named := slices.DeleteFunc(slices.Clone(known), func(rule knownRule) bool { return !slices.Contains(rule.names, name) })
		switch {
		case len(named) == 0:
			nearest := ""
			if close, near := util.Closest(name, every); near && close != "" {
				nearest = ": did you mean " + close + "?"
			}
			found = append(found, exclusionNote(Place{line, column}, "error",
				"no rule is named "+name+", by its id or its file name"+nearest))
		case !slices.ContainsFunc(named, compares):
			found = append(found, exclusionNote(Place{line, column}, "error",
				name+" does not map "+mappedBy(exclusion)+", so nothing would be left out"))
		}
	}
	return found
}

// unmapped is each column the exclusion names that no rule it applies to maps for its
// kind.
func unmapped(exclusion Exclusion, known []knownRule) []jsontext.Note {
	mapped := map[string]bool{}
	for _, rule := range known {
		if exclusion.AppliesTo(rule.names) {
			for _, column := range rule.columns[exclusion.Kind] {
				mapped[column] = true
			}
		}
	}
	found := []jsontext.Note{}
	for number, name := range exclusion.Columns {
		if !mapped[name] {
			line, column := exclusion.At(fmt.Sprintf("columns.%d", number))
			found = append(found, exclusionNote(Place{line, column}, "error",
				"no rule it applies to maps "+name+" as one of its "+exclusion.Kind))
		}
	}
	return found
}

// mappedBy is what a rule must map for the exclusion to apply to it.
func mappedBy(exclusion Exclusion) string {
	if len(exclusion.Columns) > 0 {
		return strings.Join(exclusion.Columns, " or ") + " as one of its " + exclusion.Kind
	}
	return "a column as one of its " + exclusion.Kind
}
