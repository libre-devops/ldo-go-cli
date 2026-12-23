package detections

// The Kusto emulator: Microsoft's Kusto engine in a container, for running KQL offline.
//
// This tool reads and never changes a tenant. The emulator is the one engine it writes
// to, and only one on this machine: each run makes a scratch database there and drops it
// at the end, so whatever else the emulator holds is left alone. Start it with Docker or
// Podman, which accepts Microsoft's licence for it (ACCEPT_EULA=Y):
//
//	docker run -d -e ACCEPT_EULA=Y -p 8080:8080 \
//	    mcr.microsoft.com/azuredataexplorer/kustainer-linux:latest
//
// So:
//
//	emulator, err := NewKustoEmulator(DefaultEngine, nil)
//	err = emulator.ScratchDatabase(ctx, func(database string) error {
//		_, err := emulator.Command(ctx, ".create table T (Timestamp: datetime)", database)
//		result, err := emulator.Query(ctx, "T | count", database)
//		...
//	})

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/fields"
	"github.com/libre-devops/ldo-go-cli/internal/core/httpx"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

const (
	// EmulatorImage is the container image Microsoft publishes the emulator as.
	EmulatorImage = "mcr.microsoft.com/azuredataexplorer/kustainer-linux:latest"
	// DefaultEngine is where the emulator answers when it is started as StartHint says.
	DefaultEngine = "http://localhost:8080"
	// SystemDatabase is the database every Kusto engine has, where databases are made and
	// dropped.
	SystemDatabase = "NetDefaultDB"
	// StartHint is how to start the emulator.
	StartHint = "start the Kusto emulator on this machine, which accepts Microsoft's licence for it: " +
		"docker run -d -e ACCEPT_EULA=Y -p 8080:8080 " + EmulatorImage

	emulatorName = "Kusto emulator"
	// A query over a run's rows answers at once; a slow one is a slow machine starting up.
	emulatorTimeout = 120 * time.Second
)

// Result is what a query or command answered: its first table's column names and rows
// (each value in core/value's shape), and the Kusto type of each column (long, datetime
// ...) when the engine gives them all.
type Result struct {
	Columns []string
	Rows    [][]any
	Types   []string
}

// KustoEmulator is a Kusto emulator on this machine, reached over its REST API, which
// needs no sign-in.
type KustoEmulator struct {
	API *httpx.Client
}

// NewKustoEmulator is a client for the emulator at engine: an Input error for an address
// that is not this machine's, since the tests make and drop a database there. client sends
// the requests; nil is a client of its own.
func NewKustoEmulator(engine string, client *http.Client) (*KustoEmulator, error) {
	if !isLoopback(engine) {
		return nil, errs.Inputf("%s is not on this machine: the tests run only in a Kusto emulator here", engine).
			WithHint("%s", StartHint)
	}
	// One attempt: a command that loads rows is not safe to send twice, and an emulator on
	// this machine that does not answer will not answer a moment later either.
	api, err := httpx.New(httpx.Options{
		BaseURL:     engine,
		Name:        emulatorName,
		HTTPClient:  client,
		AllowHTTP:   true,
		MaxAttempts: 1,
		Timeout:     emulatorTimeout,
	})
	if err != nil {
		return nil, err
	}
	return &KustoEmulator{API: api}, nil
}

// Version is the engine's version: the first call of a run, so that an emulator which is
// not running is said to be, with how to start it.
func (e *KustoEmulator) Version(ctx context.Context) (string, error) {
	result, err := e.Command(ctx, ".show version", SystemDatabase)
	if failure := errs.As(err); failure != nil && failure.Kind == errs.API && failure.Status == 0 {
		return "", errs.APIf("%s: is the Kusto emulator running?", failure.Message).WithHint("%s", StartHint)
	}
	if err != nil {
		return "", err
	}
	row := fields.Object{}
	if len(result.Rows) > 0 {
		for index, column := range result.Columns[:min(len(result.Columns), len(result.Rows[0]))] {
			row[column] = result.Rows[0][index]
		}
	}
	return fields.Text(row, "ProductVersion"), nil
}

// Command runs a management command (one starting with a dot) in database: SystemDatabase
// for one that is about the engine or its databases.
func (e *KustoEmulator) Command(ctx context.Context, text, database string) (Result, error) {
	return e.run(ctx, "/v1/rest/mgmt", text, database)
}

// Query runs a query in database and returns its first table.
func (e *KustoEmulator) Query(ctx context.Context, text, database string) (Result, error) {
	return e.run(ctx, "/v1/rest/query", text, database)
}

func (e *KustoEmulator) run(ctx context.Context, path, text, database string) (Result, error) {
	body, err := e.API.Exact(ctx, http.MethodPost, path, httpx.Call{JSON: map[string]any{"db": database, "csl": text}})
	if err != nil {
		return Result{}, err
	}
	return resultOf(body), nil
}

// ScratchDatabase makes a database of this run's own, held in memory, calls run with its
// name, and drops it when run returns, whether or not it failed (or panicked): the error
// is run's, or the engine's when the database could not be made. A database that cannot
// be dropped is only warned of, since the run's own outcome matters more, and the emulator
// forgets it on restart.
func (e *KustoEmulator) ScratchDatabase(ctx context.Context, run func(database string) error) error {
	name := scratchName()
	if _, err := e.Command(ctx, ".create database "+name+" volatile", SystemDatabase); err != nil {
		return err
	}
	defer e.drop(ctx, name)
	return run(name)
}

// drop drops the scratch database name. A run that was interrupted still drops its own,
// so the context's values are kept and its cancelling is not.
func (e *KustoEmulator) drop(ctx context.Context, name string) {
	if _, err := e.Command(context.WithoutCancel(ctx), ".drop database "+name, SystemDatabase); err != nil {
		slog.Warn(fmt.Sprintf("could not drop the scratch database %s: %v", name, err))
	}
}

// scratchName is a name no other run has: the command's, and twelve random hexadecimal
// digits. Kusto takes a name without quoting only when it is letters, digits and _, so
// anything else in the command's name (a hyphen, say) is written as a _.
func scratchName() string {
	prefix := strings.Map(func(char rune) rune {
		if isNameChar(char) {
			return char
		}
		return '_'
	}, brand.Command)
	random := make([]byte, 6)
	// crypto/rand.Read never fails: it panics rather than hand back weak bytes.
	_, _ = rand.Read(random)
	return prefix + "_" + hex.EncodeToString(random)
}

// isLoopback reports whether the address engine is this machine's: localhost, or a
// loopback address (127.0.0.1, ::1).
func isLoopback(engine string) bool {
	parsed, err := url.Parse(engine)
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "localhost" {
		return true
	}
	address, err := netip.ParseAddr(host)
	return err == nil && address.IsLoopback()
}

// resultOf is the first table of an answer's body, and an empty result when it has none.
func resultOf(body yamltext.Ordered) Result {
	var first yamltext.Ordered
	if tables, _ := valueOf(body, "Tables").([]any); len(tables) > 0 {
		first = mapping(tables[0])
	}
	result := Result{Columns: []string{}, Rows: [][]any{}}
	typed := true
	columns, _ := valueOf(first, "Columns").([]any)
	for _, item := range columns {
		column := mapping(item)
		kind := fields.String(valueOf(column, "ColumnType"))
		result.Columns = append(result.Columns, fields.String(valueOf(column, "ColumnName")))
		result.Types = append(result.Types, kind)
		typed = typed && kind != ""
	}
	if !typed {
		result.Types = nil
	}
	rows, _ := valueOf(first, "Rows").([]any)
	for _, row := range rows {
		if values, isRow := row.([]any); isRow {
			result.Rows = append(result.Rows, values)
		}
	}
	return result
}
