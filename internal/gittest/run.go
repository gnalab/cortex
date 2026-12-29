// A command of cortex in a test: with its answers from a reader, or as a program of its own that a signal interrupts.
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

// Command is the function that runs a command of cortex.
type Command func(p *output.Printer, arguments []string) int

// Main runs the test binary as a command of cortex when it is started as "<binary> <command> <arguments>", and the
// tests otherwise.
func Main(m *testing.M, name string, run Command) {
	if len(os.Args) > 1 && os.Args[1] == name {
		p := output.New()
		// a case answers through a pipe, as a terminal would
		p.Asks = true
		os.Exit(run(p, os.Args[2:]))
	}
	os.Exit(m.Run())
}

// Answer runs a command with its answers read from in, as a terminal would, and returns its output and exit code.
func Answer(run Command, in io.Reader, arguments ...string) (string, int) {
	var out bytes.Buffer
	p := &output.Printer{Out: &out, Err: &out, In: bufio.NewReader(in), Home: os.Getenv("HOME"), Asks: true}
	code := run(p, arguments)
	return out.String(), code
}

// Meanwhile is an answer that does something first, as someone would while cortex waits for it.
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

// Interrupt runs a command as a program of its own, for which the test needs Main, sends it the signal once ready
// holds for its output, and returns the output, the folder for temporary files it had, and how it ended.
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
