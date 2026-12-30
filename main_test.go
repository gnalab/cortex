// Test of the program itself: a call that no command takes, the help of each command, and where the output has color.
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cortex/internal/output"
)

func TestCortex(t *testing.T) {
	const wrong = "error: no such command 'cehck'\nhint:  cortex --help\n"
	cases := []struct {
		name      string
		arguments []string
		// terminal has the null device stand for one on standard output, so want is only what goes to standard error.
		terminal bool
		noColor  string
		want     string
		code     int
	}{
		{name: "without a command", want: usage + "\n", code: output.WrongCallCode},
		{name: "the help", arguments: []string{"--help"}, want: usage + "\n"},
		{name: "the help of check", arguments: []string{"check", "--help"}, want: "usage: cortex check\n"},
		{name: "the help of pr", arguments: []string{"pr", "--help"}, want: "usage: cortex pr ["},
		{name: "the help of review", arguments: []string{"review", "--help"}, want: "usage: cortex review ["},
		{name: "a command that doesn't exist", arguments: []string{"cehck"}, want: wrong, code: output.WrongCallCode},
		{name: "in a terminal", arguments: []string{"cehck"}, terminal: true, want: "\x1b[31merror:\x1b[0m" + strings.TrimPrefix(wrong, "error:"), code: output.WrongCallCode},
		{name: "in a terminal with NO_COLOR", arguments: []string{"cehck"}, terminal: true, noColor: "1", want: wrong, code: output.WrongCallCode},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", c.noColor)
			printed, err := os.Create(filepath.Join(t.TempDir(), "printed"))
			if err != nil {
				t.Fatal(err)
			}
			null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			stdout, stderr := os.Stdout, os.Stderr
			os.Stdout, os.Stderr = printed, printed
			if c.terminal {
				os.Stdout = null
			}
			code := run(c.arguments)
			os.Stdout, os.Stderr = stdout, stderr
			null.Close()
			printed.Close()
			text, err := os.ReadFile(printed.Name())
			if err != nil {
				t.Fatal(err)
			}
			if code != c.code || !strings.HasPrefix(string(text), c.want) {
				t.Errorf("exit %d, got\n%q", code, text)
			}
		})
	}
}
