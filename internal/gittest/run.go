// Runs a command of cortex with answers from a reader, or as a program of its own that a signal interrupts.
package gittest

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"cortex/internal/output"
)

type Command func(p *output.Printer, arguments []string) int

// the test binary is the command if it is started as "<binary> <command> <arguments>", as Interrupt does
func Main(m *testing.M, name string, run Command) {
	if len(os.Args) > 1 && os.Args[1] == name {
		p := output.New()
		// a case answers through a pipe, as a terminal would
		p.Asks = true
		os.Exit(run(p, os.Args[2:]))
	}
	os.Exit(m.Run())
}

func Answer(run Command, in io.Reader, arguments ...string) (string, int) {
	var out bytes.Buffer
	p := &output.Printer{Out: &out, Err: &out, In: bufio.NewReader(in), Home: os.Getenv("HOME"), Asks: true}
	code := run(p, arguments)
	return out.String(), code
}

// someone does First while cortex waits for the answer
type Meanwhile struct {
	First func()
	io.Reader
}

func (m *Meanwhile) Read(buffer []byte) (int, error) {
	if m.First != nil {
		m.First()
		m.First = nil
	}
	return m.Reader.Read(buffer)
}

// The test needs Main. It returns the output, the folder that was its TMPDIR, and how the command ended.
func Interrupt(t *testing.T, ready func(text string) bool, signal syscall.Signal, name string,
	arguments ...string) (string, string, syscall.WaitStatus) {
	t.Helper()
	temporary, printed := t.TempDir(), filepath.Join(t.TempDir(), "printed")
	out, err := os.Create(printed)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	program := exec.Command(os.Args[0], append([]string{name}, arguments...)...)
	program.Env = append(os.Environ(), "TMPDIR="+temporary)
	program.Stdout, program.Stderr = out, out
	// an input that stays open and never answers
	answers, _ := program.StdinPipe()
	defer answers.Close()
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		text, _ := os.ReadFile(printed)
		return string(text)
	}
	for start := time.Now(); !ready(read()); time.Sleep(20 * time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			program.Process.Kill()
			t.Fatalf("it didn't get there:\n%s", read())
		}
	}
	program.Process.Signal(signal)
	program.Wait()
	return read(), temporary, program.ProcessState.Sys().(syscall.WaitStatus)
}
