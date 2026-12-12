package sorting

import (
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

// The Python ldo names the column with repr(), so the words are the same in both.
func TestAColumnThereIsNotIsNamedAsPythonQuotesIt(t *testing.T) {
	headers := []string{"FILE", "", "VALUE"}
	for name, want := range map[string]string{
		"NOPE": "there is no 'NOPE' column",
		"it's": `there is no "it's" column`,
	} {
		_, err := ColumnIndex(headers, name)
		if !errs.Is(err, errs.Input) || err.Error() != want || errs.HintOf(err) != "columns: FILE, VALUE" {
			t.Errorf("%s: %v (hint %q), want %s", name, err, errs.HintOf(err), want)
		}
	}
}
