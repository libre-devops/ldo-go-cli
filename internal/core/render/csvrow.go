package render

import "strings"

// writeCSVRow writes one row of CSV as Python's csv module writes it, which is how the
// Python ldo's CSV comes out: a value is quoted only when it holds a comma, a double quote
// or a line break, a quote inside it is doubled, and everything else is written as it is.
// So a value that starts with a space is not quoted, and a line break inside a value is
// kept as it came (\r\n stays \r\n), neither of which encoding/csv does.
func writeCSVRow(out *strings.Builder, values []string) {
	// One empty value alone is quoted, so the row is not an empty line.
	if len(values) == 1 && values[0] == "" {
		out.WriteString("\"\"\n")
		return
	}
	for index, value := range values {
		if index > 0 {
			out.WriteByte(',')
		}
		if !strings.ContainsAny(value, ",\"\r\n") {
			out.WriteString(value)
			continue
		}
		out.WriteByte('"')
		out.WriteString(strings.ReplaceAll(value, `"`, `""`))
		out.WriteByte('"')
	}
	out.WriteByte('\n')
}
