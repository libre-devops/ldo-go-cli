package yamltext_test

import (
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// The shared cases are read in a test package of their own: sharedcases reads its files
// with this package, so a test inside it cannot import them.
func TestSharedCasesAreWrittenAsThePythonWritesThem(t *testing.T) {
	for _, item := range sharedcases.Cases(t, "yaml-write") {
		t.Run(sharedcases.Name(item), func(t *testing.T) {
			data, err := yamltext.Decode([]byte(sharedcases.Text(item, "json")), true)
			if err != nil {
				t.Fatal(err)
			}
			want := sharedcases.Text(item, "yaml")
			if got := yamltext.Dumps(data, 2, nil); got != want {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}
