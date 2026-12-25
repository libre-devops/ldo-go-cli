package secretcommand

import (
	"bytes"
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/commandfake"
)

func TestItCanAskAPersonOnTheTerminal(t *testing.T) {
	person, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip("there are no pseudo-terminals here")
	}
	defer person.Close()
	if err := unix.IoctlSetPointerInt(int(person.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	number, err := unix.IoctlGetInt(int(person.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	terminal, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	tool := toolReading(t, commandfake.Words(t, "ask"))
	var out, said bytes.Buffer
	tool.Stdin, tool.Stdout, tool.Stderr = terminal, &out, &said
	// The answer, then the end of what the tool itself reads.
	if _, err := person.WriteString("1234\n\x04"); err != nil {
		t.Fatal(err)
	}
	if err := tool.Run(); err != nil || out.String() != `"1234" <nil> ""`+"\n" || said.String() != "PIN: " {
		t.Errorf("%q %q %v", out.String(), said.String(), err)
	}
}
