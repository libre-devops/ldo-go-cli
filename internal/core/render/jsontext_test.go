package render

import (
	"bytes"
	"testing"
)

func TestJSONACommandLaidOutIsWrittenAsItIsAndSortingItIsWarnedOf(t *testing.T) {
	var out, err bytes.Buffer
	console := &Console{Out: &out, Err: &err}
	console.EmitJSONText("[\n  1.0\n]")
	if out.String() != "[\n  1.0\n]\n" || err.Len() != 0 {
		t.Errorf("%q %q", out.String(), err.String())
	}
	console.Sort = []Order{{Column: "FILE"}}
	console.EmitJSONText("[]")
	if got := err.String(); got != "warning: --sort and --unique arrange table, CSV and TSV rows; for JSON use jq's sort_by\n" {
		t.Errorf("%q", got)
	}
}
