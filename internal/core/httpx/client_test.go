package httpx

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
)

type tokens struct {
	issued    []string
	refreshed int
}

func (t *tokens) source() *TokenSource {
	return &TokenSource{
		Token: func(context.Context) (string, error) {
			token := "token-" + string(rune('a'+len(t.issued)))
			t.issued = append(t.issued, token)
			return token, nil
		},
		Refresh: func() { t.refreshed++ },
	}
}

func client(t *testing.T, handler httpfake.Handler, opts Options) (*Client, *httpfake.Transport, *[]time.Duration) {
	t.Helper()
	httpClient, transport := httpfake.Client(handler)
	var slept []time.Duration
	opts.HTTPClient = httpClient
	opts.Sleep = func(d time.Duration) { slept = append(slept, d) }
	if opts.BaseURL == "" {
		opts.BaseURL = "https://graph.example.test"
	}
	if opts.Name == "" {
		opts.Name = "Graph"
	}
	built, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return built, transport, &slept
}

func TestGetSendsTheTokenAndReadsJSON(t *testing.T) {
	source := &tokens{}
	c, transport, _ := client(t, func(*http.Request) httpfake.Reply {
		return httpfake.JSON(map[string]any{"id": "1", "count": 3})
	}, Options{Token: source.source()})
	got, err := c.Get(context.Background(), "/v1.0/me", url.Values{"$select": {"id,displayName"}})
	if err != nil {
		t.Fatal(err)
	}
	if got["id"] != "1" || got["count"] != float64(3) {
		t.Fatalf("got %v", got)
	}
	seen := transport.Seen()[0]
	if seen.Header.Get("Authorization") != "Bearer token-a" || seen.Header.Get("User-Agent") == "" {
		t.Fatalf("headers %v", seen.Header)
	}
	if seen.URL.RawQuery != "%24select=id%2CdisplayName" {
		t.Fatalf("query %q", seen.URL.RawQuery)
	}
}

func TestA401IsRetriedOnceWithAFreshToken(t *testing.T) {
	source := &tokens{}
	calls := 0
	c, _, _ := client(t, func(*http.Request) httpfake.Reply {
		calls++
		return httpfake.GraphError(401, "InvalidAuthenticationToken", "expired")
	}, Options{Token: source.source()})
	_, err := c.Get(context.Background(), "/v1.0/me", nil)
	if calls != 2 || source.refreshed != 1 {
		t.Fatalf("calls %d, refreshed %d", calls, source.refreshed)
	}
	found := errs.As(err)
	if found == nil || found.Status != 401 || found.Code != "InvalidAuthenticationToken" {
		t.Fatalf("error %v", err)
	}
	if !strings.Contains(found.Hint, "audience") {
		t.Fatalf("hint %q", found.Hint)
	}
}

func TestThrottlingWaitsAsRetryAfterSays(t *testing.T) {
	calls := 0
	c, _, slept := client(t, func(*http.Request) httpfake.Reply {
		calls++
		if calls < 3 {
			return httpfake.Reply{Status: 429, Headers: map[string]string{"Retry-After": "7"}}
		}
		return httpfake.JSON(map[string]any{"ok": true})
	}, Options{})
	if _, err := c.Get(context.Background(), "/x", nil); err != nil {
		t.Fatal(err)
	}
	if len(*slept) != 2 || (*slept)[0] != 7*time.Second {
		t.Fatalf("slept %v", *slept)
	}
}

func TestServerErrorsBackOffThenGiveUp(t *testing.T) {
	c, transport, slept := client(t, func(*http.Request) httpfake.Reply {
		return httpfake.GraphError(503, "ServiceUnavailable", "busy")
	}, Options{MaxAttempts: 3})
	_, err := c.Get(context.Background(), "/x", nil)
	if len(transport.Seen()) != 3 || len(*slept) != 2 {
		t.Fatalf("attempts %d, waits %v", len(transport.Seen()), *slept)
	}
	if (*slept)[1] < 2*time.Second {
		t.Fatalf("no backoff: %v", *slept)
	}
	if !errs.Is(err, errs.API) || !strings.Contains(err.Error(), "HTTP 503 ServiceUnavailable: busy") {
		t.Fatalf("error %v", err)
	}
}

func TestConnectionErrorsAreRetried(t *testing.T) {
	calls := 0
	c, _, _ := client(t, func(*http.Request) httpfake.Reply {
		calls++
		if calls == 1 {
			return httpfake.Reply{Err: &netError{}}
		}
		return httpfake.JSON(map[string]any{})
	}, Options{})
	if _, err := c.Get(context.Background(), "/x", nil); err != nil || calls != 2 {
		t.Fatalf("calls %d, err %v", calls, err)
	}
}

func TestARequestSentOnceIsNotSentAgainAfterAnError(t *testing.T) {
	for _, status := range []int{408, 500, 502, 503, 504} {
		c, transport, slept := client(t, func(*http.Request) httpfake.Reply {
			return httpfake.GraphError(status, "Busy", "busy")
		}, Options{})
		_, err := c.Do(context.Background(), http.MethodPost, "/comments", Call{JSON: map[string]any{"comment": "x"}, Once: true})
		if found := errs.As(err); found == nil || found.Status != status {
			t.Fatalf("%d: error %v", status, err)
		}
		if len(transport.Seen()) != 1 || len(*slept) != 0 {
			t.Fatalf("%d: sent %d times, waits %v", status, len(transport.Seen()), *slept)
		}
	}
}

func TestARequestSentOnceIsNotSentAgainWithNoAnswer(t *testing.T) {
	c, transport, slept := client(t, func(*http.Request) httpfake.Reply {
		return httpfake.Reply{Err: &netError{}}
	}, Options{})
	_, err := c.Do(context.Background(), http.MethodPost, "/comments", Call{JSON: map[string]any{"comment": "x"}, Once: true})
	if !errs.Is(err, errs.API) || !strings.Contains(err.Error(), "Graph: POST /comments failed: ") {
		t.Fatalf("error %v", err)
	}
	if errs.HintOf(err) != "it was not sent again, in case it was taken: look before repeating it" {
		t.Fatalf("hint %q", errs.HintOf(err))
	}
	if len(transport.Seen()) != 1 || len(*slept) != 0 {
		t.Fatalf("sent %d times, waits %v", len(transport.Seen()), *slept)
	}
}

func TestARequestSentOnceIsSentAgainWhenItWasNotTaken(t *testing.T) {
	calls := 0
	c, transport, slept := client(t, func(*http.Request) httpfake.Reply {
		calls++
		if calls == 1 {
			reply := httpfake.GraphError(429, "TooManyRequests", "slow down")
			reply.Headers = map[string]string{"Retry-After": "2"}
			return reply
		}
		return httpfake.JSON(map[string]any{"ok": true})
	}, Options{})
	sent, err := c.Do(context.Background(), http.MethodPost, "/comments", Call{JSON: map[string]any{"comment": "x"}, Once: true})
	if err != nil || sent["ok"] != true {
		t.Fatalf("sent %v, error %v", sent, err)
	}
	if len(transport.Seen()) != 2 || len(*slept) != 1 || (*slept)[0] != 2*time.Second {
		t.Fatalf("sent %d times, waits %v", len(transport.Seen()), *slept)
	}
}

func TestARequestSentOnceStillGivesUpOn429s(t *testing.T) {
	c, transport, _ := client(t, func(*http.Request) httpfake.Reply {
		return httpfake.GraphError(429, "TooManyRequests", "slow down")
	}, Options{MaxAttempts: 3})
	_, err := c.Do(context.Background(), http.MethodPost, "/comments", Call{JSON: map[string]any{"comment": "x"}, Once: true})
	if found := errs.As(err); found == nil || found.Status != 429 {
		t.Fatalf("error %v", err)
	}
	if len(transport.Seen()) != 3 {
		t.Fatalf("sent %d times", len(transport.Seen()))
	}
}

func TestARequestSentOnceIsSentAgainWithANewTokenAfterA401(t *testing.T) {
	issued := &tokens{}
	calls := 0
	c, transport, _ := client(t, func(*http.Request) httpfake.Reply {
		calls++
		if calls == 1 {
			return httpfake.GraphError(401, "InvalidAuthenticationToken", "expired")
		}
		return httpfake.JSON(map[string]any{"ok": true})
	}, Options{Token: issued.source()})
	if _, err := c.Do(context.Background(), http.MethodPost, "/comments", Call{JSON: map[string]any{"comment": "x"}, Once: true}); err != nil {
		t.Fatal(err)
	}
	if len(transport.Seen()) != 2 || issued.refreshed != 1 {
		t.Fatalf("sent %d times, refreshed %d", len(transport.Seen()), issued.refreshed)
	}
}

type netError struct{}

func (*netError) Error() string   { return "connection reset by peer" }
func (*netError) Timeout() bool   { return true }
func (*netError) Temporary() bool { return true }

func TestAllFollowsNextLinksOnTheSameHostAlone(t *testing.T) {
	c, _, _ := client(t, func(request *http.Request) httpfake.Reply {
		if request.URL.Query().Get("page") == "2" {
			return httpfake.JSON(map[string]any{"value": []any{map[string]any{"n": 3.0}}})
		}
		return httpfake.JSON(map[string]any{
			"value":           []any{map[string]any{"n": 1.0}, map[string]any{"n": 2.0}, "skipped"},
			"@odata.nextLink": "https://graph.example.test:443/v1.0/items?page=2",
		})
	}, Options{})
	items, err := Collect(c.All(context.Background(), "/v1.0/items", nil, ""))
	if err != nil || len(items) != 3 || items[2]["n"] != 3.0 {
		t.Fatalf("items %v, err %v", items, err)
	}
	if _, err := c.URL("https://evil.example.test/steal", nil); !errs.Is(err, errs.API) {
		t.Fatalf("a next link elsewhere was followed: %v", err)
	}
}

func TestErrorBodiesOfEveryShapeAreRead(t *testing.T) {
	cases := []struct {
		name  string
		reply httpfake.Reply
		want  string
	}{
		{"graph", httpfake.GraphError(403, "Authorization_RequestDenied", "Insufficient privileges"),
			"Graph: HTTP 403 Authorization_RequestDenied: Insufficient privileges"},
		{"entra", httpfake.Status(400, map[string]any{"error": "invalid_grant",
			"error_description": "AADSTS70000: bad grant\r\nTrace ID: 1"}), "HTTP 400 invalid_grant: AADSTS70000: bad grant"},
		{"jira", httpfake.Status(400, map[string]any{"errorMessages": []any{"Unbounded JQL"}}), "HTTP 400: Unbounded JQL"},
		{"confluence", httpfake.Status(404, map[string]any{"errors": []any{map[string]any{"title": "Not Found", "detail": "no page"}}}),
			"HTTP 404: Not Found: no page"},
		{"servicenow", httpfake.Status(403, map[string]any{"error": map[string]any{"message": "Operation Failed", "detail": " aborted by Business Rule 'x' "}}),
			"HTTP 403: Operation Failed: aborted by Business Rule 'x'"},
		{"nested", httpfake.GraphError(400, "BadRequest", `{"ErrorCode":"Inner","Message":"{\"code\":\"Deeper\",\"message\":\"the reason\"}"}`),
			"HTTP 400 BadRequest: Inner: Deeper: the reason"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := client(t, func(*http.Request) httpfake.Reply { return tc.reply }, Options{MaxAttempts: 1})
			_, err := c.Get(context.Background(), "/x", nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// ServiceNow says why in error.detail, beside a message that is general.
func TestAServiceNowErrorsDetailIsAddedOnlyWhenItSaysMore(t *testing.T) {
	cases := []struct {
		name  string
		error map[string]any
		want  string
	}{
		{"both", map[string]any{"message": "Operation Failed", "detail": "a rule refused it"}, "Operation Failed: a rule refused it"},
		{"the same twice", map[string]any{"message": "Operation Failed", "detail": "Operation Failed"}, "Operation Failed"},
		{"an empty detail", map[string]any{"message": "Operation Failed", "detail": "  "}, "Operation Failed"},
		{"a null detail", map[string]any{"message": "Operation Failed", "detail": nil}, "Operation Failed"},
		{"no message", map[string]any{"detail": "a rule refused it"}, "Forbidden"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := client(t, func(*http.Request) httpfake.Reply {
				return httpfake.Status(403, map[string]any{"error": tc.error})
			}, Options{})
			_, err := c.Get(context.Background(), "/x", nil)
			if err == nil || err.Error() != "Graph: HTTP 403: "+tc.want {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestALongErrorIsCutByCharactersNotBytes(t *testing.T) {
	long := strings.Repeat("\u00e9", 500)
	c, _, _ := client(t, func(*http.Request) httpfake.Reply { return httpfake.GraphError(400, "Bad", long) }, Options{})
	_, err := c.Get(context.Background(), "/x", nil)
	if err == nil || !utf8.ValidString(err.Error()) || !strings.HasSuffix(err.Error(), "\u00e9...") {
		t.Fatal(err)
	}
	if text := strings.TrimPrefix(err.Error(), "Graph: HTTP 400 Bad: "); utf8.RuneCountInString(text) != 400 {
		t.Fatalf("%d characters: %s", utf8.RuneCountInString(text), text)
	}
}

func TestAtlassiansErrorBodiesAreRead(t *testing.T) {
	cases := []struct {
		name string
		body any
		want string
	}{
		{"jira", map[string]any{"errorMessages": []any{"Issue does not exist", "or is hidden"}}, "Issue does not exist; or is hidden"},
		{"confluence", map[string]any{"errors": []any{map[string]any{"status": 404, "title": "Not Found", "detail": "no such page"}}},
			"Not Found: no such page"},
		{"a field", map[string]any{"errors": map[string]any{"summary": "required"}}, "summary: required"},
		{"a field and nothing else", map[string]any{"errorMessages": []any{}, "errors": map[string]any{"assignee": "cannot be assigned", "odd": 7}},
			"assignee: cannot be assigned"},
		{"a message and a field", map[string]any{"errorMessages": []any{"No"}, "errors": map[string]any{"reason": "Reason is required."}},
			"No; reason: Reason is required."},
		{"nothing said", map[string]any{"errorMessages": []any{}, "errors": map[string]any{}}, "Not Found"},
		{"nothing readable", map[string]any{"errorMessages": []any{7}, "errors": []any{}}, "Not Found"},
		// A map has no order, and Jira's fields are said in the order it sent them.
		{"fields in the order sent", []byte(`{"errors": {"summary": "required", "assignee": "cannot be assigned", "summary": "is required"}}`),
			"summary: is required; assignee: cannot be assigned"},
		{"messages that are not a list", map[string]any{"errorMessages": "No", "errors": map[string]any{"summary": "required"}}, "summary: required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := client(t, func(*http.Request) httpfake.Reply { return httpfake.Status(404, tc.body) }, Options{})
			_, err := c.Get(context.Background(), "/x", nil)
			if err == nil || err.Error() != "Graph: HTTP 404: "+tc.want {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestABareJSONArrayIsReadAsAList(t *testing.T) {
	c, transport, _ := client(t, func(*http.Request) httpfake.Reply {
		return httpfake.JSON([]any{map[string]any{"accountId": "acc1"}, "odd"})
	}, Options{})
	found, err := c.GetList(context.Background(), "/people", url.Values{"query": {"ana b"}})
	if err != nil || len(found) != 2 || found[1] != "odd" {
		t.Fatalf("found %v, error %v", found, err)
	}
	if first, ok := found[0].(map[string]any); !ok || first["accountId"] != "acc1" {
		t.Fatalf("found %v", found)
	}
	seen := transport.Seen()[0]
	if seen.Method != http.MethodGet || !strings.HasSuffix(seen.URL.String(), "/people?query=ana%20b") {
		t.Fatalf("sent %s %s", seen.Method, seen.URL)
	}
}

func TestAListThatIsNotOneIsAnError(t *testing.T) {
	answering := func(reply httpfake.Reply) *Client {
		c, _, _ := client(t, func(*http.Request) httpfake.Reply { return reply }, Options{})
		return c
	}
	_, err := answering(httpfake.JSON(map[string]any{"values": []any{}})).GetList(context.Background(), "/people", nil)
	if !errs.Is(err, errs.API) || err.Error() != "Graph: GET /people did not return a JSON array" {
		t.Fatalf("error %v", err)
	}
	_, err = answering(httpfake.JSON(httpfake.Text{Content: "not json"})).GetList(context.Background(), "/people", nil)
	if found := errs.As(err); found == nil || found.Message != "Graph: GET /people did not return JSON" || found.Status != 200 {
		t.Fatalf("error %v", err)
	}
	_, err = answering(httpfake.Status(404, map[string]any{"errorMessages": []any{"No project"}})).GetList(context.Background(), "/people", nil)
	if found := errs.As(err); found == nil || found.Status != 404 || !strings.Contains(found.Message, "No project") {
		t.Fatalf("error %v", err)
	}
	if _, err := answering(httpfake.JSON([]any{})).GetList(context.Background(), "https://evil.example.test/people", nil); !errs.Is(err, errs.API) {
		t.Fatalf("a list was asked of another host: %v", err)
	}
}

func TestAKustoErrorGivesItsInnermostReason(t *testing.T) {
	cases := []struct {
		name  string
		inner map[string]any
		want  string
	}{
		// The Kusto emulator's shape: the outer errors only say the request was refused.
		{"semantic", map[string]any{"code": "SEM0100", "message": "'where' operator: Failed to resolve column 'y'",
			"@message": "Semantic error: SEM0100: 'where' operator: Failed to resolve column 'y'"},
			"Graph: HTTP 400 SEM0100: 'where' operator: Failed to resolve column 'y'"},
		{"syntax says where", map[string]any{"code": "SYN0002", "message": "Query operator expected.",
			"@message": "Syntax error: SYN0002: Query operator expected. [line:position=2:3]"},
			"Graph: HTTP 400 SYN0002: Query operator expected. (line 2, position 3)"},
		{"log analytics, nested twice", map[string]any{"code": "SemanticError", "message": "A semantic error occurred.",
			"innererror": map[string]any{"code": "SEM0100", "message": "Failed to resolve 'y'"}},
			"Graph: HTTP 400 SEM0100: Failed to resolve 'y'"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := map[string]any{"error": map[string]any{"code": "General_BadRequest",
				"message": "Request is invalid and cannot be executed.", "innererror": tc.inner}}
			c, _, _ := client(t, func(*http.Request) httpfake.Reply { return httpfake.Status(400, body) }, Options{MaxAttempts: 1})
			_, err := c.Get(context.Background(), "/x", nil)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestThePlaceAKustoErrorNamesIsReadBackFromItsMessage(t *testing.T) {
	for _, tc := range []struct {
		message, text  string
		line, position int
		ok             bool
	}{
		{"SYN0002: Query operator expected. (line 2, position 3)", "SYN0002: Query operator expected.", 2, 3, true},
		{"SEM0100: f(x) failed (line 10, position 41)", "SEM0100: f(x) failed", 10, 41, true},
		{"two\nlines (line 1, position 1)", "two\nlines", 1, 1, true},
		{"SEM0100: Failed to resolve 'FileNme'", "", 0, 0, false},
		{"SYN0002: (line 2, position 3) is not at the end", "", 0, 0, false},
		{"x (line 99999999999999999999, position 1)", "", 0, 0, false},
	} {
		text, line, position, ok := KustoPlace(tc.message)
		if text != tc.text || line != tc.line || position != tc.position || ok != tc.ok {
			t.Errorf("%q: %q %d %d %v", tc.message, text, line, position, ok)
		}
	}
	// A syntax error's place round trips through the message.
	code, message := kustoFields(map[string]any{"innererror": map[string]any{"code": "SYN0002",
		"message": "Query operator expected.", "@message": "Syntax error: [line:position=2:3]"}})
	if text, line, position, ok := KustoPlace(code + ": " + message); !ok || text != "SYN0002: Query operator expected." || line != 2 || position != 3 {
		t.Error(text, line, position)
	}
}

func TestHintsForKnownCodesAndSuspendedServices(t *testing.T) {
	c, _, _ := client(t, func(*http.Request) httpfake.Reply {
		return httpfake.GraphError(403, "TenantDisabled", "off")
	}, Options{MaxAttempts: 1, ErrorHints: map[string]string{"TenantDisabled": "needs a licence"}})
	_, err := c.Get(context.Background(), "/x", nil)
	if errs.HintOf(err) != "needs a licence" {
		t.Fatalf("hint %q", errs.HintOf(err))
	}
	c, _, _ = client(t, func(*http.Request) httpfake.Reply {
		return httpfake.GraphError(403, "Forbidden", "Account mode is Suspended")
	}, Options{MaxAttempts: 1})
	_, err = c.Get(context.Background(), "/x", nil)
	if !strings.Contains(errs.HintOf(err), "suspended") {
		t.Fatalf("hint %q", errs.HintOf(err))
	}
}

func TestAKeyVaultsFirewallIsNotTakenForAMissingPermission(t *testing.T) {
	// Key Vault gives the reason in a nested code alone, with no message beside it.
	for inner, hint := range map[string]string{
		"ForbiddenByFirewall": "firewall does not allow",
		"ForbiddenByRbac":     "lacks the permission",
	} {
		c, _, _ := client(t, func(*http.Request) httpfake.Reply {
			return httpfake.Status(403, map[string]any{"error": map[string]any{
				"code": "Forbidden", "message": "Refused.", "innererror": map[string]any{"code": inner},
			}})
		}, Options{MaxAttempts: 1})
		_, err := c.Get(context.Background(), "/secrets", nil)
		if !strings.Contains(errs.HintOf(err), hint) {
			t.Fatalf("%s: hint %q", inner, errs.HintOf(err))
		}
		if !strings.Contains(err.Error(), "HTTP 403 "+inner+": Refused.") {
			t.Fatalf("%s: said %v", inner, err)
		}
	}
}

func TestOnlyHTTPSBaseURLsOrLocalHTTPWithoutAToken(t *testing.T) {
	if _, err := New(Options{BaseURL: "http://graph.example.test"}); err == nil {
		t.Fatal("plain http accepted")
	}
	if _, err := New(Options{BaseURL: "http://169.254.169.254", AllowHTTP: true}); err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"http://localhost:8080", "http://LOCALHOST:8080", "http://Localhost", "http://127.0.0.1:8080", "http://[::1]:8080"} {
		if _, err := New(Options{BaseURL: address, AllowHTTP: true}); err != nil {
			t.Errorf("%s is this machine: %v", address, err)
		}
	}
	if _, err := New(Options{BaseURL: "http://localhost.example.org", AllowHTTP: true}); err == nil {
		t.Error("a host that only starts with localhost is not this machine")
	}
	if _, err := New(Options{BaseURL: "http://169.254.169.254", AllowHTTP: true, Token: &TokenSource{}}); err == nil {
		t.Fatal("a token would go over plain http")
	}
}

func TestRetryAfterReadsSecondsAndDates(t *testing.T) {
	now := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	if RetryAfter("30", now) != 30*time.Second || RetryAfter("", now) != -1 || RetryAfter("soon", now) != -1 {
		t.Fatal("seconds")
	}
	if got := RetryAfter("Sun, 27 Sep 2026 12:01:00 GMT", now); got != time.Minute {
		t.Fatalf("date: %v", got)
	}
}

func TestAnEmptySuccessIsAnEmptyObjectWhenAllowed(t *testing.T) {
	c, _, _ := client(t, func(*http.Request) httpfake.Reply { return httpfake.Reply{Status: 204} }, Options{})
	got, err := c.Do(context.Background(), http.MethodPatch, "/x", Call{JSON: map[string]any{"a": 1}, AllowEmpty: true})
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
	_, err = c.Get(context.Background(), "/x", nil)
	if !errs.Is(err, errs.API) || !errors.Is(err, err) {
		t.Fatalf("a missing body was accepted: %v", err)
	}
}

func TestContentIsSentAsItIsWithTheTypeTheCallerGives(t *testing.T) {
	c, transport, _ := client(t, func(*http.Request) httpfake.Reply { return httpfake.Status(201, map[string]any{"id": "new"}) }, Options{})
	zipped := "PK\x03\x04 not really a zip"
	call := Call{Headers: map[string]string{"Content-Type": "application/zip"}, Content: []byte(zipped), Once: true}
	sent, err := c.Do(context.Background(), http.MethodPost, "/v1.0/appCatalogs/teamsApps", call)
	if err != nil || sent["id"] != "new" {
		t.Fatalf("sent %v, %v", sent, err)
	}
	if seen := transport.Seen()[0]; seen.Body != zipped || seen.Header.Get("Content-Type") != "application/zip" {
		t.Errorf("body %q as %s", seen.Body, seen.Header.Get("Content-Type"))
	}
}

func TestACallMayTakeLongerThanTheClientsOwnLimit(t *testing.T) {
	var left time.Duration
	c, _, _ := client(t, func(request *http.Request) httpfake.Reply {
		deadline, _ := request.Context().Deadline()
		left = time.Until(deadline)
		return httpfake.JSON(map[string]any{})
	}, Options{Timeout: time.Minute})
	for limit, most := range map[time.Duration]time.Duration{0: time.Minute, time.Hour: time.Hour} {
		if _, err := c.Do(context.Background(), http.MethodPost, "/x", Call{Timeout: limit}); err != nil {
			t.Fatal(err)
		}
		if left > most || left < most-30*time.Second {
			t.Errorf("a call given %s has %s", limit, left)
		}
	}
}

func TestARequestWithTwoBodiesIsACallersMistake(t *testing.T) {
	c, transport, _ := client(t, func(*http.Request) httpfake.Reply { return httpfake.JSON(map[string]any{}) }, Options{})
	_, err := c.Do(context.Background(), http.MethodPost, "/x", Call{JSON: map[string]any{"a": 1}, Content: []byte("x")})
	if err == nil || !strings.Contains(err.Error(), "one body") || len(transport.Seen()) != 0 {
		t.Errorf("error %v, sent %d", err, len(transport.Seen()))
	}
}

func TestAnObjectIsReadExactlyWithItsKeysInOrder(t *testing.T) {
	replies := []httpfake.Reply{
		{Status: 200, Body: httpfake.Text{Content: `{"b": 9007199254740993, "a": 1.0}`}},
		{Status: 200, Body: httpfake.Text{Content: "<html>"}},
		{Status: 200, Body: httpfake.Text{Content: "[1]"}},
		{Status: 404, Body: map[string]any{}},
	}
	c, _, _ := client(t, func(*http.Request) httpfake.Reply {
		reply := replies[0]
		replies = replies[1:]
		return reply
	}, Options{})
	exact := func() (value.Object, error) {
		return c.Exact(context.Background(), http.MethodPost, "/x", Call{JSON: map[string]any{}})
	}
	if found, err := exact(); err != nil || jsontext.Dumps(found, 0) != `{"b": 9007199254740993, "a": 1.0}` {
		t.Errorf("read %v, %v", found, err)
	}
	for _, want := range []string{"Graph: POST /x did not return JSON", "Graph: POST /x did not return a JSON object", "HTTP 404"} {
		if _, err := exact(); !errs.Is(err, errs.API) || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v, want %q", err, want)
		}
	}
	if _, err := c.Exact(context.Background(), http.MethodPost, "https://elsewhere.example.test/x", Call{}); err == nil {
		t.Error("a token was sent elsewhere")
	}
}
