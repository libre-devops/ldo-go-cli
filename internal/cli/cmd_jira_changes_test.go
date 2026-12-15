package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/atlassian/jira"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/atlassianfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
)

// jiraSite is a harness whose HTTP goes to a fake site, with its profile in the
// environment, and the site, to see what it was asked to change.
func jiraSite(t *testing.T) (*harness, *atlassianfake.Fake) {
	t.Helper()
	site := atlassianfake.New()
	h := newHarness(t, site.Handler)
	for key, value := range atlassianfake.Env {
		h.env[key] = value
	}
	return h, site
}

// issueRows are the rows of a command's CSV: what it would change, or did.
func issueRows(out string) [][]string {
	rows := [][]string{}
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n")[1:] {
		rows = append(rows, strings.Split(line, ","))
	}
	return rows
}

// issueResults is the result each row ends with.
func issueResults(out string) []string {
	found := []string{}
	for _, row := range issueRows(out) {
		found = append(found, row[len(row)-1])
	}
	return found
}

// siteSent is each change the site was asked for, as one line.
func siteSent(site *atlassianfake.Fake) []string {
	found := []string{}
	for _, change := range site.Sent {
		found = append(found, change.String())
	}
	return found
}

// sitePaths is where each change the site was asked for went.
func sitePaths(site *atlassianfake.Fake) []string {
	found := []string{}
	for _, change := range site.Sent {
		found = append(found, change.Path)
	}
	return found
}

func siteChange(method, path string, body any) string {
	return atlassianfake.Change{Method: method, Path: path, Body: body}.String()
}

// alike fails the test unless got is want.
func alike[T any](t *testing.T, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
}

// unasked fails the test unless nothing at all was asked of the site.
func unasked(t *testing.T, h *harness) {
	t.Helper()
	if asked := h.transport.Paths(); len(asked) != 0 {
		t.Fatalf("the site was asked for %v", asked)
	}
}

func TestJiraWithoutWriteAssignOnlySaysWhatItWouldChange(t *testing.T) {
	h, site := jiraSite(t)
	stderr := h.fails(3, "jira", "assign", "OPS-1", "ops-2", "--to", "ana", "-o", "csv")
	out := h.out.String()
	if header := strings.Split(out, "\n")[0]; header != "KEY,SUMMARY,CHANGE,FROM,TO,RESULT" {
		t.Fatalf("header %q", header)
	}
	alike(t, issueRows(out), [][]string{
		{"OPS-1", "Patch web01", "-", "-", "-", "as asked already"},
		{"OPS-2", "Rotate keys", "assignee", "-", "Ana", "to change"},
	})
	alike(t, siteSent(site), []string{})
	contains(t, stderr, "1 issue(s) to change, 1 as asked already (--write makes the changes)")
}

func TestJiraWriteMakesTheChangesAndASecondRunMakesNone(t *testing.T) {
	h, site := jiraSite(t)
	args := []string{"jira", "assign", "OPS-1,OPS-2", "--to", "ana@corp.example", "--write", "-o", "csv"}
	alike(t, issueResults(h.ok(args...)), []string{"as asked already", "changed"})
	alike(t, siteSent(site), []string{siteChange("PUT", "/issue/OPS-2/assignee", map[string]any{"accountId": "acc1"})})
	contains(t, h.err.String(), "changed 1 issue(s); 1 as asked already")
	alike(t, issueResults(h.ok(args...)), []string{"as asked already", "as asked already"})
	if len(site.Sent) != 1 {
		t.Fatalf("sent %v", siteSent(site))
	}
	contains(t, h.err.String(), "changed 0 issue(s); 2 as asked already")
}

func TestJiraEveryCommandOnlySaysWhatItWouldChangeUntilGivenWrite(t *testing.T) {
	cases := []struct {
		name    string
		command []string
	}{
		{"assign", []string{"assign", "--to", "ben@corp.example"}},
		{"assign to me", []string{"assign", "--me"}},
		{"assign to nobody", []string{"assign", "--nobody"}},
		{"transition", []string{"transition", "--to", "in progress"}},
		{"label", []string{"label", "--add", "vip", "--remove", "linux"}},
		{"comment", []string{"comment", "--message", "Patched tonight"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, site := jiraSite(t)
			if slices.Contains(tc.command, "--me") {
				// OPS-3 is Ana's, and Ana is who the token is for: free it, to be given to her.
				site.Issues[2]["fields"].(atlassianfake.Object)["assignee"] = nil
			}
			args := append(append([]string{"jira"}, tc.command...), "OPS-3", "-o", "csv")
			stderr := h.fails(3, args...)
			alike(t, issueResults(h.out.String()), []string{"to change"})
			contains(t, stderr, "(--write makes the changes)")
			alike(t, siteSent(site), []string{})
			written := append(slices.Clone(args), "--write")
			alike(t, issueResults(h.ok(written...)), []string{"changed"})
			if len(site.Sent) != 1 {
				t.Fatalf("sent %v", siteSent(site))
			}
			alike(t, issueResults(h.ok(written...)), []string{"as asked already"})
			if len(site.Sent) != 1 {
				t.Fatalf("sent %v", siteSent(site))
			}
		})
	}
}

func TestAssignFindsThePersonAmongThoseTheProjectCanGiveIssuesTo(t *testing.T) {
	h, site := jiraSite(t)
	out := h.ok("jira", "assign", "OPS-1", "--to", "bea", "--write", "-o", "csv")
	alike(t, issueRows(out), [][]string{{"OPS-1", "Patch web01", "assignee", "Ana", "Bea Black", "changed"}})
	alike(t, siteSent(site), []string{siteChange("PUT", "/issue/OPS-1/assignee", map[string]any{"accountId": "acc3"})})
	// More than one it could be is an Ambiguous error, and nobody a NotFound one: each
	// ends the run with 1 and its own words.
	several := h.fails(1, "jira", "assign", "OPS-1", "--to", "be", "--write")
	alike(t, several, "error: 2 people who can be given issues in OPS match 'be'\n"+
		"hint: give more of the name, or the email: Ben Brown, Bea Black\n")
	gone := h.fails(1, "jira", "assign", "OPS-1", "--to", "cal", "--write")
	alike(t, gone, "error: nobody who can be given issues in OPS matches 'cal'\n"+
		"hint: give the start of their name, or their email, as Jira shows it\n")
	if len(site.Sent) != 1 {
		t.Fatalf("sent %v", siteSent(site))
	}
}

func TestAssignToMeAndToNobody(t *testing.T) {
	h, site := jiraSite(t)
	mine := h.ok("jira", "assign", "OPS-2", "--me", "--write", "-o", "csv")
	alike(t, issueRows(mine), [][]string{{"OPS-2", "Rotate keys", "assignee", "-", "Ana", "changed"}})
	nobodys := h.ok("jira", "assign", "OPS-2", "--nobody", "--write", "-o", "csv")
	alike(t, issueRows(nobodys), [][]string{{"OPS-2", "Rotate keys", "assignee", "Ana", "-", "changed"}})
	alike(t, siteSent(site), []string{
		siteChange("PUT", "/issue/OPS-2/assignee", map[string]any{"accountId": "acc1"}),
		siteChange("PUT", "/issue/OPS-2/assignee", map[string]any{"accountId": nil}),
	})
}

func TestAssignTakesExactlyOnePerson(t *testing.T) {
	cases := map[string][]string{
		"none": {}, "a name and me": {"--to", "ana", "--me"}, "me and nobody": {"--me", "--nobody"},
		"a name and nobody": {"--to", "ana", "--nobody"}, "all three": {"--to", "ana", "--me", "--nobody"},
	}
	for name, options := range cases {
		t.Run(name, func(t *testing.T) {
			h, _ := jiraSite(t)
			stderr := h.fails(2, append([]string{"jira", "assign", "OPS-1"}, options...)...)
			contains(t, usageError(stderr), "give one of --to, --me or --nobody")
			unasked(t, h)
		})
	}
}

func TestJiraAssignToAnEmptyNameIsNotAssigningToNobody(t *testing.T) {
	// The last is white space to the Python ldo and not to Go: a name that the plan would
	// trim to nothing is refused here, whichever it is.
	for _, blank := range []string{" ", "", "\t\n", "\x1f"} {
		h, _ := jiraSite(t)
		stderr := h.fails(2, "jira", "assign", "OPS-1", "--to", blank, "--write")
		contains(t, usageError(stderr), "invalid value for --to: name the person, or use --nobody")
		unasked(t, h)
	}
}

func TestTransitionMovesIssuesAndLeavesThoseAlreadyThere(t *testing.T) {
	h, site := jiraSite(t)
	out := h.ok("jira", "transition", "OPS-1", "OPS-2", "--to", "In Progress", "--write", "-o", "csv")
	alike(t, issueRows(out), [][]string{
		{"OPS-1", "Patch web01", "status", "To Do", "In Progress", "changed"},
		{"OPS-2", "Rotate keys", "-", "-", "-", "as asked already"},
	})
	alike(t, siteSent(site), []string{
		siteChange("POST", "/issue/OPS-1/transitions", map[string]any{"transition": map[string]any{"id": "11"}})})
}

func TestAStatusAnIssueCannotReachStopsTheRunWithNothingChanged(t *testing.T) {
	h, site := jiraSite(t)
	stderr := h.fails(1, "jira", "transition", "OPS-2", "OPS-1", "--to", "In Review", "--write")
	alike(t, stderr, "error: OPS-2 cannot go from In Progress to In Review\n"+
		"hint: from there it can go to: To Do (by Stop), Done (by Resolve), Done (by Won't do)\n")
	alike(t, siteSent(site), []string{})
	if h.out.Len() != 0 {
		t.Fatalf("wrote %q", h.out)
	}
}

func TestSeveralTransitionsToAStatusTakeTheOneNamed(t *testing.T) {
	h, site := jiraSite(t)
	unsure := h.fails(1, "jira", "transition", "OPS-2", "--to", "Done", "--write")
	alike(t, unsure, "error: 2 transitions take OPS-2 from In Progress to Done\nhint: say which to take: Resolve, Won't do\n")
	alike(t, siteSent(site), []string{})
	named := h.ok("jira", "transition", "OPS-2", "--to", "done", "--via", "won't do", "--write", "-o", "csv")
	alike(t, issueRows(named), [][]string{{"OPS-2", "Rotate keys", "status", "In Progress", "Done", "changed"}})
	alike(t, siteSent(site), []string{
		siteChange("POST", "/issue/OPS-2/transitions", map[string]any{"transition": map[string]any{"id": "32"}})})
}

func TestATransitionWhoseScreenWantsAFieldIsRefused(t *testing.T) {
	h, site := jiraSite(t)
	site.Issues[0]["fields"].(atlassianfake.Object)["status"] = atlassianfake.Object{
		"name": "Done", "statusCategory": atlassianfake.Object{"name": "Done"}}
	stderr := h.fails(1, "jira", "transition", "OPS-1", "--to", "To Do", "--write")
	alike(t, stderr, "error: OPS-1: Reopen will not go without Reason\n"+
		"hint: make that move in Jira, where its screen asks for them\n")
	alike(t, siteSent(site), []string{})
}

func TestTransitionNeedsAStatus(t *testing.T) {
	h, _ := jiraSite(t)
	contains(t, usageError(h.fails(2, "jira", "transition", "OPS-1")), "invalid value for --to: --to is required")
	// A status given, with nothing in it, is the plan's to refuse, as it is to the Python.
	for _, nothing := range []string{" ", ""} {
		alike(t, h.fails(1, "jira", "transition", "OPS-1", "--to", nothing), "error: a status cannot be empty\n")
	}
	alike(t, h.fails(1, "jira", "transition", "OPS-1", "--to", "Done", "--via", ""), "error: a transition cannot be empty\n")
	unasked(t, h)
}

func TestLabelAddsAndRemovesEachLabelOnItsOwn(t *testing.T) {
	h, site := jiraSite(t)
	out := h.ok("jira", "label", "OPS-1", "--add", "vip", "--add", "linux", "--remove", "old", "-o", "csv", "--write")
	// The issue, then its labels from "linux" to "linux, vip" (quoted for its comma).
	alike(t, strings.Split(out, "\n")[1], `OPS-1,Patch web01,labels,linux,"linux, vip",changed`)
	alike(t, siteSent(site), []string{siteChange("PUT", "/issue/OPS-1",
		map[string]any{"update": map[string]any{"labels": []any{map[string]any{"add": "vip"}}}})})
	h.ok("jira", "label", "OPS-1", "--remove", "linux", "--remove", "vip", "--write")
	alike(t, siteSent(site)[1], siteChange("PUT", "/issue/OPS-1", map[string]any{"update": map[string]any{
		"labels": []any{map[string]any{"remove": "linux"}, map[string]any{"remove": "vip"}}}}))
	if left := site.Issues[0]["fields"].(atlassianfake.Object)["labels"].([]any); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}

// A label is taken whole, as the Python takes it: a comma in one does not make two.
func TestALabelWithACommaIsOneLabel(t *testing.T) {
	h, _ := jiraSite(t)
	h.fails(3, "jira", "label", "OPS-1", "--add", "a,b", "--remove", "linux", "-o", "json")
	var records []map[string]any
	if err := json.Unmarshal(h.out.Bytes(), &records); err != nil {
		t.Fatal(err)
	}
	alike(t, records[0]["changes"], any([]any{map[string]any{"field": "labels", "from": []any{"linux"}, "to": []any{"a,b"}}}))
}

func TestLabelNeedsALabelOfOneWord(t *testing.T) {
	h, _ := jiraSite(t)
	alike(t, h.fails(1, "jira", "label", "OPS-1", "--write"), "error: nothing to change\n")
	spaced := h.fails(1, "jira", "label", "OPS-1", "--add", "needs review", "--write")
	alike(t, spaced, "error: a label has no spaces in it: 'needs review'\n")
	unasked(t, h)
}

func TestCommentAddsPlainTextAndDoesNotSayItTwice(t *testing.T) {
	h, site := jiraSite(t)
	out := h.ok("jira", "comment", "OPS-1", "OPS-2", "-m", "Seen it", "--write", "-o", "csv")
	alike(t, issueRows(out), [][]string{
		{"OPS-1", "Patch web01", "-", "-", "-", "as asked already"},
		{"OPS-2", "Rotate keys", "comment", "-", "Seen it", "changed"},
	})
	alike(t, siteSent(site), []string{
		siteChange("POST", "/issue/OPS-2/comment", map[string]any{"body": atlassianfake.Document("Seen it")})})
	h.ok("jira", "comment", "OPS-3", "-m", " Patched.\n\n Rebooted. ", "--write")
	alike(t, siteSent(site)[1],
		siteChange("POST", "/issue/OPS-3/comment", map[string]any{"body": atlassianfake.Document("Patched.", "Rebooted.")}))
	h.ok("jira", "comment", "OPS-3", "-m", "Patched.\nRebooted.", "--write")
	if len(site.Sent) != 2 {
		t.Fatalf("sent %v", siteSent(site))
	}
}

func TestJiraCommentNeedsSomethingToSay(t *testing.T) {
	h, _ := jiraSite(t)
	contains(t, usageError(h.fails(2, "jira", "comment", "OPS-1")), "invalid value for --message: --message is required")
	for _, nothing := range []string{" \n ", ""} {
		alike(t, h.fails(1, "jira", "comment", "OPS-1", "-m", nothing, "--write"), "error: a comment cannot be empty\n")
	}
	unasked(t, h)
}

func TestIssuesComeFromStdinAndFromAFile(t *testing.T) {
	h, site := jiraSite(t)
	first := func(out string) []string {
		found := []string{}
		for _, row := range issueRows(out) {
			found = append(found, row[0])
		}
		return found
	}
	h.stdin = "OPS-1\nOPS-3\n"
	h.fails(3, "jira", "assign", "-", "--nobody", "-o", "csv")
	alike(t, first(h.out.String()), []string{"OPS-1", "OPS-3"})
	h.stdin = ""
	listed := filepath.Join(t.TempDir(), "issues.csv")
	if err := os.WriteFile(listed, []byte("key,team\nOPS-4,web\nOPS-5,keys\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.fails(3, "jira", "assign", "-f", listed, "--column", "key", "--where", "team=web", "--nobody", "-o", "csv")
	alike(t, first(h.out.String()), []string{"OPS-4"})
	before := len(h.transport.Seen())
	none := h.fails(1, "jira", "assign", "--nobody")
	alike(t, none, "error: no issues given\nhint: pass issues, '-' for stdin, or --from-file\n")
	if len(h.transport.Seen()) != before {
		t.Fatalf("asked for %v", h.transport.Paths()[before:])
	}
	alike(t, siteSent(site), []string{})
}

func TestAnIssueNamedTwiceOrByTheKeyItHadIsChangedOnce(t *testing.T) {
	h, site := jiraSite(t)
	out := h.ok("jira", "comment", "OPS-1", "ops-1", "OLD-1", "-m", "Hello", "--write", "-o", "csv")
	alike(t, issueRows(out), [][]string{{"OPS-1", "Patch web01", "comment", "-", "Hello", "changed"}})
	alike(t, sitePaths(site), []string{"/issue/OPS-1/comment"})
}

func TestAnIssueThatCannotBeReadStopsTheRunWithNothingChanged(t *testing.T) {
	h, site := jiraSite(t)
	missing := h.fails(1, "jira", "label", "OPS-1", "OPS-99", "--add", "vip", "--write")
	contains(t, missing, "error: Jira: HTTP 404: Issue does not exist")
	wrong := h.fails(1, "jira", "label", "OPS-1", "7", "--add", "vip", "--write")
	alike(t, wrong, "error: '7' is not an issue key\nhint: e.g. OPS-123\n")
	alike(t, siteSent(site), []string{})
}

func TestMoreIssuesThanOneRunChangesAreRefused(t *testing.T) {
	h, site := jiraSite(t)
	some := []string{"jira", "label", "OPS-1", "OPS-2", "OPS-3", "--add", "linux", "--add", "vip", "--max-changes"}
	limited := func(limit string, more ...string) []string {
		return append(append(slices.Clone(some), limit), more...)
	}
	dry := h.fails(3, limited("2")...)
	contains(t, dry, "more than one run changes (2)")
	refused := h.fails(1, limited("2", "--write")...)
	alike(t, refused, "error: 3 issues would change, and the most in one run is 2\n"+
		"hint: run it without writing to see them, then raise the limit\n")
	alike(t, siteSent(site), []string{})
	if h.out.Len() != 0 {
		t.Fatalf("wrote %q", h.out)
	}
	h.ok(limited("3", "--write")...)
	if len(site.Sent) != 3 || strings.Contains(h.err.String(), "more than one run") {
		t.Fatalf("sent %v, said %s", siteSent(site), h.err)
	}
	before := len(h.transport.Seen())
	contains(t, usageError(h.fails(2, limited("0")...)), "invalid value for --max-changes: 0 is not in the range x>=1.")
	if len(h.transport.Seen()) != before {
		t.Fatalf("asked for %v", h.transport.Paths()[before:])
	}
}

func TestJiraAChangeThatFailsStopsTheRestAndSaysWhereItGotTo(t *testing.T) {
	h, site := jiraSite(t)
	site.Refuse["OPS-2"] = httpfake.Status(403, atlassianfake.Object{"errorMessages": []any{"You do not have permission to edit issues."}})
	stderr := h.fails(1, "jira", "label", "OPS-1", "OPS-2", "OPS-3", "--add", "vip", "--write", "-o", "csv")
	alike(t, issueResults(h.out.String()), []string{"changed", "failed", "not attempted"})
	// What changed is said first, and then the error that stopped the rest.
	alike(t, stderr, "changed 1 issue(s); 0 as asked already\n"+
		"error: Jira: HTTP 403: You do not have permission to edit issues.\nhint: "+jira.WriteHint+"\n")
	alike(t, sitePaths(site), []string{"/issue/OPS-1", "/issue/OPS-2"})
}

func TestJSONSaysEachIssueItsResultAndItsChanges(t *testing.T) {
	h, _ := jiraSite(t)
	read := func(args ...string) []any {
		t.Helper()
		h.fails(3, args...)
		var records []any
		if err := json.Unmarshal(h.out.Bytes(), &records); err != nil {
			t.Fatalf("%v\n%s", err, h.out)
		}
		return records
	}
	labelled := read("jira", "label", "OPS-1", "OPS-2", "--remove", "linux", "--add", "vip", "-o", "json")
	alike(t, labelled[0], any(map[string]any{
		"key": "OPS-1", "summary": "Patch web01", "result": "to change",
		"changes": []any{map[string]any{"field": "labels", "from": []any{"linux"}, "to": []any{"vip"}}},
	}))
	same := read("jira", "assign", "OPS-1", "OPS-2", "--to", "ana", "-o", "json")
	alike(t, same, []any{
		map[string]any{"key": "OPS-1", "summary": "Patch web01", "result": "as asked already", "changes": []any{}},
		map[string]any{"key": "OPS-2", "summary": "Rotate keys", "result": "to change",
			"changes": []any{map[string]any{"field": "assignee", "from": nil, "to": "Ana"}}},
	})
}

func TestJiraTheTableShowsTheResultOfEachChange(t *testing.T) {
	h, _ := jiraSite(t)
	h.fails(3, "jira", "transition", "OPS-1", "--to", "In Review")
	contains(t, h.out.String(), "RESULT", "status", "To Do", "In Review", "to change")
}

func TestAChangeNeedsTheTokenAReadDoes(t *testing.T) {
	h, _ := jiraSite(t)
	h.env["JIRA_TOKEN"] = ""
	stderr := h.fails(1, "jira", "comment", "OPS-1", "-m", "Hello", "--write")
	contains(t, stderr, "error: no Atlassian API token in JIRA_TOKEN\n", "hint: create one at ")
	unasked(t, h)
}

// The four are left out of the self-test whole, not run without --write: it has no issue
// of its own to name, and nothing in it should be one flag from changing a site.
func TestTheSelfTestChangesNoIssue(t *testing.T) {
	for _, one := range selfTestCases() {
		line := strings.Join(one.args, " ")
		for _, command := range []string{"assign", "transition", "label", "comment"} {
			if strings.HasPrefix(line, "jira "+command) {
				t.Errorf("the self-test runs %s", line)
			}
		}
		if strings.HasPrefix(line, "jira ") && slices.Contains(one.args, "--write") {
			t.Errorf("the self-test runs %s", line)
		}
	}
}

// What every command says of itself, and the options the four share.
func TestTheCommandsThatChangeIssuesSayHowTheyAreUsed(t *testing.T) {
	h, _ := jiraSite(t)
	contains(t, h.ok("jira", "--help"), "assign, transition, label and comment change issues, and only with --write.",
		"Give issues to someone: a person by name or email (--to), you (--me), or nobody (--nobody).",
		"Move issues to a status, by the transition their workflow has for it.",
		"Give issues labels, or take labels away.", "Add a comment to issues, as plain text.")
	for _, command := range []string{"assign", "transition", "label", "comment"} {
		help := h.ok("jira", command, "--help")
		contains(t, help, "jira "+command+" [KEY]... [flags]",
			`KEY: The issues' keys: "OPS-1,OPS-2", several arguments, or - to read stdin.`,
			"Without --write this only says what it would change, and exits 3 when there is something to change.",
			"--max-changes int", "(default 20)", "--write", "-f, --from-file", "--column", "--sheet", "--where",
			"-p, --profile", "Atlassian profile.", "-o, --output", "--sort", "--unique")
	}
	contains(t, h.ok("jira", "assign", "--help"), "--to string", "Who gets them: the start of their name, or their email, as Jira shows it.",
		"Give them to you.", "Take their assignee away.", "Needs Assign Issues in the project.")
	contains(t, h.ok("jira", "transition", "--help"), "The status to move them to, by its name.",
		"The transition to take, by its name, when more than one leads there.", "Needs Transition Issues in the project.")
	contains(t, h.ok("jira", "label", "--help"), "--add stringArray", "A label to give them. Repeatable.",
		"--remove stringArray", "A label to take away. Repeatable.", "Needs Edit Issues in the project.")
	contains(t, h.ok("jira", "comment", "--help"), "-m, --message string", "The comment.", "Needs Add Comments in the project.")
	unasked(t, h)
}

// An output there is not is a usage error before anything is read, as it is to the
// Python, whose options are all checked before a command starts.
func TestAnOutputThereIsNotStopsACommandBeforeItReads(t *testing.T) {
	h, _ := jiraSite(t)
	contains(t, usageError(h.fails(2, "jira", "label", "OPS-1", "--add", "vip", "-o", "yaml")), "invalid value for --output")
	unasked(t, h)
}

// The rows can be sorted, as any list's can.
func TestTheRowsOfAChangeCanBeSorted(t *testing.T) {
	h, _ := jiraSite(t)
	h.fails(3, "jira", "label", "OPS-1", "OPS-2", "OPS-3", "--add", "vip", "--sort", "key:desc", "-o", "csv")
	rows := issueRows(h.out.String())
	alike(t, []string{rows[0][0], rows[1][0], rows[2][0]}, []string{"OPS-3", "OPS-2", "OPS-1"})
}
