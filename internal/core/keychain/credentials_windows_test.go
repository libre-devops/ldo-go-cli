package keychain

import (
	"bufio"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var lock = `Local\` + Service + "-keychain"

// TestMain is also what another program would do meanwhile: this one again, told by a variable
// what to do. "hold" is to keep the lock until it is stopped, and "change <name>" to save one,
// and to remove it again when the name ends in an odd number.
func TestMain(m *testing.M) {
	switch act, name, _ := strings.Cut(os.Getenv("LDO_TEST_ACT"), " "); act {
	case "hold":
		systemCredentials{}.Turn(lock)
		_, _ = os.Stdout.WriteString("held\n")
		time.Sleep(time.Minute)
	case "change":
		store := Open(Options{})
		if err := store.Save(name, "kept"); err != nil {
			os.Exit(3)
		}
		if strings.ContainsAny(name[len(name)-1:], "13579") {
			if removed, err := store.Delete(name); err != nil || !removed {
				os.Exit(4)
			}
		}
	default:
		os.Exit(m.Run())
	}
}

// another is this program again, to do what act says.
func another(t *testing.T, act string) *exec.Cmd {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(program)
	command.Env = append(os.Environ(), "LDO_TEST_ACT="+act)
	return command
}

func TestAChangeWaitsForAnotherProgramAndNoLongerWhenThatIsKilled(t *testing.T) {
	kept, name := entry(t)
	holder := another(t, "hold")
	said, err := holder.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Wait() }()
	defer func() { _ = holder.Process.Kill() }()
	if line, err := bufio.NewReader(said).ReadString('\n'); line != "held\n" {
		t.Fatalf("%q %v", line, err)
	}
	saved := make(chan error, 1)
	go func() { saved <- kept.Save(name, "p4ss") }()
	select {
	case err := <-saved:
		t.Fatalf("it did not wait: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if _, found, err := kept.Load(name); found || err != nil { // reading does not wait
		t.Errorf("changed meanwhile: %v %v", found, err)
	}
	_ = holder.Process.Kill()
	select {
	case err := <-saved:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("it still waits")
	}
	loads(t, kept, name, "p4ss")
}

func TestALockThatNobodyGivesBackIsDoneWithout(t *testing.T) {
	before := turnWait
	turnWait = 50
	defer func() { turnWait = before }()
	kept, name := entry(t)
	done := make(chan error)
	release := systemCredentials{}.Turn(lock)
	defer release()
	go func() { done <- kept.Save(name, "p4ss") }()
	if err := <-done; err != nil {
		t.Error(err)
	}
	loads(t, kept, name, "p4ss")
}

func TestWindowsKeepsWhatSeveralProgramsChangeAtOnce(t *testing.T) {
	kept, name := entry(t)
	const count, workers = 120, 6
	commands, jobs := make([]*exec.Cmd, count), make(chan int)
	for at := range count {
		commands[at] = another(t, "change "+name+"-"+strconv.Itoa(at))
	}
	var team sync.WaitGroup
	for range workers {
		team.Go(func() {
			for at := range jobs {
				if said, err := commands[at].CombinedOutput(); err != nil {
					t.Errorf("%d: %v %s", at, err, said)
				}
			}
		})
	}
	for at := range count {
		jobs <- at
	}
	close(jobs)
	team.Wait()
	time.Sleep(500 * time.Millisecond) // one that Windows loses is there at first
	for at := range count {
		one := name + "-" + strconv.Itoa(at)
		if _, found, err := kept.Load(one); err != nil || found == (at%2 == 1) {
			t.Errorf("%d: found %v %v", at, found, err)
		}
		if _, err := kept.Delete(one); err != nil {
			t.Error(err)
		}
	}
}
