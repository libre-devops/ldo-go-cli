package render

import "testing"

// Each row is what Python 3.13's csv.writer(lineterminator="\n") writes for the same
// values, which is what the Python ldo's -o csv is.
func TestCSVQuotesOnlyWhatPythonsWriterQuotes(t *testing.T) {
	cases := []struct {
		values []string
		want   string
	}{
		{[]string{" lead", "trail ", "\tlead", " nbsp"}, " lead,trail ,\tlead, nbsp\n"},
		{[]string{"x,y", `q"q`, "'s", "#x", `\.`}, "\"x,y\",\"q\"\"q\",'s,#x,\\.\n"},
		{[]string{"a\rb", "a\nb", "a\r\nb"}, "\"a\rb\",\"a\nb\",\"a\r\nb\"\n"},
		{[]string{"", ""}, ",\n"},
		{[]string{""}, "\"\"\n"},
		{[]string{"a"}, "a\n"},
		{nil, "\n"},
	}
	for _, c := range cases {
		row := make([]Cell, len(c.values))
		for index, value := range c.values {
			row[index] = Plain(value)
		}
		if got := CSVText([]string{"H"}, [][]Cell{row}); got != "H\n"+c.want {
			t.Errorf("%q: got %q, want %q", c.values, got, "H\n"+c.want)
		}
	}
}
