package cli

import (
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/graphfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/incidents"
)

// with is what differs of an incident from one nobody has worked on.
type with = map[string]any

// triage is a harness whose Graph is a queue of incidents that can be read and changed.
func triage(t *testing.T, records ...map[string]any) (*harness, *graphfake.IncidentQueue) {
	t.Helper()
	queue := graphfake.NewIncidentQueue(t, records...)
	return newHarness(t, queue.Handler), queue
}

// incidentToChange is a queue of one incident for the JSON shapes: nobody's, with a tag
// someone gave it and one of Defender's own.
func incidentToChange(t *testing.T) func() httpfake.Handler {
	return func() httpfake.Handler {
		return graphfake.NewIncidentQueue(t, graphfake.NewIncident(1, with{"customTags": []any{"pci"}, "systemTags": []any{"Ransomware"}})).Handler
	}
}

// incident is a command line under xdr incidents.
func incident(args ...string) []string {
	return append([]string{"xdr", "incidents"}, args...)
}

// separated is the rows of a command's CSV or TSV.
func separated(t *testing.T, text string, comma rune) [][]string {
	t.Helper()
	reader := csv.NewReader(strings.NewReader(text))
	reader.Comma = comma
	rows, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("%v in:\n%s", err, text)
	}
	return rows
}

// changeRowsOf is the rows of a command's CSV, without its header: what it would change,
// or did.
func changeRowsOf(t *testing.T, h *harness) [][]string {
	t.Helper()
	rows := separated(t, h.out.String(), ',')
	if len(rows) == 0 {
		t.Fatalf("no table:\n%s\n%s", h.out, h.err)
	}
	return rows[1:]
}

// lastOf is the last cell of each row: its result.
func lastOf(rows [][]string) []string {
	results := []string{}
	for _, row := range rows {
		results = append(results, row[len(row)-1])
	}
	return results
}

// sentTo is the changes a queue was asked for, as "PATCH 1 {...}" each.
func sentTo(queue *graphfake.IncidentQueue) []string {
	sent := []string{}
	for _, change := range queue.Sent() {
		sent = append(sent, change.Method+" "+change.ID+" "+change.Body)
	}
	return sent
}

func sameRows(t *testing.T, got [][]string, want ...[]string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rows\n%q\nwant\n%q", got, want)
	}
}

func sameSent(t *testing.T, queue *graphfake.IncidentQueue, want ...string) {
	t.Helper()
	if got := sentTo(queue); !slices.Equal(got, append([]string{}, want...)) {
		t.Fatalf("sent\n%q\nwant\n%q", got, want)
	}
}

// untouched fails the test when anything was read or sent.
func untouched(t *testing.T, queue *graphfake.IncidentQueue) {
	t.Helper()
	if len(queue.Read()) != 0 || len(queue.Sent()) != 0 {
		t.Fatalf("read %q, sent %q", queue.Read(), sentTo(queue))
	}
}

func TestIncidentWithoutWriteAssignOnlySaysWhatItWouldChange(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil), graphfake.NewIncident(2, with{"assignedTo": "Ana@corp.example"}))
	stderr := h.fails(ExitAttention, incident("assign", "1", "2", "--to", "ana@corp.example", "-o", "csv")...)
	if header := strings.Split(h.out.String(), "\n")[0]; header != "ID,TITLE,CHANGE,FROM,TO,RESULT" {
		t.Errorf("header %q", header)
	}
	sameRows(t, changeRowsOf(t, h),
		[]string{"1", "Incident 1", "assigned_to", "-", "ana@corp.example", "to change"},
		[]string{"2", "Incident 2", "-", "-", "-", "as asked already"})
	sameSent(t, queue)
	contains(t, stderr, "1 incident(s) to change, 1 as asked already (--write makes the changes)")
}

func TestIncidentWriteMakesTheChangesAndASecondRunMakesNone(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil), graphfake.NewIncident(2, with{"assignedTo": "Ana@corp.example"}))
	args := incident("assign", "1,2", "--to", "ana@corp.example", "--write", "-o", "csv")
	h.ok(args...)
	if got := lastOf(changeRowsOf(t, h)); !slices.Equal(got, []string{"changed", "as asked already"}) {
		t.Errorf("results %q", got)
	}
	sameSent(t, queue, `PATCH 1 {"assignedTo":"ana@corp.example"}`)
	contains(t, h.err.String(), "changed 1 incident(s); 1 as asked already")
	h.ok(args...)
	if got := lastOf(changeRowsOf(t, h)); !slices.Equal(got, []string{"as asked already", "as asked already"}) {
		t.Errorf("results %q", got)
	}
	if len(queue.Sent()) != 1 {
		t.Errorf("sent %q", sentTo(queue))
	}
	contains(t, h.err.String(), "changed 0 incident(s); 2 as asked already")
}

func TestAnIncidentIsReadOnceAndWithoutItsAlerts(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil))
	h.ok(incident("assign", "1", "1", "--nobody")...)
	if read := queue.Read(); len(read) != 1 || strings.Contains(read[0], "expand") {
		t.Errorf("read %q", read)
	}
}

func TestAnIncidentNamedTwoWaysIsChangedOnce(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(7, nil))
	h.ok(incident("comment", "7", "007", "-m", "seen it", "--write", "-o", "csv")...)
	sameRows(t, changeRowsOf(t, h), []string{"7", "Incident 7", "comment", "-", "seen it", "changed"})
	sameSent(t, queue, `POST 7 {"@odata.type":"microsoft.graph.security.alertComment","comment":"seen it"}`)
}

func TestIncidentEveryCommandOnlySaysWhatItWouldChangeUntilGivenWrite(t *testing.T) {
	for name, command := range map[string][]string{
		"assign":       {"assign", "--to", "ana@corp.example"},
		"assign to me": {"assign", "--me"},
		"status":       {"status", "--to", "in-progress"},
		"classify":     {"classify", "--as", "true-positive", "--determination", "malware"},
		"close":        {"close", "--as", "false-positive", "--determination", "other", "--comment", "noise"},
		"comment":      {"comment", "--message", "seen it"},
		"tag":          {"tag", "--add", "vip", "--remove", "old"},
	} {
		t.Run(name, func(t *testing.T) {
			h, queue := triage(t, graphfake.NewIncident(1, with{"customTags": []any{"old"}}))
			results := func(code int, more ...string) []string {
				t.Helper()
				h.fails(code, incident(append(append(slices.Clone(command), "1"), more...)...)...)
				found := lastOf(changeRowsOf(t, h))
				slices.Sort(found)
				return slices.Compact(found)
			}
			if got := results(ExitAttention, "-o", "csv"); !slices.Equal(got, []string{"to change"}) {
				t.Fatalf("results %q", got)
			}
			contains(t, h.err.String(), "(--write makes the changes)")
			sameSent(t, queue)
			if got := results(ExitOK, "--write", "-o", "csv"); !slices.Equal(got, []string{"changed"}) {
				t.Fatalf("results %q", got)
			}
			if len(queue.Sent()) != 1 {
				t.Fatalf("sent %q", sentTo(queue))
			}
			if got := results(ExitOK, "--write", "-o", "csv"); !slices.Equal(got, []string{"as asked already"}) {
				t.Fatalf("results %q", got)
			}
			if len(queue.Sent()) != 1 {
				t.Fatalf("sent %q", sentTo(queue))
			}
		})
	}
}

func TestAssignToMeAsksGraphWhoThatIs(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil))
	queue.Me = "sam@corp.example"
	h.ok(incident("assign", "1", "--me", "--write")...)
	sameSent(t, queue, `PATCH 1 {"assignedTo":"sam@corp.example"}`)
}

func TestAnAppCannotAssignToItself(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil))
	queue.Me = ""
	stderr := h.fails(ExitError, incident("assign", "1", "--me", "--write")...)
	contains(t, stderr, "this profile signs in as an app, which is nobody to assign an incident to", "hint: name the owner with --to")
	untouched(t, queue)
}

func TestAssignToNobodyTakesTheOwnerAway(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, with{"assignedTo": "ana@corp.example"}), graphfake.NewIncident(2, nil))
	h.ok(incident("assign", "1", "2", "--nobody", "--write", "-o", "csv")...)
	sameRows(t, changeRowsOf(t, h),
		[]string{"1", "Incident 1", "assigned_to", "ana@corp.example", "-", "changed"},
		[]string{"2", "Incident 2", "-", "-", "-", "as asked already"})
	sameSent(t, queue, `PATCH 1 {"assignedTo":null}`)
}

func TestAssignTakesExactlyOneOwner(t *testing.T) {
	for name, options := range map[string][]string{
		"none": {}, "to and me": {"--to", "ana@corp.example", "--me"}, "me and nobody": {"--me", "--nobody"},
		"to and nobody": {"--to", "ana@corp.example", "--nobody"}, "all three": {"--to", "ana@corp.example", "--me", "--nobody"},
		// An owner given as nothing is still one given.
		"an empty name and nobody": {"--to", "", "--nobody"},
	} {
		t.Run(name, func(t *testing.T) {
			h, queue := triage(t, graphfake.NewIncident(1, nil))
			stderr := h.fails(ExitUsage, incident(append(append([]string{"assign", "1"}, options...), "--write")...)...)
			contains(t, usageError(stderr), "give one of --to, --me or --nobody")
			untouched(t, queue)
		})
	}
}

func TestIncidentAssignToAnEmptyNameIsNotAssigningToNobody(t *testing.T) {
	// The last is a separator Go's own trimming would leave, and Python's takes.
	for _, empty := range []string{" ", "", "\t\n", "\x1f"} {
		h, queue := triage(t, graphfake.NewIncident(1, with{"assignedTo": "ana@corp.example"}))
		stderr := h.fails(ExitUsage, incident("assign", "1", "--to", empty, "--write")...)
		contains(t, usageError(stderr), "name the owner, or use --nobody")
		untouched(t, queue)
	}
}

func TestStatusMovesIncidentsAndReopensAResolvedOne(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil), graphfake.NewIncident(2, with{"status": "resolved"}),
		graphfake.NewIncident(3, with{"status": "inProgress"}))
	h.ok(incident("status", "1", "2", "3", "--to", "in-progress", "--write", "-o", "csv")...)
	sameRows(t, changeRowsOf(t, h),
		[]string{"1", "Incident 1", "status", "active", "inProgress", "changed"},
		[]string{"2", "Incident 2", "status", "resolved", "inProgress", "changed"},
		[]string{"3", "Incident 3", "-", "-", "-", "as asked already"})
	sameSent(t, queue, `PATCH 1 {"status":"inProgress"}`, `PATCH 2 {"status":"inProgress"}`)
}

func TestStatusDoesNotResolveIncidents(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil))
	contains(t, usageError(h.fails(ExitUsage, incident("status", "1", "--to", "resolved")...)), "use close to resolve incidents")
	unknown := h.fails(ExitError, incident("status", "1", "--to", "redirected")...)
	contains(t, unknown, "unknown status 'redirected'", "hint: use one of active, in-progress, resolved")
	contains(t, usageError(h.fails(ExitUsage, incident("status", "1")...)), "--to is required")
	untouched(t, queue)
}

func TestClassifySaysWhatIncidentsWere(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil),
		graphfake.NewIncident(2, with{"classification": "truePositive", "determination": "malware"}))
	h.ok(incident("classify", "1", "2", "--as", "true-positive", "--determination", "phishing", "--write", "-o", "csv")...)
	sameRows(t, changeRowsOf(t, h),
		[]string{"1", "Incident 1", "classification", "unknown", "truePositive", "changed"},
		[]string{"1", "Incident 1", "determination", "unknown", "phishing", "changed"},
		[]string{"2", "Incident 2", "determination", "malware", "phishing", "changed"})
	both := `{"classification":"truePositive","determination":"phishing"}`
	sameSent(t, queue, "PATCH 1 "+both, "PATCH 2 "+both)
}

func TestClassifyAsNotSetTakesTheClassificationAway(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, with{"classification": "falsePositive", "determination": "other"}))
	h.ok(incident("classify", "1", "--as", "not-set", "--write")...)
	sameSent(t, queue, `PATCH 1 {"classification":"unknown","determination":"unknown"}`)
}

func TestAClassificationWithoutADeterminationOfItsOwnReadsNothing(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil))
	args := incident("classify", "1", "--write", "--as")
	alone := h.fails(ExitError, append(slices.Clone(args), "false-positive")...)
	contains(t, alone, "a classification needs its determination",
		"hint: false-positive takes one of not-malicious, not-enough-data-to-validate, other")
	wrong := h.fails(ExitError, append(slices.Clone(args), "false-positive", "--determination", "malware")...)
	contains(t, wrong, "'malware' is not a determination of false-positive")
	unknown := h.fails(ExitError, append(slices.Clone(args), "benign", "--determination", "other")...)
	contains(t, unknown, "unknown classification 'benign'")
	contains(t, usageError(h.fails(ExitUsage, incident("classify", "1", "--write")...)), "--as is required")
	untouched(t, queue)
}

func TestCloseResolvesIncidentsWithWhatTheyWereAndWhy(t *testing.T) {
	closed := graphfake.NewIncident(2, with{"status": "resolved", "classification": "informationalExpectedActivity",
		"determination": "securityTesting", "resolvingComment": "the red team"})
	h, queue := triage(t, graphfake.NewIncident(1, nil), closed)
	args := incident("close", "1", "2", "--as", "informational", "--determination", "security-testing", "--comment", "the red team")
	h.fails(ExitAttention, append(slices.Clone(args), "-o", "csv")...)
	sameRows(t, changeRowsOf(t, h),
		[]string{"1", "Incident 1", "status", "active", "resolved", "to change"},
		[]string{"1", "Incident 1", "classification", "unknown", "informationalExpectedActivity", "to change"},
		[]string{"1", "Incident 1", "determination", "unknown", "securityTesting", "to change"},
		[]string{"1", "Incident 1", "resolving_comment", "-", "the red team", "to change"},
		[]string{"2", "Incident 2", "-", "-", "-", "as asked already"})
	sameSent(t, queue)
	h.ok(append(slices.Clone(args), "--write")...)
	sameSent(t, queue, `PATCH 1 {"status":"resolved","classification":"informationalExpectedActivity",`+
		`"determination":"securityTesting","resolvingComment":"the red team"}`)
}

func TestCloseWithoutACommentLeavesTheReasonAlone(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, with{"resolvingComment": "an older note"}))
	h.ok(incident("close", "1", "--as", "false-positive", "--determination", "not-malicious", "--write")...)
	sameSent(t, queue, `PATCH 1 {"status":"resolved","classification":"falsePositive","determination":"notMalicious"}`)
}

func TestCloseNeedsAClassification(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil))
	contains(t, usageError(h.fails(ExitUsage, incident("close", "1", "--as", "not-set")...)), "closing an incident records what it was")
	contains(t, usageError(h.fails(ExitUsage, incident("close", "1")...)), "--as is required")
	empty := h.fails(ExitError, incident("close", "1", "--as", "true-positive", "--determination", "malware", "--comment", " ")...)
	contains(t, empty, "the reason an incident was resolved cannot be empty")
	// A reason given as nothing at all is one given, and refused the same.
	nothing := h.fails(ExitError, incident("close", "1", "--as", "true-positive", "--determination", "malware", "--comment", "")...)
	contains(t, nothing, "the reason an incident was resolved cannot be empty")
	untouched(t, queue)
}

func TestCommentAddsOneAndDoesNotSayItTwice(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil), graphfake.NewIncident(2, with{"comments": []any{with{"comment": "seen it"}}}))
	args := incident("comment", "1", "2", "-m", "seen it", "--write", "-o", "csv")
	h.ok(args...)
	sameRows(t, changeRowsOf(t, h),
		[]string{"1", "Incident 1", "comment", "-", "seen it", "changed"},
		[]string{"2", "Incident 2", "-", "-", "-", "as asked already"})
	sameSent(t, queue, `POST 1 {"@odata.type":"microsoft.graph.security.alertComment","comment":"seen it"}`)
	h.ok(args...)
	if len(queue.Sent()) != 1 {
		t.Errorf("sent %q", sentTo(queue))
	}
}

func TestIncidentCommentNeedsSomethingToSay(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil))
	contains(t, usageError(h.fails(ExitUsage, incident("comment", "1")...)), "--message is required")
	contains(t, h.fails(ExitError, incident("comment", "1", "--message", " ")...), "a comment cannot be empty")
	contains(t, h.fails(ExitError, incident("comment", "1", "-m", "")...), "a comment cannot be empty")
	untouched(t, queue)
}

func TestTagAddsAndRemovesAmongTheTagsPeopleGave(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, with{"customTags": []any{"pci", "old"}, "systemTags": []any{"Ransomware"}}),
		graphfake.NewIncident(2, with{"customTags": []any{"vip"}}))
	out := h.ok(incident("tag", "1", "2", "--add", "vip", "--remove", "old", "--write", "-o", "tsv")...)
	sameRows(t, separated(t, out, '\t'),
		[]string{"1", "Incident 1", "tags", "pci, old", "pci, vip", "changed"},
		[]string{"2", "Incident 2", "-", "-", "-", "as asked already"})
	sameSent(t, queue, `PATCH 1 {"customTags":["pci","vip"]}`)
}

func TestTagNeedsATag(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil))
	contains(t, h.fails(ExitError, incident("tag", "1")...), "nothing to change")
	both := h.fails(ExitError, incident("tag", "1", "--add", "a", "--remove", "a")...)
	contains(t, both, "a tag cannot be both added and removed: a")
	untouched(t, queue)
}

func TestTheLastTagTakenAwayLeavesNone(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, with{"customTags": []any{"old"}}))
	h.fails(ExitAttention, incident("tag", "1", "--remove", "old", "-o", "csv")...)
	sameRows(t, changeRowsOf(t, h), []string{"1", "Incident 1", "tags", "old", "-", "to change"})
	// An empty list is what Graph is sent: null would not be one.
	h.ok(incident("tag", "1", "--remove", "old", "--write")...)
	sameSent(t, queue, `PATCH 1 {"customTags":[]}`)
}

func TestIncidentsComeFromStdinAndFromAFile(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil), graphfake.NewIncident(2, nil), graphfake.NewIncident(3, nil))
	first := func() []string {
		t.Helper()
		ids := []string{}
		for _, row := range changeRowsOf(t, h) {
			ids = append(ids, row[0])
		}
		return ids
	}
	h.stdin = "1\n2\n"
	h.ok(incident("assign", "-", "--nobody", "-o", "csv")...)
	if got := first(); !slices.Equal(got, []string{"1", "2"}) {
		t.Errorf("piped %q", got)
	}
	h.stdin = ""
	listed := filepath.Join(t.TempDir(), "incidents.csv")
	if err := os.WriteFile(listed, []byte("id,owner\n3,ana\n2,sam\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.ok(incident("assign", "-f", listed, "--column", "id", "--where", "owner=ana", "--nobody", "-o", "csv")...)
	if got := first(); !slices.Equal(got, []string{"3"}) {
		t.Errorf("filed %q", got)
	}
	if code := h.run(incident("assign", "--nobody")...); code == ExitOK {
		t.Errorf("no incidents given, and exit %d", code)
	}
	contains(t, h.err.String(), "no incidents given")
	sameSent(t, queue)
}

func TestAnIncidentThatCannotBeReadStopsTheRunWithNothingChanged(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil))
	missing := h.fails(ExitError, incident("assign", "1", "404", "--to", "ana@corp.example", "--write")...)
	contains(t, missing, "no incident 404")
	wrong := h.fails(ExitError, incident("assign", "1", "INC-7", "--to", "ana@corp.example", "--write")...)
	contains(t, wrong, "'INC-7' is not an incident id (they are numbers)")
	// An id is checked before it goes into a path: nothing was asked for by that name.
	for _, seen := range h.transport.Paths() {
		if strings.Contains(seen, "INC") {
			t.Errorf("asked %s", seen)
		}
	}
	sameSent(t, queue)
}

func TestMoreIncidentsThanOneRunChangesAreRefused(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil), graphfake.NewIncident(2, nil),
		graphfake.NewIncident(3, with{"assignedTo": "ana@corp.example"}))
	args := incident("assign", "1", "2", "3", "--to", "ana@corp.example", "--max-changes")
	contains(t, h.fails(ExitAttention, append(slices.Clone(args), "1")...), "more than one run changes (1)")
	refused := h.fails(ExitError, append(slices.Clone(args), "1", "--write")...)
	contains(t, refused, "2 incidents would change, and the most in one run is 1")
	if h.out.Len() != 0 {
		t.Errorf("a table of nothing changed:\n%s", h.out)
	}
	sameSent(t, queue)
	h.ok(append(slices.Clone(args), "2", "--write")...)
	if len(queue.Sent()) != 2 || strings.Contains(h.err.String(), "more than one run") {
		t.Errorf("sent %q, said %s", sentTo(queue), h.err)
	}
	h.fails(ExitUsage, append(slices.Clone(args), "0")...)
	h.fails(ExitUsage, append(slices.Clone(args), "-1", "--write")...)
}

func TestTheMostOneRunChangesIsTwentyUnlessTold(t *testing.T) {
	var records []map[string]any
	ids := []string{}
	for number := 1; number <= 21; number++ {
		records = append(records, graphfake.NewIncident(number, nil))
		ids = append(ids, records[number-1]["id"].(string))
	}
	h, queue := triage(t, records...)
	refused := h.fails(ExitError, incident("status", strings.Join(ids, ","), "--to", "in-progress", "--write")...)
	contains(t, refused, "21 incidents would change, and the most in one run is 20",
		"hint: run it without writing to see them, then raise the limit")
	sameSent(t, queue)
	h.ok(incident("status", strings.Join(ids[:20], ","), "--to", "in-progress", "--write")...)
	if len(queue.Sent()) != 20 {
		t.Errorf("sent %d", len(queue.Sent()))
	}
}

func TestIncidentAChangeThatFailsStopsTheRestAndSaysWhereItGotTo(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, nil), graphfake.NewIncident(2, nil), graphfake.NewIncident(3, nil))
	queue.Refuse["2"] = httpfake.GraphError(403, "Forbidden", "no")
	stderr := h.fails(ExitError, incident("assign", "1", "2", "3", "--to", "ana@corp.example", "--write", "-o", "csv")...)
	if got := lastOf(changeRowsOf(t, h)); !slices.Equal(got, []string{"changed", "failed", "not attempted"}) {
		t.Errorf("results %q", got)
	}
	contains(t, stderr, "hint: "+incidents.WriteHint, "SecurityIncident.ReadWrite.All", "changed 1 incident(s); 0 as asked already")
	var numbers []string
	for _, change := range queue.Sent() {
		numbers = append(numbers, change.ID)
	}
	if !slices.Equal(numbers, []string{"1", "2"}) {
		t.Errorf("sent %q", sentTo(queue))
	}
}

func TestAnIncidentMergedIntoAnotherIsLeftAloneAndSaid(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, with{"status": "redirected", "redirectIncidentId": "9"}), graphfake.NewIncident(2, nil))
	stderr := h.fails(ExitAttention, incident("assign", "1", "2", "--to", "ana@corp.example", "--write", "-o", "csv")...)
	sameRows(t, changeRowsOf(t, h),
		[]string{"1", "Incident 1", "-", "-", "-", "merged into 9"},
		[]string{"2", "Incident 2", "assigned_to", "-", "ana@corp.example", "changed"})
	contains(t, stderr, "incident 1 was merged into 9: left alone")
	sameSent(t, queue, `PATCH 2 {"assignedTo":"ana@corp.example"}`)
}

func TestJSONSaysEachIncidentItsResultAndItsChanges(t *testing.T) {
	h, _ := triage(t, graphfake.NewIncident(1, with{"customTags": []any{"old"}}), graphfake.NewIncident(2, with{"customTags": []any{"vip"}}))
	h.fails(ExitAttention, incident("tag", "1", "2", "--add", "vip", "-o", "json")...)
	var records, want any
	if err := json.Unmarshal(h.out.Bytes(), &records); err != nil {
		t.Fatalf("%v in:\n%s", err, h.out)
	}
	_ = json.Unmarshal([]byte(`[
		{"id": "1", "title": "Incident 1", "result": "to change",
		 "changes": [{"field": "tags", "from": ["old"], "to": ["old", "vip"]}]},
		{"id": "2", "title": "Incident 2", "result": "as asked already", "changes": []}]`), &want)
	if !reflect.DeepEqual(records, want) {
		t.Errorf("records\n%s", h.out)
	}
	h.fails(ExitAttention, incident("assign", "1", "--to", "ana@corp.example", "-o", "json")...)
	var owner []map[string]any
	if err := json.Unmarshal(h.out.Bytes(), &owner); err != nil {
		t.Fatalf("%v in:\n%s", err, h.out)
	}
	_ = json.Unmarshal([]byte(`[{"field": "assigned_to", "from": null, "to": "ana@corp.example"}]`), &want)
	if !reflect.DeepEqual(owner[0]["changes"], want) {
		t.Errorf("records\n%s", h.out)
	}
	// The last tag taken away leaves a list with nothing in it, never null.
	h.fails(ExitAttention, incident("tag", "1", "--remove", "old", "-o", "json")...)
	contains(t, strings.Join(strings.Fields(h.out.String()), ""), `"to":[]`)
}

// An output or a sort there is not is a usage error before anything is read.
func TestAnOutputThereIsNotReadsNothing(t *testing.T) {
	h, queue := triage(t, graphfake.NewIncident(1, with{"assignedTo": "ana@corp.example"}))
	h.fails(ExitUsage, incident("assign", "1", "--nobody", "--write", "-o", "xml")...)
	h.fails(ExitUsage, incident("comment", "1", "-m", "seen it", "--write", "--sort", ":")...)
	untouched(t, queue)
}

func TestIncidentTheTableShowsTheResultOfEachChange(t *testing.T) {
	h, _ := triage(t, graphfake.NewIncident(1, nil))
	h.fails(ExitAttention, incident("assign", "1", "--to", "ana@corp.example")...)
	contains(t, h.out.String(), "RESULT", "assigned_to", "ana@corp.example", "to change")
}

// Nothing is sent without --write, whatever else a command line holds: each command is
// run every way it can be asked to change an incident, and only reads.
func TestNoCommandSendsAnythingWithoutWrite(t *testing.T) {
	for _, command := range [][]string{
		{"assign", "--to", "ana@corp.example"}, {"assign", "--me"}, {"assign", "--nobody"},
		{"status", "--to", "in-progress"}, {"status", "--to", "active"},
		{"classify", "--as", "true-positive", "--determination", "malware"}, {"classify", "--as", "not-set"},
		{"close", "--as", "false-positive", "--determination", "other", "--comment", "noise"},
		{"comment", "-m", "seen it"}, {"tag", "--add", "vip"}, {"tag", "--remove", "old"},
	} {
		h, queue := triage(t, graphfake.NewIncident(1, with{"customTags": []any{"old"}, "assignedTo": "sam@corp.example",
			"status": "resolved", "classification": "truePositive", "determination": "phishing"}))
		for _, output := range []string{"table", "json", "csv", "tsv"} {
			h.fails(ExitAttention, incident(append(slices.Clone(command), "1", "--max-changes", "1", "-o", output)...)...)
		}
		sameSent(t, queue)
		for _, seen := range h.transport.Seen() {
			if seen.Method != "GET" {
				t.Errorf("%v sent %s %s", command, seen.Method, seen.URL)
			}
		}
	}
}

// The commands that change incidents are left out of the self-test whole, not run without
// --write: it has no incident of its own to name, and nothing in it should be one flag
// from changing a tenant.
func TestTheSelfTestHasNoCommandThatChangesIncidents(t *testing.T) {
	changing := []string{"assign", "status", "classify", "close", "comment", "tag"}
	for _, one := range selfTestCases() {
		line := strings.Join(one.args, " ")
		for _, command := range changing {
			if strings.HasPrefix(line, "xdr incidents "+command) {
				t.Errorf("the self-test runs %s", line)
			}
		}
		if slices.Contains(one.args, "--write") {
			t.Errorf("the self-test runs %s", line)
		}
	}
}

func TestTheIncidentsGroupListsTheCommandsThatChangeThem(t *testing.T) {
	h := newHarness(t, nil)
	help := h.ok("xdr", "incidents", "--help")
	contains(t, help, "assign", "status", "classify", "close", "comment", "tag", "only with --write")
	for _, command := range []string{"assign", "status", "classify", "close", "comment", "tag"} {
		shown := h.ok("xdr", "incidents", command, "--help")
		contains(t, shown, "--write", "--max-changes", "--from-file", "--column", "--sheet", "--where", "--profile", "--output",
			"Without --write this only says what it would change, and exits 3 when there is something to change.",
			`The incidents' numbers: "1,2,3", several arguments, or - to read stdin.`)
	}
}
