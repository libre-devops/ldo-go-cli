package render

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/libre-devops/ldo-go-cli/internal/core/colour"
)

func console() (*Console, *bytes.Buffer, *bytes.Buffer) {
	var out, err bytes.Buffer
	return &Console{Out: &out, Err: &err}, &out, &err
}

func TestATableIsAlignedWithARuleAndDashesForBlanks(t *testing.T) {
	got := FormatTable([]string{"DEVICE", "STATE", "DETAIL"},
		[][]Cell{Cells("web01", "ok", "fine"), {Plain("web002"), Coloured("", "red"), Plain("gone")}}, 0, false)
	want := "DEVICE  STATE  DETAIL\n------  -----  ------\nweb01   ok     fine\nweb002  -      gone"
	if got != want {
		t.Fatalf("got\n%s", got)
	}
}

func TestTheLastColumnIsCutToFitAWindow(t *testing.T) {
	detail := strings.Repeat("x", 60)
	got := FormatTable([]string{"A", "DETAIL"}, [][]Cell{Cells("a", detail)}, 40, false)
	last := strings.Split(got, "\n")[2]
	if len([]rune(last)) != 40 || !strings.HasSuffix(last, "…") {
		t.Fatalf("%q", last)
	}
}

// A pseudo-terminal that a program made has no width until it is given one.
func TestTheWidthOfATerminalIsWhatCOLUMNSSaysOrTheWindows(t *testing.T) {
	file, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skip(err)
	}
	defer func() { _ = file.Close() }()
	if width, _, err := term.GetSize(int(file.Fd())); err != nil || width != 0 {
		t.Skipf("a new terminal is %d wide here (%v)", width, err)
	}
	for columns, want := range map[string]int{"": 80, "57": 57, " 57 ": 57, "0": 80, "-5": 80, "many": 80} {
		t.Setenv("COLUMNS", columns)
		c := &Console{OutFile: file}
		lines := strings.Split(colour.Strip(c.Table([]string{"A", "DETAIL"}, [][]Cell{Cells("a", strings.Repeat("x", 200))})), "\n")
		if got := utf8.RuneCountInString(lines[2]); got != want {
			t.Errorf("COLUMNS %q: %d columns, want %d", columns, got, want)
		}
	}
}

func TestEveryShape(t *testing.T) {
	c, out, _ := console()
	rows := [][]Cell{Cells("web01", "a,b"), Cells("web02", "tab\there")}
	c.Emit(CSV, []string{"NAME", "NOTE"}, rows, nil)
	if out.String() != "NAME,NOTE\nweb01,\"a,b\"\nweb02,tab\there\n" {
		t.Fatalf("csv %q", out.String())
	}
	out.Reset()
	c.Emit(TSV, []string{"NAME", "NOTE"}, rows, nil)
	if out.String() != "web01\ta,b\nweb02\ttab here\n" {
		t.Fatalf("tsv %q", out.String())
	}
	out.Reset()
	c.Emit(JSON, nil, nil, []map[string]any{{"name": "web01", "tag": "<b>"}})
	if out.String() != "[\n  {\n    \"name\": \"web01\",\n    \"tag\": \"<b>\"\n  }\n]\n" {
		t.Fatalf("json %q", out.String())
	}
	out.Reset()
	c.Emit(JSON, nil, nil, nil)
	if out.String() != "[]\n" {
		t.Fatalf("empty json %q", out.String())
	}
}

func TestSortAndUniqueArrangeRows(t *testing.T) {
	c, out, errOut := console()
	c.Sort = []Order{{Column: "seen", Descending: true}}
	c.Unique = []string{"device"}
	rows := [][]Cell{Cells("web01", "2026-09-01"), Cells("web02", "2026-09-03"), Cells("WEB01", "2026-09-05")}
	if err := c.Emit(TSV, []string{"DEVICE", "SEEN"}, rows, nil); err != nil {
		t.Fatal(err)
	}
	if out.String() != "WEB01\t2026-09-05\nweb02\t2026-09-03\n" {
		t.Fatalf("%q", out.String())
	}
	c.Emit(JSON, nil, nil, []int{1})
	if !strings.Contains(errOut.String(), "jq's sort_by") {
		t.Fatal("no warning that JSON is not arranged")
	}
	c.Sort = []Order{{Column: "owner"}}
	if err := c.Emit(Table, []string{"DEVICE"}, nil, nil); err == nil {
		t.Fatal("an unknown sort column passed")
	}
}

func TestNotesWarningsAndErrorsGoToStderr(t *testing.T) {
	c, out, errOut := console()
	c.Report = &Report{}
	c.Note("%d found", 3)
	c.Warn("partial")
	c.ToolOutput("Failure!\n  on line 3")
	c.Error("it failed", "try again")
	if out.Len() != 0 {
		t.Fatal("stdout written")
	}
	if errOut.String() != "3 found\nwarning: partial\nFailure!\n  on line 3\nerror: it failed\nhint: try again\n" {
		t.Fatalf("%q", errOut.String())
	}
	var kinds []string
	for _, note := range c.Report.Notes {
		kinds = append(kinds, note[0])
	}
	if strings.Join(kinds, ",") != "note,warning,output,error" {
		t.Fatalf("gathered for a page: %v", kinds)
	}
}

func TestAnotherProgramsWordsAreARecordInAStructuredLog(t *testing.T) {
	c, _, errOut := console()
	c.Structured, c.Logger = true, slog.New(slog.NewJSONHandler(errOut, nil))
	c.ToolOutput("Failure!\n  on line 3")
	if got := errOut.String(); !strings.Contains(got, `"level":"WARN","msg":"Failure!\n  on line 3"`) {
		t.Fatal(got)
	}
}

// shut is a file that takes nothing: each write gives the next of its errors.
type shut struct{ errs []error }

func (s *shut) Write([]byte) (int, error) {
	err := s.errs[0]
	s.errs = s.errs[1:]
	return 0, err
}

func TestTheFirstErrorInWritingIsKeptAndEveryShapeStopsAtIt(t *testing.T) {
	full, later := errors.New("no space left on device"), errors.New("another")
	for _, shape := range []Output{Table, JSON, CSV, TSV} {
		c := Stdio()
		c.Out = watched{&shut{[]error{full, later}}, &c.Lost}
		if err := c.Emit(shape, []string{"FILE"}, [][]Cell{Cells("a")}, []string{"a"}); !errors.Is(err, full) {
			t.Errorf("%s: %v", shape, err)
		}
		c.Println("more")
		if !errors.Is(c.Lost, full) {
			t.Errorf("%s: kept %v", shape, c.Lost)
		}
	}
}

// Windows has no signal to end a program whose output nobody reads any more.
func TestOutputThatNobodyReadsIsNotLost(t *testing.T) {
	for _, gone := range []error{syscall.Errno(109), syscall.Errno(232)} {
		c := Stdio()
		c.Out = watched{&shut{[]error{gone}}, &c.Lost}
		c.Println("more")
		if quiet := c.Lost == nil; quiet != (runtime.GOOS == "windows") {
			t.Errorf("kept %v", c.Lost)
		}
	}
}

func TestTimesAndPairs(t *testing.T) {
	now := time.Date(2026, 9, 24, 17, 0, 0, 0, time.UTC)
	if got := When(now.Add(-3*time.Hour-2*time.Minute), now); !strings.HasSuffix(got, "(3h 02m ago)") {
		t.Fatal(got)
	}
	if got := When(now.Add(time.Hour), now); !strings.HasSuffix(got, "(in 1h 00m)") {
		t.Fatal(got)
	}
	if When(time.Time{}, now) != "-" || Moment(time.Time{}) != "-" || ISO(time.Time{}) != nil {
		t.Fatal("zero times")
	}
	yes := true
	if YesNo(&yes) != "yes" || YesNo(nil) != "-" {
		t.Fatal("yes no")
	}
	if Pairs([][2]string{{"name", "web01"}, {"os", ""}}, false) != "name  web01\nos    -" {
		t.Fatal(Pairs([][2]string{{"name", "web01"}, {"os", ""}}, false))
	}
}

func TestQueryResultsKeepTheirColumnOrder(t *testing.T) {
	c, out, errOut := console()
	result := FromColumns([]string{"b", "a"}, [][]any{{1.0, map[string]any{"x": true}}}, true)
	result.Warnings = []string{"partial"}
	c.Query(result, CSV)
	if out.String() != "b,a\n1,\"{\"\"x\"\":true}\"\n" {
		t.Fatalf("%q", out.String())
	}
	if !strings.Contains(errOut.String(), "stopped after 1 rows") || !strings.Contains(errOut.String(), "partial") {
		t.Fatal(errOut.String())
	}
	if got := FromRecords([]map[string]any{{"z": 1, "a": 2}, {"m": 3}}, false).Columns; strings.Join(got, ",") != "a,z,m" {
		t.Fatal(got)
	}
}
