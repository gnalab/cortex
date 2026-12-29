// Package process runs programs and shell commands.
package process

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// Error is a program that exited with a code other than 0, with what it wrote to standard error.
type Error struct {
	// Command is the command line as a shell reads it.
	Command string
	Code    int
	Stderr  string
}

func (e *Error) Error() string {
	if e.Stderr == "" {
		return fmt.Sprintf("%s exited with %d", e.Command, e.Code)
	}
	return e.Stderr
}

// Without returns env without the variables named.
func Without(env []string, names ...string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(names, name)
	})
}

// Set returns env with name set to value.
func Set(env []string, name, value string) []string {
	return append(Without(env, name), name+"="+value)
}

// Command is where and with what a program runs.
type Command struct {
	Dir string
	Env []string
}

// Output runs the program and returns its standard output.
func (c Command) Output(name string, arguments ...string) (string, error) {
	command := c.command(name, arguments...)
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err := run(command)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		words := []string{name}
		for _, argument := range arguments {
			words = append(words, Quote(argument))
		}
		return stdout.String(), &Error{
			Command: strings.Join(words, " "),
			Code:    exit.ExitCode(),
			Stderr:  strings.TrimSpace(stderr.String()),
		}
	}
	return stdout.String(), err
}

// Shell runs a command line through sh and returns what it wrote to standard output and error, in order, and its exit code.
func (c Command) Shell(line string) (string, int, error) {
	command := c.command("sh", "-c", line)
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	err := run(command)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return output.String(), exit.ExitCode(), nil
	}
	return output.String(), 0, err
}

// Attached runs a command line through sh with the terminal as its input and output, as an editor needs, with name as
// $0 and the arguments as $1 and on.
func (c Command) Attached(line, name string, arguments ...string) error {
	command := c.command("sh", append([]string{"-c", line, name}, arguments...)...)
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := run(command)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return &Error{Command: name, Code: exit.ExitCode()}
	}
	return err
}

// run runs the program, and if a signal that interrupts cortex ended it, waits for that signal to end cortex too.
func run(command *exec.Cmd) error {
	err := command.Run()
	awaitInterrupt(err)
	return err
}

// Quote writes a word for sh: as it is if it holds only letters, digits and -_./=:@,+%, otherwise in single quotes.
func Quote(word string) string {
	if word != "" && strings.Trim(word, safe) == "" {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

const safe = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./=:@,+%"

func (c Command) command(name string, arguments ...string) *exec.Cmd {
	command := exec.Command(name, arguments...)
	command.Dir, command.Env = c.Dir, c.Env
	return command
}
