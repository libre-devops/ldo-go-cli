package detections

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/kustofake"
)

// emulatorOver is a client for the fake engine, answered by handler, and what it was sent.
func emulatorOver(t *testing.T, handler httpfake.Handler) (*KustoEmulator, *httpfake.Transport) {
	t.Helper()
	httpClient, transport := httpfake.Client(handler)
	emulator, err := NewKustoEmulator(kustofake.Engine, httpClient)
	if err != nil {
		t.Fatal(err)
	}
	return emulator, transport
}

// interruptible answers as handler does until the request's context is done, as a real
// connection would: the fake transport itself answers whatever the context.
func interruptible(handler httpfake.Handler) httpfake.Handler {
	return func(request *http.Request) httpfake.Reply {
		if err := request.Context().Err(); err != nil {
			return httpfake.Reply{Err: err}
		}
		return handler(request)
	}
}

// sent is the JSON body of a request the fake received.
func sent(t *testing.T, seen httpfake.Seen) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(seen.Body), &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestOnlyAnEngineOnThisMachineIsUsed(t *testing.T) {
	for name, engine := range map[string]string{
		"remote":     "https://kusto.example.com",
		"private":    "http://10.0.0.4:8080",
		"link-local": "http://169.254.169.254",
		"lookalike":  "http://localhost.example.com:8080",
		// And what is no address at all, or one a name stands before.
		"no-scheme": "localhost:8080",
		"empty":     "",
		"unread":    "http://[::1",
		"user":      "http://localhost@example.com",
		"unset":     "http://0.0.0.0:8080",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewKustoEmulator(engine, nil)
			if !errs.Is(err, errs.Input) {
				t.Fatalf("no input error: %v", err)
			}
			if want := engine + " is not on this machine: the tests run only in a Kusto emulator here"; err.Error() != want {
				t.Errorf("said %q", err.Error())
			}
			if errs.HintOf(err) != StartHint {
				t.Errorf("hint %q", errs.HintOf(err))
			}
		})
	}
}

func TestAnEngineOnThisMachineIsTaken(t *testing.T) {
	for _, engine := range []string{
		"http://localhost:8080", "http://127.0.0.1:18080", "http://[::1]:8080",
		"http://127.255.255.254", "http://[::ffff:127.0.0.1]:80", "https://localhost:8080",
	} {
		found, err := NewKustoEmulator(engine, nil)
		if err != nil || found.API.BaseURL() != engine {
			t.Errorf("%s: %v", engine, err)
		}
	}
	if found, err := NewKustoEmulator(DefaultEngine+"/", nil); err != nil || found.API.BaseURL() != DefaultEngine {
		t.Errorf("a trailing slash: %v", err)
	}
	// An address on this machine that no client can be made for is refused as it is.
	if _, err := NewKustoEmulator("ftp://localhost", nil); err == nil || errs.As(err) != nil {
		t.Errorf("ftp: %v", err)
	}
}

func TestTheHintSaysHowToStartTheEmulator(t *testing.T) {
	want := "start the Kusto emulator on this machine, which accepts Microsoft's licence for it: " +
		"docker run -d -e ACCEPT_EULA=Y -p 8080:8080 mcr.microsoft.com/azuredataexplorer/kustainer-linux:latest"
	if StartHint != want || SystemDatabase != "NetDefaultDB" || DefaultEngine != "http://localhost:8080" {
		t.Errorf("hint %q", StartHint)
	}
}

func TestTheVersionIsRead(t *testing.T) {
	found, transport := emulatorOver(t, kustofake.New(nil).Handler)
	version, err := found.Version(context.Background())
	if err != nil || version != kustofake.Version {
		t.Fatalf("version %q, %v", version, err)
	}
	first := transport.Seen()[0]
	if body := sent(t, first); !reflect.DeepEqual(body, map[string]any{"db": SystemDatabase, "csl": ".show version"}) {
		t.Errorf("sent %v", body)
	}
	if first.URL.String() != kustofake.Engine+"/v1/rest/mgmt" || first.Method != http.MethodPost {
		t.Errorf("sent to %s %s", first.Method, first.URL)
	}
	if first.Header.Get("Authorization") != "" {
		t.Error("the emulator needs no sign-in, and was sent one")
	}
}

func TestAnEmulatorThatIsNotRunningSaysHowToStartOne(t *testing.T) {
	found, transport := emulatorOver(t, func(*http.Request) httpfake.Reply {
		return httpfake.Reply{Err: errors.New("connection refused")}
	})
	_, err := found.Version(context.Background())
	if !errs.Is(err, errs.API) || !strings.HasSuffix(err.Error(), "is the Kusto emulator running?") {
		t.Fatalf("said %v", err)
	}
	if !strings.HasPrefix(err.Error(), "Kusto emulator: POST /v1/rest/mgmt failed") {
		t.Errorf("said %v", err)
	}
	if errs.HintOf(err) != StartHint {
		t.Errorf("hint %q", errs.HintOf(err))
	}
	// One attempt: a load must never be sent twice.
	if len(transport.Seen()) != 1 {
		t.Errorf("%d requests", len(transport.Seen()))
	}
}

func TestAnEmulatorThatAnswersWithAnErrorIsReportedAsItIs(t *testing.T) {
	found, _ := emulatorOver(t, func(*http.Request) httpfake.Reply {
		return kustofake.KustoError("SEM0100", "no such table")
	})
	_, err := found.Version(context.Background())
	failure := errs.As(err)
	if failure == nil || failure.Code != "SEM0100" || failure.Status != 400 || failure.Hint == StartHint {
		t.Fatalf("said %+v", failure)
	}
	if want := "Kusto emulator: HTTP 400 SEM0100: no such table"; failure.Message != want {
		t.Errorf("said %q, want %q", failure.Message, want)
	}
}

func TestAnInterruptedRunIsNotAnEmulatorThatIsNotRunning(t *testing.T) {
	found, _ := emulatorOver(t, interruptible(kustofake.New(nil).Handler))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := found.Version(ctx); !errors.Is(err, context.Canceled) || errs.As(err) != nil {
		t.Errorf("said %v", err)
	}
}

func TestAFailedCommandIsNotSentAgain(t *testing.T) {
	found, transport := emulatorOver(t, func(*http.Request) httpfake.Reply {
		return httpfake.Status(http.StatusServiceUnavailable, map[string]any{})
	})
	_, err := found.Command(context.Background(), ".clear table T data", "db1")
	if failure := errs.As(err); failure == nil || failure.Status != http.StatusServiceUnavailable {
		t.Fatalf("said %v", err)
	}
	if len(transport.Seen()) != 1 {
		t.Errorf("%d requests", len(transport.Seen()))
	}
}

func TestAQueryGoesToTheQueryEndpointAndItsFirstTableIsRead(t *testing.T) {
	found, transport := emulatorOver(t, func(request *http.Request) httpfake.Reply {
		first := map[string]any{
			"TableName": "Table_0",
			"Columns":   []any{map[string]any{"ColumnName": "a"}, map[string]any{"ColumnName": "b"}, "not a column"},
			"Rows":      []any{[]any{1, "x"}, []any{2, "y"}, "not a row"},
		}
		second := map[string]any{"TableName": "Table_1", "Columns": []any{}, "Rows": []any{}}
		return httpfake.JSON(map[string]any{"Tables": []any{first, second}})
	})
	answered, err := found.Query(context.Background(), "T | take 2", "db1")
	if err != nil {
		t.Fatal(err)
	}
	seen := transport.Seen()[0]
	if seen.URL.String() != kustofake.Engine+"/v1/rest/query" {
		t.Errorf("sent to %s", seen.URL)
	}
	if body := sent(t, seen); !reflect.DeepEqual(body, map[string]any{"db": "db1", "csl": "T | take 2"}) {
		t.Errorf("sent %v", body)
	}
	if !reflect.DeepEqual(answered.Columns, []string{"a", "b", ""}) {
		t.Errorf("columns %v", answered.Columns)
	}
	if want := [][]any{{json.Number("1"), "x"}, {json.Number("2"), "y"}}; !reflect.DeepEqual(answered.Rows, want) {
		t.Errorf("rows %v", answered.Rows)
	}
}

func TestAColumnsKustoTypeIsReadWhenTheEngineGivesThemAll(t *testing.T) {
	columns := []any{
		map[string]any{"ColumnName": "a", "DataType": "Int64", "ColumnType": "long"},
		map[string]any{"ColumnName": "b", "DataType": "String", "ColumnType": "string"},
	}
	found, _ := emulatorOver(t, func(*http.Request) httpfake.Reply {
		return httpfake.JSON(map[string]any{"Tables": []any{map[string]any{"Columns": columns, "Rows": []any{}}}})
	})
	for _, want := range [][]string{{"long", "string"}, nil} {
		answered, err := found.Query(context.Background(), "T", "db1")
		if err != nil || !reflect.DeepEqual(answered.Types, want) {
			t.Errorf("types %v, %v, want %v", answered.Types, err, want)
		}
		delete(columns[1].(map[string]any), "ColumnType")
	}
}

func TestAnAnswerWithNoTablesIsAnEmptyResult(t *testing.T) {
	for name, body := range map[string]map[string]any{
		"nothing":     {},
		"no-tables":   {"Tables": []any{}},
		"not-a-list":  {"Tables": "none"},
		"not-a-table": {"Tables": []any{"none"}},
	} {
		t.Run(name, func(t *testing.T) {
			found, _ := emulatorOver(t, func(*http.Request) httpfake.Reply { return httpfake.JSON(body) })
			answered, err := found.Command(context.Background(), ".show version", SystemDatabase)
			if err != nil || len(answered.Columns) != 0 || len(answered.Rows) != 0 {
				t.Errorf("answered %+v, %v", answered, err)
			}
			if answered.Columns == nil || answered.Rows == nil {
				t.Error("an empty result is empty lists, not none")
			}
			if version, err := found.Version(context.Background()); err != nil || version != "" {
				t.Errorf("version %q, %v", version, err)
			}
		})
	}
}

func TestAVersionWithFewerValuesThanColumnsIsRead(t *testing.T) {
	found, _ := emulatorOver(t, func(*http.Request) httpfake.Reply {
		return kustofake.Result([]string{"ProductVersion", "ProductVersion", "Extra"}, [][]any{{"1", "2"}})
	})
	if version, err := found.Version(context.Background()); err != nil || version != "2" {
		t.Errorf("version %q, %v", version, err)
	}
}

func TestAScratchDatabaseIsMadeAndDroppedEvenWhenTheBlockFails(t *testing.T) {
	kusto := kustofake.New(nil)
	found, _ := emulatorOver(t, kusto.Handler)
	failed := errors.New("the run failed")
	var names []string
	err := found.ScratchDatabase(context.Background(), func(database string) error {
		names = append(names, database)
		return failed
	})
	if !errors.Is(err, failed) || len(names) != 1 {
		t.Fatalf("said %v, with %v", err, names)
	}
	name := names[0]
	if prefix := strings.ReplaceAll(brand.Command, "-", "_") + "_"; !strings.HasPrefix(name, prefix) || len(name) != len(prefix)+12 {
		t.Errorf("the database is named %s", name)
	}
	if checkName(name, "database", "x") != nil {
		t.Errorf("%s is not a name Kusto takes without quoting", name)
	}
	want := []kustofake.Call{
		{Database: SystemDatabase, Text: ".create database " + name + " volatile"},
		{Database: SystemDatabase, Text: ".drop database " + name},
	}
	if !reflect.DeepEqual(kusto.Commands, want) {
		t.Errorf("commands %v", kusto.Commands)
	}
}

func TestAScratchDatabaseIsDroppedWhenTheBlockPanicsOrIsInterrupted(t *testing.T) {
	kusto := kustofake.New(nil)
	found, _ := emulatorOver(t, interruptible(kusto.Handler))
	func() {
		defer func() { _ = recover() }()
		_ = found.ScratchDatabase(context.Background(), func(string) error { panic("the run broke") })
	}()
	if len(kusto.Commands) != 2 || !strings.HasPrefix(kusto.Commands[1].Text, ".drop database ") {
		t.Errorf("after a panic: %v", kusto.Commands)
	}
	ctx, cancel := context.WithCancel(context.Background())
	err := found.ScratchDatabase(ctx, func(string) error {
		cancel()
		return ctx.Err()
	})
	if !errors.Is(err, context.Canceled) || len(kusto.Commands) != 4 || !strings.HasPrefix(kusto.Commands[3].Text, ".drop database ") {
		t.Errorf("after an interruption: %v, %v", err, kusto.Commands)
	}
}

func TestAScratchDatabaseThatCannotBeMadeRunsNothing(t *testing.T) {
	kusto := kustofake.New(nil)
	kusto.Refuse(".create database", kustofake.KustoError("Internal", "full"))
	found, _ := emulatorOver(t, kusto.Handler)
	err := found.ScratchDatabase(context.Background(), func(string) error {
		t.Error("the block ran")
		return nil
	})
	if failure := errs.As(err); failure == nil || failure.Code != "Internal" || len(kusto.Commands) != 1 {
		t.Errorf("said %v, after %v", err, kusto.Commands)
	}
}

func TestAScratchDatabaseThatCannotBeDroppedIsOnlyWarnedOf(t *testing.T) {
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	defer slog.SetDefault(previous)
	kusto := kustofake.New(nil)
	kusto.Refuse(".drop database", kustofake.KustoError("Internal", "busy"))
	found, _ := emulatorOver(t, kusto.Handler)
	name := ""
	err := found.ScratchDatabase(context.Background(), func(database string) error {
		name = database
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "could not drop the scratch database " + name + ": Kusto emulator: HTTP 400 Internal: busy"
	if !strings.Contains(logged.String(), want) || !strings.Contains(logged.String(), "level=WARN") {
		t.Errorf("logged %s", logged.String())
	}
}

func TestEachScratchDatabaseHasANameOfItsOwn(t *testing.T) {
	found, _ := emulatorOver(t, kustofake.New(nil).Handler)
	err := found.ScratchDatabase(context.Background(), func(first string) error {
		return found.ScratchDatabase(context.Background(), func(second string) error {
			if first == second {
				t.Errorf("both are named %s", first)
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}
