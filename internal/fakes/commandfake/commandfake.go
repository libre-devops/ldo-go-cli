// Package commandfake is commands that print a secret, run for real on every system, and the
// config file that may name one.
//
// The program is the test itself: started with one of this package's actions as its first
// argument, a test program that imports this package does that and ends, before any test.
package commandfake

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/configpath"
)

// prefix starts an action, so that nothing go test passes can be taken for one.
const prefix = "commandfake:"

// actions are what a command can do, each with the arguments after its name.
var actions = map[string]func(args []string){
	// print writes bytes, given in hexadecimal so that it is no test of the arguments.
	"print": func(args []string) {
		data, _ := hex.DecodeString(args[0])
		_, _ = os.Stdout.Write(data)
	},
	// words writes its arguments, as they came.
	"words": func(args []string) { fmt.Printf("%+q\n", args) },
	// fail writes to both streams, and ends with an exit code.
	"fail": func(args []string) {
		fmt.Println(args[1])
		fmt.Fprintln(os.Stderr, args[2])
		code, _ := strconv.Atoi(args[0])
		os.Exit(code)
	},
	// flood writes so many bytes, or never stops when that is 0.
	"flood": func(args []string) {
		count, _ := strconv.Atoi(args[0])
		if count > 0 {
			fmt.Print(strings.Repeat("x", count))
			return
		}
		for line := strings.Repeat("x", 1000); ; {
			if _, err := fmt.Println(line); err != nil {
				time.Sleep(time.Minute) // it does not stop for that
			}
		}
	},
	// touch makes a file, which shows that it was run, after so many milliseconds.
	"touch": func(args []string) {
		wait, _ := strconv.Atoi(args[1])
		time.Sleep(time.Duration(wait) * time.Millisecond)
		_ = os.WriteFile(args[0], nil, 0o600)
		fmt.Println("touched")
	},
	// leave starts a program that holds the output open, and ends before it.
	"leave": func(args []string) {
		left := exec.Command(os.Args[0], prefix+"touch", args[0], "4000")
		left.Stdout = os.Stdout
		_ = left.Start()
		fmt.Println("s3cret")
	},
	// ask asks on the terminal, and writes the answer.
	"ask": func([]string) {
		fmt.Fprint(os.Stderr, "PIN: ")
		var answer string
		_, _ = fmt.Scanln(&answer)
		fmt.Println(answer)
	},
	// stdin writes what there is to read.
	"stdin": func([]string) {
		data, _ := io.ReadAll(os.Stdin)
		fmt.Printf("%q\n", data)
	},
	// env writes environment variables.
	"env": func(args []string) {
		values := make([]string, len(args))
		for index, name := range args {
			values[index] = os.Getenv(name)
		}
		fmt.Printf("%q\n", values)
	},
	// wait says that it is there, in a file with its process id, and waits: past a Ctrl+C when
	// it is a stubborn one.
	"wait": func(args []string) {
		if args[1] == "stubborn" {
			signal.Ignore(os.Interrupt)
		}
		_ = os.WriteFile(args[0]+".new", []byte(strconv.Itoa(os.Getpid())), 0o600)
		_ = os.Rename(args[0]+".new", args[0])
		time.Sleep(20 * time.Second)
	},
}

func init() {
	if len(os.Args) < 2 || !strings.HasPrefix(os.Args[1], prefix) {
		return
	}
	actions[strings.TrimPrefix(os.Args[1], prefix)](os.Args[2:])
	os.Exit(0)
}

// Words is a command that does action with args.
func Words(t testing.TB, action string, args ...string) []string {
	t.Helper()
	if actions[action] == nil {
		t.Fatalf("a command cannot %s", action)
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return append([]string{program, prefix + action}, args...)
}

// Printing is a command that prints text and a line ending.
func Printing(t testing.TB, text string) []string {
	t.Helper()
	return Words(t, "print", hex.EncodeToString([]byte(text+"\n")))
}

// Touching is a command that makes a file, and that file, which is there once it was run.
func Touching(t testing.TB) (words []string, file string) {
	t.Helper()
	file = filepath.Join(t.TempDir(), "ran")
	return Words(t, "touch", file, "0"), file
}

// TOML is words as a config file has them.
func TOML(words []string) string {
	text, _ := json.Marshal(words) // which is TOML too
	return string(text)
}

// OwnConfig is text as your own config file, whose usual place is a folder of this test's.
func OwnConfig(t testing.TB, text string) string {
	t.Helper()
	folder := t.TempDir()
	t.Setenv(brand.ConfigEnv, "")
	t.Setenv("XDG_CONFIG_HOME", folder)
	t.Setenv("APPDATA", folder)
	path := configpath.Own()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
