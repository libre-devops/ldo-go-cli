package detections

// Whether a custom detection rule's query may run continuously (NRT: frequency PT0S).
//
// Defender runs a continuous rule on each event as it arrives, in near real time, rather
// than querying on a schedule, so only a query that works on one event at a time may run
// so. Microsoft lists the limits in "Create and manage custom detection rules" (Queries you
// can run continuously): one table from its list, only the operators and functions of
// Azure Monitor's transformations ("Supported KQL features"), no joins, unions or
// externaldata, no comments, and each regular expression a quoted string. Where Microsoft's
// pages disagree (the custom detections page shows a summarize as fit to run continuously),
// this follows the list that page links to.
//
// The query is read with a tokeniser of its own (ReadTokens), so nothing here needs .NET.
// LibreDevOpsHelpers' twin, Test-LdoDetectionRule, reads it with Kusto.Language instead,
// and the cases in the shared detection-continuous.json hold the two, and the Python ldo,
// to the same problems, at the same places, in the same words.

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
)

// ContinuousFrequency is the frequency that runs a rule continuously. The Terraform module
// compares it in capitals.
const ContinuousFrequency = "PT0S"

// Microsoft's lists, as https://learn.microsoft.com/defender-xdr/custom-detection-rules and
// https://learn.microsoft.com/azure/azure-monitor/essentials/data-collection-transformations-structure
// give them in December 2026: Defender's tables, not Sentinel's.
var (
	// ContinuousTables are the tables a continuous rule can read.
	ContinuousTables = []string{
		"AlertEvidence", "CloudAppEvents", "DeviceEvents", "DeviceFileCertificateInfo", "DeviceFileEvents",
		"DeviceImageLoadEvents", "DeviceInfo", "DeviceLogonEvents", "DeviceNetworkEvents", "DeviceNetworkInfo",
		"DeviceProcessEvents", "DeviceRegistryEvents", "EmailAttachmentInfo", "EmailEvents",
		"EmailPostDeliveryEvents", "EmailUrlInfo", "IdentityDirectoryEvents", "IdentityLogonEvents",
		"IdentityQueryEvents", "UrlClickEvents",
	}
	// ContinuousOperators are the tabular operators a continuous rule may use, those that act
	// on one row: print and datatable are on Microsoft's list too, but each starts a query,
	// and a continuous rule starts with its table.
	ContinuousOperators = []string{"where", "extend", "project", "parse", "parse-kv", "project-away", "project-rename"}
	// ContinuousFunctions are the functions a continuous rule may call.
	ContinuousFunctions = []string{
		// Bitwise and conversion.
		"binary_and", "binary_or", "binary_not", "binary_shift_left", "binary_shift_right",
		"binary_xor", "tobool", "todatetime", "todouble", "toreal", "toguid", "tohex",
		"toint", "tolong", "tostring", "totimespan",
		// Dates and times.
		"ago", "datetime_add", "datetime_diff", "datetime_part", "dayofmonth", "dayofweek",
		"dayofyear", "endofday", "endofmonth", "endofweek", "endofyear", "getmonth",
		"monthofyear", "getyear", "hourofday", "make_datetime", "make_timespan", "now",
		"startofday", "startofmonth", "startofweek", "startofyear", "weekofyear",
		// Dynamic values and arrays, and addresses.
		"array_concat", "array_length", "bag_merge", "bag_remove_keys", "pack", "pack_all",
		"pack_array", "parse_json", "parse_xml", "zip", "ipv4_is_in_range", "ipv4_is_match",
		"ipv4_is_private", "parse_ipv4", "parse_ipv6",
		// Arithmetic and conditions. Microsoft lists iif, and its own example writes iff: the
		// two are one function.
		"abs", "bin", "floor", "ceiling", "exp", "exp10", "exp2", "isfinite", "isinf",
		"isnan", "log", "log10", "log2", "pow", "round", "sign", "case", "iif", "iff",
		"max_of", "min_of",
		// Strings and types; columnifexists is listed among the operators.
		"base64_encodestring", "base64_decodestring", "countof", "extract", "extract_all",
		"indexof", "isempty", "isnotempty", "replace", "split", "strcat", "strcat_delim",
		"strlen", "substring", "tolower", "toupper", "hash_sha256", "gettype", "isnotnull",
		"isnull", "columnifexists",
	}
	// ContinuousInstead is each of Kusto's operators that is not on the list, with what to
	// write instead.
	ContinuousInstead = map[string]string{
		"has_any":       "has ... or has ...",
		"has_all":       "has ... and has ...",
		"in~":           "=~ ... or =~ ..., or tolower(...) in (...)",
		"!in~":          "!~ ... and !~ ..., or tolower(...) !in (...)",
		"hasprefix":     "startswith",
		"!hasprefix":    "!startswith",
		"hasprefix_cs":  "startswith_cs",
		"!hasprefix_cs": "!startswith_cs",
		"hassuffix":     "endswith",
		"!hassuffix":    "!endswith",
		"hassuffix_cs":  "endswith_cs",
		"!hassuffix_cs": "!endswith_cs",
		"between":       ">= ... and <= ...",
		"!between":      "< ... or > ...",
	}
	// ContinuousEmailColumns are the two columns EmailEvents runs continuously without.
	ContinuousEmailColumns = []string{"LatestDeliveryLocation", "LatestDeliveryAction"}
)

var (
	continuousTables       = setOf(ContinuousTables)
	continuousOperators    = setOf(ContinuousOperators)
	continuousFunctions    = setOf(ContinuousFunctions)
	continuousEmailColumns = setOf(ContinuousEmailColumns)

	// notCalls are the words Kusto never reads as a function's name, even with ( after them:
	// its operators, literals (datetime(...), dynamic(...)), and the names of an operator's
	// parameters (kind=inner (...)), as Kusto.Language reads them; with and on as parse-kv
	// and mv-apply use them. toscalar and materialize are left out on purpose: each is named
	// as a function.
	notCalls = setOf([]string{
		"and", "or", "in", "!in", "in~", "!in~", "between",
		"!between", "has", "!has", "has_cs", "!has_cs", "has_any", "has_all", "hasprefix",
		"!hasprefix", "hasprefix_cs", "!hasprefix_cs", "hassuffix", "!hassuffix",
		"hassuffix_cs", "!hassuffix_cs", "contains", "!contains", "contains_cs",
		"!contains_cs", "containscs", "notcontains", "notcontainscs", "startswith",
		"!startswith", "startswith_cs", "!startswith_cs", "endswith", "!endswith",
		"endswith_cs", "!endswith_cs", "like", "likecs", "notlike", "notlikecs", "matches",
		"regex", "bool", "boolean", "byte", "char", "date", "datetime", "decimal", "double",
		"dynamic", "float", "guid", "int", "int8", "int16", "int32", "int64", "long", "real",
		"string", "time", "timespan", "typeof", "uint", "uint8", "uint16", "uint32",
		"uint64", "ulong", "uniqueid", "uuid", "datatable", "externaldata", "external_data",
		"as", "by", "of", "on", "to", "with", "kind", "flags", "withsource", "with_source",
		"bagexpansion", "isfuzzy", "with_itemindex", "with_match_id", "with_step_name",
		"asc", "desc", "first", "last", "print", "project", "where", "union", "search",
		"find", "invoke", "sample", "set",
	})
	// tabular are Kusto's tabular operators: one of these opening a bracketed sub-query, as
	// in mv-apply's on (summarize ...), is an operator, though no | comes before it.
	tabular = setOf([]string{
		"as", "assert-schema", "consume", "count", "distinct", "evaluate", "extend", "facet",
		"filter", "find", "fork", "getschema", "invoke", "join", "limit", "lookup",
		"macro-expand", "make-graph", "make-series", "mv-apply", "mv-expand", "order",
		"parse", "parse-kv", "parse-where", "partition", "print", "project", "project-away",
		"project-keep", "project-rename", "project-reorder", "range", "reduce", "render",
		"sample", "sample-distinct", "scan", "search", "serialize", "sort", "summarize",
		"take", "top", "top-hitters", "top-nested", "union", "where",
	})
	// arguments are what may follow an operator that opens a sub-query: (count) alone is a
	// column.
	arguments = setOf([]string{TokenWord, TokenNumber, TokenString})
	// otherStatements are statements a query may hold before its own, which Kusto does not
	// read as the query.
	otherStatements = setOf([]string{"set", "declare", "alias", "restrict"})
	// negated are the operators a ! is part of: !has, !in~, !startswith_cs.
	negated = setOf([]string{
		"in~", "in", "between", "contains", "contains_cs", "has", "has_cs", "hasprefix", "hasprefix_cs",
		"hassuffix", "hassuffix_cs", "startswith", "startswith_cs", "endswith", "endswith_cs",
	})
	// paired are the comparisons and other marks written with two characters.
	paired = setOf([]string{"==", "=~", "!=", "!~", "<=", ">=", "=>", ".."})
	opens  = map[string]string{"(": ")", "[": "]", "{": "}"}
)

func setOf(names []string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[name] = true
	}
	return set
}

// The kinds a Token has.
const (
	TokenWord    = "word"
	TokenString  = "string"
	TokenNumber  = "number"
	TokenComment = "comment"
	TokenOther   = "other"
	// tokenSpace is what lies between tokens, which ReadTokens leaves out.
	tokenSpace = "space"
)

// Token is one of a query's tokens: its kind (word, string, number, comment, other), its
// text, and where it starts, counted in characters (not bytes) from the query's start, as
// the Python ldo counts.
type Token struct {
	Kind  string
	Text  string
	Start int
}

// End is where the token ends: the character after its last.
func (t Token) End() int { return t.Start + utf8.RuneCountInString(t.Text) }

// found is a problem offset characters into the query.
type found struct {
	offset  int
	rule    string
	message string
}

// IsContinuous reports whether a rule's frequency runs it continuously, as the Terraform
// module decides.
func IsContinuous(frequency any) bool {
	text, isText := frequency.(string)
	return isText && strings.ToUpper(trimSpace(text)) == ContinuousFrequency
}

// ContinuousProblems is everything in query a continuous rule may not do, in order, each
// placed by its line and position in the query (both from 1).
func ContinuousProblems(query string) []jsontext.Note {
	text := []rune(query)
	tokens, comments := readTokens(text)
	statements := statementsOf(tokens)
	statement := queryStatement(statements)
	operators := operatorNames(tokens)
	table := ""
	if len(statement) > 0 {
		table = statement[0].Text
	}
	var problems []found
	problems = append(problems, statementProblems(statements, statement)...)
	problems = append(problems, operatorProblems(tokens, operators)...)
	problems = append(problems, callProblems(tokens, operators)...)
	problems = append(problems, keywordProblems(tokens)...)
	problems = append(problems, commentProblems(comments)...)
	problems = append(problems, regexProblems(tokens)...)
	problems = append(problems, columnProblems(tokens, table)...)
	sort.SliceStable(problems, func(a, b int) bool { return problems[a].offset < problems[b].offset })
	notes := make([]jsontext.Note, len(problems))
	for index, problem := range problems {
		line, position := placeAt(text, problem.offset)
		notes[index] = jsontext.Note{Line: line, Column: position, Severity: "error", Rule: problem.rule, Message: problem.message}
	}
	return notes
}

// placeAt is the line, and the position on it, of the character offset characters into
// text, both from 1.
func placeAt(text []rune, offset int) (line, position int) {
	offset = max(0, min(offset, len(text)))
	line, lineStart := 1, 0
	for index, char := range text[:offset] {
		if char == '\n' {
			line++
			lineStart = index + 1
		}
	}
	return line, offset - lineStart + 1
}

// Reading ------------------------------------------------------------------------------

// ReadTokens is the query's tokens, without spaces, and its comments apart: strings and
// comments are read first, so nothing inside one is taken for code.
//
// Strings come in every form Kusto has: ``` and ~~~ strings span lines, verbatim ones
// (@"...", h@'...') double their quotes, and the others escape with a backslash. A word is
// a name, a negated operator (!has), in~, or a hint's dotted name (hint.strategy).
func ReadTokens(query string) (tokens, comments []Token) {
	return readTokens([]rune(query))
}

func readTokens(text []rune) (tokens, comments []Token) {
	for start := 0; start < len(text); {
		kind, end := nextToken(text, start)
		token := Token{Kind: kind, Text: string(text[start:end]), Start: start}
		switch kind {
		case TokenComment:
			comments = append(comments, token)
		case tokenSpace:
		default:
			tokens = append(tokens, token)
		}
		start = end
	}
	return tokens, comments
}

// tokenReaders are the kinds a token may be, in the order they are tried: each gives where
// a token of its kind starting at start ends, or start when there is none there.
var tokenReaders = []struct {
	kind string
	end  func(text []rune, start int) int
}{
	{tokenSpace, spaceEnd},
	{TokenComment, commentEnd},
	{TokenString, stringEnd},
	{TokenNumber, numberEnd},
	{TokenWord, wordEnd},
}

// nextToken is the kind of the token starting at start, and where it ends. Anything no
// other kind reads is an "other" of one character, or of two for a comparison.
func nextToken(text []rune, start int) (kind string, end int) {
	for _, reader := range tokenReaders {
		if end := reader.end(text, start); end > start {
			return reader.kind, end
		}
	}
	if start+1 < len(text) && paired[string(text[start:start+2])] {
		return TokenOther, start + 2
	}
	return TokenOther, start + 1
}

func spaceEnd(text []rune, start int) int {
	end := start
	for end < len(text) && isSpace(text[end]) {
		end++
	}
	return end
}

// commentEnd is the end of the line, for a // at start.
func commentEnd(text []rune, start int) int {
	if !startsWith(text, start, "//") {
		return start
	}
	end := start + 2
	for end < len(text) && text[end] != '\n' {
		end++
	}
	return end
}

func stringEnd(text []rune, start int) int {
	for _, fence := range []string{"```", "~~~"} {
		if end := fencedEnd(text, start, fence); end > start {
			return end
		}
	}
	quote := start
	if text[quote] == 'h' || text[quote] == 'H' {
		quote++
	}
	if quote < len(text) && text[quote] == '@' {
		return max(start, verbatimEnd(text, quote+1, false))
	}
	return max(start, escapedEnd(text, quote))
}

// fencedEnd is where a string between two fences (``` or ~~~) ends: after the first fence
// that follows the opening one, on any line. start when there is no such string.
func fencedEnd(text []rune, start int, fence string) int {
	if !startsWith(text, start, fence) {
		return start
	}
	for end := start + len(fence); end < len(text); end++ {
		if startsWith(text, end, fence) {
			return end + len(fence)
		}
	}
	return start
}

// verbatimEnd is where a verbatim string whose opening quote is at quote ends, or -1 when
// there is none: a quote written twice is one inside the string, and a quote alone ends
// it. A string that runs out with no quote alone ends at its last doubled quote instead,
// the first of the two closing it, as the Python's pattern settles for. spanning says a
// line break may be inside it.
func verbatimEnd(text []rune, quote int, spanning bool) int {
	if quote >= len(text) || (text[quote] != '\'' && text[quote] != '"') {
		return -1
	}
	closing := -1
	for index := quote + 1; index < len(text); {
		switch {
		case text[index] == text[quote] && index+1 < len(text) && text[index+1] == text[quote]:
			closing = index + 1
			index += 2
		case text[index] == text[quote]:
			return index + 1
		case text[index] == '\n' && !spanning:
			return closing
		default:
			index++
		}
	}
	return closing
}

// escapedEnd is where a string whose opening quote is at quote ends, or -1 when there is
// none: a backslash takes the character after it, whatever it is, and the string ends at
// the first quote not taken so, on its own line.
func escapedEnd(text []rune, quote int) int {
	if quote >= len(text) || (text[quote] != '\'' && text[quote] != '"') {
		return -1
	}
	for index := quote + 1; index < len(text); {
		switch text[index] {
		case text[quote]:
			return index + 1
		case '\\':
			index += 2
		case '\n':
			return -1
		default:
			index++
		}
	}
	return -1
}

// numberEnd is where a number at start ends: a hexadecimal one (0x1F), or digits with a
// fraction and an exponent, and the letters after it (1d, 30m, 2.5h: Kusto's timespans).
func numberEnd(text []rune, start int) int {
	if !isDigit(text[start]) {
		return start
	}
	if text[start] == '0' && start+2 < len(text) && (text[start+1] == 'x' || text[start+1] == 'X') && isHex(text[start+2]) {
		return runEnd(text, start+3, isHex)
	}
	end := runEnd(text, start, isDigit)
	if end+1 < len(text) && text[end] == '.' && isDigit(text[end+1]) {
		end = runEnd(text, end+2, isDigit)
	}
	if end < len(text) && (text[end] == 'e' || text[end] == 'E') {
		digits := end + 1
		if digits < len(text) && (text[digits] == '-' || text[digits] == '+') {
			digits++
		}
		if digits < len(text) && isDigit(text[digits]) {
			end = runEnd(text, digits, isDigit)
		}
	}
	return runEnd(text, end, isLetter)
}

// wordEnd is where a word at start ends: a negated operator (!has), in~, a hint's dotted
// name (hint.strategy), or a name, which may start with a $ ($left).
func wordEnd(text []rune, start int) int {
	switch {
	case text[start] == '!':
		// The ! is part of the word only when the whole of what follows is an operator:
		// !inside is a ! and a name.
		end := runEnd(text, start+1, func(char rune) bool { return isNameChar(char) || char == '~' })
		if negated[string(text[start+1:end])] {
			return end
		}
		return start
	case startsWith(text, start, "in~"):
		return start + 3
	case startsWith(text, start, "hint.") && start+5 < len(text) && isNameStart(text[start+5]):
		return runEnd(text, start+6, isNameChar)
	case isNameStart(text[start]) || text[start] == '$':
		return runEnd(text, start+1, isNameChar)
	}
	return start
}

// runEnd is where the run of characters that are is, starting at start, ends.
func runEnd(text []rune, start int, is func(rune) bool) int {
	end := start
	for end < len(text) && is(text[end]) {
		end++
	}
	return end
}

// startsWith reports whether text holds the ASCII word at start.
func startsWith(text []rune, start int, word string) bool {
	if start+len(word) > len(text) {
		return false
	}
	for index := range len(word) {
		if text[start+index] != rune(word[index]) {
			return false
		}
	}
	return true
}

func isDigit(char rune) bool { return char >= '0' && char <= '9' }

func isLetter(char rune) bool { return (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z') }

func isHex(char rune) bool {
	return isDigit(char) || (char >= 'A' && char <= 'F') || (char >= 'a' && char <= 'f')
}

func isNameStart(char rune) bool { return isLetter(char) || char == '_' }

func isNameChar(char rune) bool { return isNameStart(char) || isDigit(char) }

// isSpace reports whether char is white space as Python's str.isspace and its \s have it:
// more than Go's unicode.IsSpace, which leaves out the four separators before the space.
func isSpace(char rune) bool {
	switch {
	case char >= '\t' && char <= '\r', char >= 0x1c && char <= ' ', char == 0x85, char == 0xa0:
		return true
	case char == 0x1680, char >= 0x2000 && char <= 0x200a, char == 0x2028, char == 0x2029:
		return true
	case char == 0x202f, char == 0x205f, char == 0x3000:
		return true
	}
	return false
}

// trimSpace is text without the white space at its ends, as Python's str.strip leaves it.
func trimSpace(text string) string { return strings.TrimFunc(text, isSpace) }

// statementsOf is the tokens of each statement: the query split at each ; outside brackets.
func statementsOf(tokens []Token) [][]Token {
	var statements [][]Token
	var statement []Token
	var closing []string
	for _, token := range tokens {
		if closes, opening := opens[token.Text]; opening {
			closing = append(closing, closes)
		} else if len(closing) > 0 && token.Text == closing[len(closing)-1] {
			closing = closing[:len(closing)-1]
		}
		if token.Text != ";" || len(closing) > 0 {
			statement = append(statement, token)
			continue
		}
		if len(statement) > 0 {
			statements = append(statements, statement)
		}
		statement = nil
	}
	if len(statement) > 0 {
		statements = append(statements, statement)
	}
	return statements
}

// queryStatement is the statement that is the query: the first that is not a let, set or
// other.
func queryStatement(statements [][]Token) []Token {
	for _, statement := range statements {
		if first := statement[0].Text; first != "let" && !otherStatements[first] {
			return statement
		}
	}
	return nil
}

// operatorNames is each operator, by the index of its first token: its name, with a dashed
// name's parts (project-away) joined. An operator comes after a |, or opens a bracketed
// sub-query.
func operatorNames(tokens []Token) map[int]string {
	operators := map[int]string{}
	for index := 0; index+1 < len(tokens); index++ {
		before := tokens[index].Text
		if tokens[index+1].Kind != TokenWord || (before != "|" && before != "(") {
			continue
		}
		name, last := dashed(tokens, index+1)
		if before == "|" || opensQuery(tokens, name, last) {
			operators[index+1] = name
		}
	}
	return operators
}

func opensQuery(tokens []Token, name string, last int) bool {
	return tabular[name] && last+1 < len(tokens) && arguments[tokens[last+1].Kind]
}

// dashed is the name starting at index, with its dashed parts, and the index of its last.
func dashed(tokens []Token, index int) (name string, last int) {
	name = tokens[index].Text
	end := tokens[index].End()
	for index+2 < len(tokens) {
		dash, part := tokens[index+1], tokens[index+2]
		if dash.Text != "-" || dash.Start != end || part.Start != dash.End() || part.Kind != TokenWord {
			break
		}
		name += "-" + part.Text
		end = part.End()
		index += 2
	}
	return name, index
}

// Checking -----------------------------------------------------------------------------

// statementProblems is a let before the query, and a query that does not start with a
// table on the list: the Terraform module, too, reads the table from the text before the
// first |.
func statementProblems(statements [][]Token, statement []Token) []found {
	var problems []found
	for _, each := range statements {
		if first := each[0]; first.Text == "let" {
			problems = append(problems, found{first.Start, "continuous-let",
				"let: a continuous rule starts with its one table, so write the value into the query instead"})
		}
	}
	if len(statement) > 0 && !continuousTables[statement[0].Text] {
		first := statement[0]
		problems = append(problems, found{first.Start, "continuous-table",
			first.Text + " is not one of the tables a continuous rule can read: put the rule on a schedule " +
				"(frequency: PT1H) instead"})
	}
	return problems
}

func operatorProblems(tokens []Token, operators map[int]string) []found {
	allowed := strings.Join(ContinuousOperators, ", ")
	var problems []found
	for index := range tokens {
		name, isOperator := operators[index]
		if !isOperator || continuousOperators[name] {
			continue
		}
		problems = append(problems, found{tokens[index].Start, "continuous-operator",
			name + " is not one of the operators a continuous rule may use: " + allowed})
	}
	return problems
}

func callProblems(tokens []Token, operators map[int]string) []found {
	var problems []found
	for index := 0; index+1 < len(tokens); index++ {
		token := tokens[index]
		if _, isOperator := operators[index]; !isCall(tokens, index) || isOperator || continuousFunctions[token.Text] {
			continue
		}
		problems = append(problems, found{token.Start, "continuous-function",
			token.Text + "() is not one of the functions a continuous rule may use"})
	}
	return problems
}

// isCall reports whether the word at index names a function it calls: a ( follows, and it
// is not one of Kusto's words, nor the value of an operator's parameter (kind=inner (...)).
func isCall(tokens []Token, index int) bool {
	token := tokens[index]
	if token.Kind != TokenWord || tokens[index+1].Text != "(" || notCalls[token.Text] {
		return false
	}
	named := index >= 2 && tokens[index-1].Text == "="
	return !(named && isParameter(tokens[index-2].Text))
}

func isParameter(name string) bool {
	return notCalls[name] || strings.HasPrefix(name, "hint.")
}

func keywordProblems(tokens []Token) []found {
	var problems []found
	for _, token := range tokens {
		instead, listed := ContinuousInstead[token.Text]
		if token.Kind != TokenWord || !listed {
			continue
		}
		problems = append(problems, found{token.Start, "continuous-operator",
			token.Text + " is not one of the operators a continuous rule may use: write " + instead + " instead"})
	}
	return problems
}

func commentProblems(comments []Token) []found {
	var problems []found
	for _, comment := range comments {
		problems = append(problems, found{comment.Start, "continuous-comment",
			"a continuous rule may hold no comments: say it in the rule's description instead"})
	}
	return problems
}

// regexProblems is a regular expression that is not a quoted string written after matches
// regex. With nothing after it, the query does not parse, which the KQL syntax check
// reports.
func regexProblems(tokens []Token) []found {
	var problems []found
	for index := 0; index+2 < len(tokens); index++ {
		if tokens[index].Text != "matches" || tokens[index+1].Text != "regex" {
			continue
		}
		pattern := tokens[index+2]
		switch {
		case pattern.Kind != TokenString:
			problems = append(problems, found{pattern.Start, "continuous-regex",
				"a continuous rule's regular expression is written in the query, as a quoted string"})
		case isVerbatim(pattern.Text):
			problems = append(problems, found{pattern.Start, "continuous-regex",
				`write the regular expression quoted, each backslash doubled ("\\d" for \d), ` +
					`not verbatim (@"..."), as Microsoft asks of a continuous rule`})
		}
	}
	return problems
}

// isVerbatim reports whether a string's text is a verbatim one's: @"...", or h@"...".
func isVerbatim(text string) bool {
	if strings.HasPrefix(text, "h") || strings.HasPrefix(text, "H") {
		text = text[1:]
	}
	return strings.HasPrefix(text, "@")
}

func columnProblems(tokens []Token, table string) []found {
	if table != "EmailEvents" {
		return nil
	}
	var problems []found
	for _, token := range tokens {
		if token.Kind == TokenWord && continuousEmailColumns[token.Text] {
			problems = append(problems, found{token.Start, "continuous-column",
				"a continuous rule cannot read EmailEvents' " + token.Text})
		}
	}
	return problems
}
