package detections

// Where in a rule's file a query error is.
//
// Kusto places a syntax error by its line and position in the query, and names what it
// could not resolve without placing it at all. A person fixing the rule needs the line and
// column in the YAML file, and for a misspelt name, the name meant. A query written as a
// literal block (query: |) keeps its lines as the file's, so its places map exactly; one
// written any other way is placed at its start, with the place in the query said beside
// it.

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/httpx"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// unresolved is how Kusto names what it could not resolve.
var unresolved = regexp.MustCompile(`named '([^']+)'`)

// QueryBlock is where a literal block is in its file: the line of its | and the block's
// indent, so that line N of the query is line Header + N, Indent characters in.
type QueryBlock struct {
	Header int
	Indent int
}

// QuerySource is where a rule's query was written: Line and Column of its value in the
// file Path, and for a literal block the file holds line for line, its Block; nil when it
// is not one.
type QuerySource struct {
	Path   string
	Line   int
	Column int
	Block  *QueryBlock
}

// Place is the file's line and column of position on line of query, both counted from 1;
// false when the query is not a literal block, or has no such line.
func (s QuerySource) Place(query string, line, position int) (fileLine, fileColumn int, ok bool) {
	if s.Block == nil || line < 1 || line > strings.Count(query, "\n")+1 {
		return 0, 0, false
	}
	return s.Block.Header + line, s.Block.Indent + position, true
}

// SourceOf is where query is in text, the file path holds, given where its value starts:
// with the block's place when the value is a literal block whose lines the file holds.
func SourceOf(path, text string, line, column int, query string) QuerySource {
	source := QuerySource{Path: path, Line: line, Column: column}
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "\n")
	if line < 1 || line > len(lines) || column < 1 {
		return source
	}
	if header := []rune(lines[line-1]); column > len(header) || header[column-1] != '|' {
		return source
	}
	for index, written := range strings.Split(query, "\n") {
		if trimSpace(written) != "" {
			source.Block = blockOf(lines, line, index+1, written)
			return source
		}
	}
	return source
}

// blockOf is header and the block's indent when the file's line header + number is the
// query's line written, indented; nil when the file does not hold it so.
func blockOf(lines []string, header, number int, written string) *QueryBlock {
	if header+number > len(lines) {
		return nil
	}
	held := lines[header+number-1]
	before, ends := strings.CutSuffix(held, written)
	if !ends || before == "" || trimSpace(before) != "" {
		return nil
	}
	return &QueryBlock{Header: header, Indent: len([]rune(before))}
}

// ExplainQuery is what the engine said of query, as "file:line:column: the query failed:
// ...": at the place the engine names, or for a name it could not resolve, where the query
// first writes it, with the table or column of known most likely meant.
func ExplainQuery(source QuerySource, query string, failure *errs.Error, known Tables) string {
	text := EngineReason(failure)
	meant := ""
	line, position, placed := 0, 0, false
	if said, saidLine, saidPosition, names := httpx.KustoPlace(text); names {
		text, line, position, placed = said, saidLine, saidPosition, true
	} else if found := unresolved.FindStringSubmatch(text); found != nil {
		name := found[1]
		line, position, placed = firstWritten(query, name)
		if guess, close := util.Closest(name, namesFor(query, known)); close && guess != "" && guess != name {
			meant = "; did you mean " + guess + "?"
		}
	}
	lineAt, columnAt := source.Line, source.Column
	if placed {
		if fileLine, fileColumn, exact := source.Place(query, line, position); exact {
			lineAt, columnAt = fileLine, fileColumn
		} else {
			text += fmt.Sprintf(" (line %d, position %d of the query)", line, position)
		}
	}
	return fmt.Sprintf("%s:%d:%d: the query failed: %s%s", source.Path, lineAt, columnAt, text, meant)
}

// ExplainAppended is what the engine said of appended, the line a rule's exclusions add to
// its query, when the query runs without it: placed at the query, since the line is in no
// file, and shown, since it is what must change (the query returns a column no longer,
// say).
func ExplainAppended(source QuerySource, appended string, failure *errs.Error) string {
	text := EngineReason(failure)
	if said, _, _, names := httpx.KustoPlace(text); names {
		text = said
	}
	return fmt.Sprintf("%s:%d:%d: the query runs, but not with the line its exclusions append, %s: %s",
		source.Path, source.Line, source.Column, appended, text)
}

// EngineReason is the engine's reason, without the name and status every one of them
// starts with.
func EngineReason(failure *errs.Error) string {
	// An error with no status has none to cut at; the Python looks for the word it writes
	// for none, which only a message that says so itself would hold.
	marker := "HTTP None "
	if failure.Status != 0 {
		marker = fmt.Sprintf("HTTP %d ", failure.Status)
	}
	if _, reason, cut := strings.Cut(failure.Message, marker); cut {
		return reason
	}
	return failure.Message
}

// firstWritten is where query first writes name as a whole word: its line and position,
// from 1, and false when it does not.
func firstWritten(query, name string) (line, position int, ok bool) {
	text, word := []rune(query), []rune(name)
	for start := 0; start+len(word) <= len(text); start++ {
		end := start + len(word)
		if !slices.Equal(text[start:end], word) {
			continue
		}
		if (start > 0 && isWordChar(text[start-1])) || (end < len(text) && isWordChar(text[end])) {
			continue
		}
		line, position = placeAt(text, start)
		return line, position, true
	}
	return 0, 0, false
}

// isWordChar reports whether char is part of a name, so that one beside a word makes it
// part of a longer one: a letter, a digit or _ in any script, as Python's \w has them, or
// a $.
func isWordChar(char rune) bool {
	return char == '_' || char == '$' || unicode.IsLetter(char) || unicode.IsNumber(char)
}

// namesFor is what a name in query could have meant: each table, and the columns of the
// tables it reads.
func namesFor(query string, known Tables) []string {
	candidates := known.Names()
	listed := setOf(candidates)
	for _, name := range Referenced(query, candidates) {
		table, _ := known.Get(name)
		for _, column := range table.Columns {
			if !listed[column.Name] {
				listed[column.Name] = true
				candidates = append(candidates, column.Name)
			}
		}
	}
	return candidates
}
