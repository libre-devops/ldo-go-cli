package planner

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/tokenfake"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
)

func TestKeyedFindsTheFirstTaskForEachKey(t *testing.T) {
	tasks := []Task{{ID: "a", Title: "MC1: first"}, {ID: "b", Title: " mc1: again"}, {ID: "c", Title: "nothing"}, {ID: "d", Title: "MC2 x"}}
	found := Keyed(tasks, regexp.MustCompile(`(?i)^MC[0-9]+`))
	if len(found) != 2 || found["MC1"].ID != "a" || found["MC2"].ID != "d" {
		t.Errorf("%v", found)
	}
}

func TestPlansByNameAndTheirMistakes(t *testing.T) {
	httpClient, _ := httpfake.Client(httpfake.Routes(httpfake.Route{Match: "GET /v1.0/me/planner/plans", Reply: httpfake.JSON(map[string]any{"value": []any{
		map[string]any{"id": "p1", "title": "Ops"}, map[string]any{"id": "p2", "title": "ops"}}})}))
	client, _ := New(microsoft.API{Tokens: &tokenfake.Provider{}, TenantID: "t", Cloud: microsoft.Public, HTTPClient: httpClient})
	if _, err := client.Plan(context.Background(), "OPS"); !errs.Is(err, errs.Ambiguous) {
		t.Errorf("%v", err)
	}
	if plan, err := client.Plan(context.Background(), "p2"); err != nil || plan.Title != "ops" {
		t.Errorf("%+v %v", plan, err)
	}
	for _, id := range []string{"short", "has spaces in it here", strings.Repeat("x", 70)} {
		if _, err := client.Tasks(context.Background(), id); !errs.Is(err, errs.Input) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if _, err := client.CreateTask(context.Background(), "p", "b", " ", ""); !errs.Is(err, errs.Input) {
		t.Errorf("%v", err)
	}
	if cut(strings.Repeat("é", 300)) != strings.Repeat("é", TitleLimit) {
		t.Error("a title is cut by characters")
	}
}

func TestATaskIsRaisedOnceWhateverTheAnswer(t *testing.T) {
	httpClient, transport := httpfake.Client(func(*http.Request) httpfake.Reply {
		return httpfake.GraphError(503, "ServiceUnavailable", "busy")
	})
	client, _ := New(microsoft.API{Tokens: &tokenfake.Provider{}, TenantID: "t", Cloud: microsoft.Public, HTTPClient: httpClient})
	_, err := client.CreateTask(context.Background(), "plan0000000000000000000001", "bucket00000000000000000001", "Patch the hosts", "")
	if found := errs.As(err); found == nil || found.Status != 503 {
		t.Fatalf("error %v", err)
	}
	// A task made twice is two tasks: a 503 may mean it was made.
	if len(transport.Seen()) != 1 {
		t.Fatalf("sent %d times", len(transport.Seen()))
	}
}
