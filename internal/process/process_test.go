// Test of a program with a time limit: it has no terminal, and what it started ends with it, but for a normal end.
package process_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"cortex/internal/gittest"
	"cortex/internal/output"
	"cortex/internal/process"
)

// runs a line for the shell with a time limit
const limited = "limited"

func TestMain(m *testing.M) {
	gittest.Main(m, limited, func(p *output.Printer, arguments []string) int {
		// long enough to see whether the command goes on after an interrupt
		process.OnInterrupt(func() { time.Sleep(300 * time.Millisecond) })
		text, err := process.Command{TimeLimit: 20 * time.Second}.Output("sh", "-c", arguments[0])
		fmt.Printf("%s%v\n", text, err)
		return 0
	})
}

func TestTimeLimit(t *testing.T) {
	folder := t.TempDir()
	alive := filepath.Join(folder, "alive")
	if err := syscall.Mkfifo(alive, 0o600); err != nil {
		t.Fatal(err)
	}
	// every program of a case holds the pipe open, so reading it ends once all of them have
	reader, err := os.OpenFile(alive, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	said := func(name, want string) {
		t.Helper()
		reader.SetReadDeadline(time.Now().Add(8 * time.Second))
		if text, err := io.ReadAll(reader); string(text) != want || err != nil {
			t.Errorf("%s: what stayed said %q, %v", name, text, err)
		}
	}
	hold := "exec 9> " + alive + "; "
	for _, c := range []struct {
		name, line, want string
		failed           bool
		stayed           string
	}{
		{"what is meant to stay does, and nobody waits for it", hold + "{ sleep 4; echo stayed >&9; } & echo done", "done\n", false, "stayed\n"},
		{"the time is up", hold + "echo half; { sleep 4; echo stayed >&9; } & sleep 30", "half\n", true, ""},
	} {
		started := time.Now()
		text, err := process.Command{TimeLimit: 2 * time.Second}.Output("sh", "-c", c.line)
		if took := time.Since(started); text != c.want || (err != nil) != c.failed || took > 3500*time.Millisecond {
			t.Errorf("%s: %q, %v after %v", c.name, text, err, took)
		}
		said(c.name, c.stayed)
	}

	ready := filepath.Join(folder, "ready")
	for _, signal := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		os.Remove(ready)
		text, _, ended := gittest.Interrupt(t, func(string) bool {
			_, err := os.Stat(ready)
			return err == nil
		}, signal, limited, hold+"{ sleep 4; echo stayed >&9; } & touch "+ready+"; sleep 30")
		if !ended.Signaled() || ended.Signal() != signal || text != "" {
			t.Errorf("%v: ended with %v:\n%s", signal, ended, text)
		}
		said(signal.String(), "")
	}

	if _, err := (process.Command{TimeLimit: time.Second}).Output("no-such-program"); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("a program that isn't there: %v", err)
	}
	t.Setenv("GPG_TTY", "/dev/tty")
	if text := inTerminal(t, limited, `if read answer < "${GPG_TTY-/dev/tty}"; then echo asked; else echo "no terminal $GPG_TTY."; fi`); !strings.Contains(text, "no terminal .\r\n<nil>") {
		t.Errorf("in a terminal:\n%s", text)
	}
}
