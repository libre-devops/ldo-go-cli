package secretcommand

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/commandfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

const onWindows = runtime.GOOS == "windows"

// quick waits for nothing for long.
var quick = &waits{limit: 20 * time.Second, tell: 10 * time.Second, moment: 200 * time.Millisecond}

// asTool is the first argument that makes this test program the tool itself, reading a command
// that a profile gives: what a test of the terminal needs a program of its own for.
const asTool = "as-the-tool"

func TestMain(m *testing.M) {
	if len(os.Args) < 3 || os.Args[1] != asTool {
		os.Exit(m.Run())
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	secret, err := Runner{Context: ctx, waits: quick}.Read(Command{Setting: "token_command", Words: os.Args[3:], Config: os.Args[2]})
	stop()
	left, _ := io.ReadAll(os.Stdin)
	fmt.Printf("%q %v %q\n", secret, err, left)
}

// toolReading is the tool as a program of its own, which reads the command that words are.
func toolReading(t *testing.T, words []string) *exec.Cmd {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exec.Command(program, append([]string{asTool, commandfake.OwnConfig(t, "")}, words...)...)
}

// command is words as a profile's password_command, in your own config file.
func command(t *testing.T, words ...string) Command {
	t.Helper()
	return Command{Setting: "password_command", Words: words, Config: commandfake.OwnConfig(t, "")}
}

// gives is the secret that a command which must give one does.
func gives(t *testing.T, words ...string) string {
	t.Helper()
	secret, err := Runner{waits: quick}.Read(command(t, words...))
	if err != nil {
		t.Fatalf("%v (%s)", err, errs.HintOf(err))
	}
	return secret
}

// refusal is all that a person sees of why a command gives no secret.
func refusal(t *testing.T, runner Runner, kind errs.Kind, asked Command) string {
	t.Helper()
	secret, err := runner.Read(asked)
	if secret != "" || !errs.Is(err, kind) {
		t.Fatalf("%q %v", secret, err)
	}
	return err.Error() + " " + errs.HintOf(err)
}

func holds(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%q is not in: %s", part, text)
		}
	}
}

func holdsNone(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if strings.Contains(text, part) {
			t.Errorf("%q is in: %s", part, text)
		}
	}
}

// lockedBuffer is a buffer that something still running may write to while it is read.
type lockedBuffer struct {
	lock sync.Mutex
	text bytes.Buffer
}

func (s *lockedBuffer) Write(part []byte) (int, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	return s.text.Write(part)
}

func (s *lockedBuffer) String() string {
	s.lock.Lock()
	defer s.lock.Unlock()
	return s.text.String()
}

// capturing is what the standard error and the log get while do runs.
func capturing(t *testing.T, do func()) (stderr, logged string) {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	var log lockedBuffer
	before, logger := os.Stderr, slog.Default()
	os.Stderr = file
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer func() {
		os.Stderr = before
		slog.SetDefault(logger)
	}()
	do()
	file.Close()
	data, _ := os.ReadFile(file.Name())
	return string(data), log.String()
}

func casesOf(t *testing.T, kind string) []yamltext.Ordered {
	t.Helper()
	var found []yamltext.Ordered
	for _, shared := range sharedcases.Cases(t, "secret-command") {
		if sharedcases.Text(shared, "kind") == kind {
			found = append(found, shared)
		}
	}
	if len(found) < 8 {
		t.Fatalf("only %d cases are %s", len(found), kind)
	}
	return found
}

// What it prints ------------------------------------------------------------------------

func TestAllThatIsPrintedButTheLineEndingIsTheSecret(t *testing.T) {
	for _, shared := range casesOf(t, "printed") {
		data, err := hex.DecodeString(sharedcases.Text(shared, "printed"))
		if err != nil {
			t.Fatal(err)
		}
		secret, err := secretIn(data)
		if want, _ := shared.Get("secret"); want != nil {
			if err != nil || secret != want {
				t.Errorf("%s: %q %v", sharedcases.Name(shared), secret, err)
			}
		} else if err == nil || secret != "" || err.Error() != sharedcases.Text(shared, "why") {
			t.Errorf("%s: %q %v", sharedcases.Name(shared), secret, err)
		}
	}
}

func TestTheSecretComesBackAsItWasPrinted(t *testing.T) {
	for _, secret := range []string{"p4ss word", "  p£ss 密 ", "\"x\" 'y' `z` $HOME %PATH% \\"} {
		if got := gives(t, commandfake.Printing(t, secret)...); got != secret {
			t.Errorf("%q came back as %q", secret, got)
		}
	}
}

func TestTheProgramGetsEachWordAsItIsWithNoShellToReadThem(t *testing.T) {
	for _, words := range [][]string{
		{"plain", "with space", ""},
		{`a "quoted" word`, "it's", `back\slash\`, `both\"`},
		{"$HOME", "%PATH%", "a&b|c<d>e^f(g)!h", "*", "~", "`ls`", "$(ls)", ";ls", "a\nb"},
		{"p£ss 密", "--option=x y"},
	} {
		if got := gives(t, commandfake.Words(t, "words", words...)...); got != fmt.Sprintf("%+q", words) {
			t.Errorf("%q came as %s", words, got)
		}
	}
}

func TestWhatIsNotASecretIsRefusedAndNeverRepeated(t *testing.T) {
	said := refusal(t, Runner{}, errs.Auth, command(t, commandfake.Printing(t, "s3cret\nuser: ana")...))
	holds(t, said, "is not taken for a secret: it is more than one line",
		"password_command must print the secret and nothing else, on one line")
	holdsNone(t, said, "s3cret", "ana")
}

func TestACommandThatFailsGivesNoSecretWhateverItPrinted(t *testing.T) {
	var said string
	shown, _ := capturing(t, func() {
		said = refusal(t, Runner{}, errs.Auth, command(t, commandfake.Words(t, "fail", "3", "s3cret", "the vault is locked")...))
	})
	holds(t, said, "ended with exit code 3, so password_command gave no secret", "check that it works by itself")
	holdsNone(t, said, "s3cret", "commandfake") // nor its arguments, which can say where a secret is
	// What it says of itself is for the person, as it says it.
	if strings.TrimSpace(shown) != "the vault is locked" {
		t.Errorf("%q", shown)
	}
}

func TestMoreThanASecretCanBeIsRefused(t *testing.T) {
	if got := gives(t, commandfake.Words(t, "flood", strconv.Itoa(SizeLimit))...); len(got) != SizeLimit {
		t.Error(len(got))
	}
	holds(t, refusal(t, Runner{}, errs.Auth, command(t, commandfake.Words(t, "flood", strconv.Itoa(SizeLimit+1))...)), "it is too long")
}

func TestACommandThatNeverStopsPrintingIsStopped(t *testing.T) {
	started := time.Now()
	holds(t, refusal(t, Runner{waits: quick}, errs.Auth, command(t, commandfake.Words(t, "flood", "0")...)), "it is too long")
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("it took %s", took)
	}
}

// How it is run -------------------------------------------------------------------------

func TestItHasATimeLimitAndIsStoppedAtTheEndOfIt(t *testing.T) {
	short := &waits{limit: 1500 * time.Millisecond, tell: 200 * time.Millisecond, moment: 200 * time.Millisecond}
	file := filepath.Join(t.TempDir(), "still-there")
	started := time.Now()
	var said string
	_, logged := capturing(t, func() {
		said = refusal(t, Runner{waits: short}, errs.Auth, command(t, commandfake.Words(t, "touch", file, "4000")...))
	})
	holds(t, said, "did not end in 1.5 seconds, so password_command gave no secret", "to see what it waits for")
	if took := time.Since(started); took > 3500*time.Millisecond {
		t.Errorf("it took %s", took)
	}
	if strings.Count(logged, "waiting for ") != 1 || !strings.Contains(logged, ", which password_command runs") {
		t.Error(logged)
	}
	time.Sleep(time.Until(started.Add(4500 * time.Millisecond)))
	if _, err := os.Stat(file); err == nil {
		t.Error("it was still running")
	}
}

func TestSomethingItLeavesRunningIsNotWaitedFor(t *testing.T) {
	// As a password manager may start its own service, which holds the output open.
	started := time.Now()
	if got := gives(t, commandfake.Words(t, "leave", filepath.Join(t.TempDir(), "left"))...); got != "s3cret" {
		t.Error(got)
	}
	if took := time.Since(started); took > 3*time.Second {
		t.Errorf("it took %s", took)
	}
	time.Sleep(time.Until(started.Add(4500 * time.Millisecond))) // it is gone before its folder is
}

func TestWhatIsPipedInToThisToolIsNotTheCommandsToRead(t *testing.T) {
	// Such as a list of devices.
	tool := toolReading(t, commandfake.Words(t, "stdin"))
	tool.Stdin = strings.NewReader("web01\n")
	out, err := tool.CombinedOutput()
	if err != nil || string(out) != `"\"\"" <nil> "web01\n"`+"\n" {
		t.Errorf("%s %v", out, err)
	}
}

func TestItsEnvironmentIsThisToolsOwnWithTheConfigFilesProxy(t *testing.T) {
	t.Setenv("OP_ACCOUNT", "work")
	runner := Runner{Env: func() []string { return []string{"HTTPS_PROXY=http://proxy.example:3128"} }}
	got, err := runner.Read(command(t, commandfake.Words(t, "env", "OP_ACCOUNT", "HTTPS_PROXY", "LDO_SECRET_COMMAND")...))
	if err != nil || got != `["work" "http://proxy.example:3128" "1"]` {
		t.Errorf("%s %v", got, err)
	}
}

func TestACommandThatNeedsAnotherIsNotRunOrItCouldGoRoundForEver(t *testing.T) {
	t.Setenv("LDO_SECRET_COMMAND", "1")
	words, ran := commandfake.Touching(t)
	holds(t, refusal(t, Runner{}, errs.Auth, command(t, words...)), "already inside a command like it", "in the keychain")
	if _, err := os.Stat(ran); err == nil {
		t.Error("it was run")
	}
}

func TestOnlyTheProgramsNameIsLogged(t *testing.T) {
	words := append(commandfake.Printing(t, "s3cret"), "op://Work/ServiceNow")
	_, logged := capturing(t, func() { gives(t, words...) })
	holds(t, logged, "running "+filepath.Base(words[0])+" for password_command")
	holdsNone(t, logged, "s3cret", "op://", "commandfake", words[2])
}

func TestAPersonWhoStopsTheRunIsToldNothingOfTheCommand(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	file := filepath.Join(t.TempDir(), "started")
	go func() {
		for _, err := os.Stat(file); err != nil && ctx.Err() == nil; _, err = os.Stat(file) {
			time.Sleep(5 * time.Millisecond)
		}
		stop()
	}()
	started := time.Now()
	secret, err := Runner{Context: ctx, waits: quick}.Read(command(t, commandfake.Words(t, "wait", file, "")...))
	if secret != "" || err != context.Canceled { //nolint:errorlint // it is that error, and nothing around it
		t.Errorf("%q %v", secret, err)
	}
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("it took %s", took)
	}
}

// Which program it is -------------------------------------------------------------------

func TestOnlyYourOwnConfigFileCanNameACommand(t *testing.T) {
	words, ran := commandfake.Touching(t)
	asked := command(t, words...)
	other := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	asked.Config = other
	holds(t, refusal(t, Runner{}, errs.Config, asked), "only run from your own config file", other)
	asked.Config = ""
	refusal(t, Runner{}, errs.Config, asked)
	if _, err := os.Stat(ran); err == nil {
		t.Error("it was run")
	}
}

func TestAProgramInTheCurrentFolderIsNotRun(t *testing.T) {
	folder := t.TempDir()
	name, text := "op", "#!/bin/sh\necho s3cret\n"
	if onWindows {
		name, text = "op.cmd", "@echo s3cret\r\n"
	}
	planted := filepath.Join(folder, name)
	if err := os.WriteFile(planted, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(planted, 0o755); err != nil {
		t.Fatal(err)
	}
	before, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(folder)
	path := os.Getenv("PATH")
	t.Setenv("PATH", strings.Join([]string{"", ".", filepath.Join(folder, "bin")}, string(os.PathListSeparator)))
	holds(t, refusal(t, Runner{}, errs.Config, command(t, "op")), "the program that password_command starts with was not found")
	for _, relative := range []string{"." + string(filepath.Separator) + name, filepath.Join("..", filepath.Base(folder), "op")} {
		holds(t, refusal(t, Runner{}, errs.Config, command(t, relative)), "must start with a program's name, or its full path")
	}
	t.Setenv("PATH", path)
	if got := gives(t, planted); got != "s3cret" { // you said which
		t.Error(got)
	}
	t.Chdir(before) // Windows does not remove a folder that is in use
}

func TestTheFirstWordIsNotRepeatedSinceItMayBeTheSecret(t *testing.T) {
	for _, first := range []string{"hunter2", "~/bin/op", "$HOME/bin/op", "/opt/hunter2"} {
		asked := command(t, first, "read")
		holdsNone(t, refusal(t, Runner{}, errs.Config, asked), first)
		holdsNone(t, fmt.Sprintf("%v %+v %#v %v", asked, asked, asked, &asked), first)
	}
}

// Batch files, which Windows gives to cmd.exe ---------------------------------------------

func TestABatchFileGetsOnlyWordsThatCmdLeavesAlone(t *testing.T) {
	for _, shared := range casesOf(t, "batch") {
		listed, _ := shared.Get("words")
		var words []string
		for _, word := range listed.([]any) {
			words = append(words, word.(string))
		}
		line, err := batchCommandLine(sharedcases.Text(shared, "program"), words)
		if want, _ := shared.Get("line"); want != nil {
			if err != nil || line != want {
				t.Errorf("%s: %s %v", sharedcases.Name(shared), line, err)
			}
		} else if err == nil || err.Error() != `Windows runs az.cmd through cmd.exe, which can change " % ! ^ and line breaks in a word` {
			t.Errorf("%s: %s %v", sharedcases.Name(shared), line, err)
		}
	}
}
