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
	"time"
)

type Error struct {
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

func Without(env []string, names ...string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(names, name)
	})
}

func Set(env []string, name, value string) []string {
	return append(Without(env, name), name+"="+value)
}

type Command struct {
	Dir string
	Env []string
	// only Output and Outputs know these two; for what must not be an argument, which every user of the machine can read
	Input string
	// 0 is none; with one, the program has no terminal either
	TimeLimit time.Duration
}

func (c Command) Output(name string, arguments ...string) (string, error) {
	output, _, err := c.Outputs(name, arguments...)
	return output, err
}

func (c Command) Outputs(name string, arguments ...string) (output, messages string, err error) {
	command := c.command(name, arguments...)
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if c.Input != "" {
		command.Stdin = strings.NewReader(c.Input)
	}
	if c.TimeLimit > 0 {
		err = runApart(command, c.TimeLimit)
	} else {
		err = run(command)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		words := []string{name}
		for _, argument := range arguments {
			words = append(words, Quote(argument))
		}
		return stdout.String(), stderr.String(), &Error{
			Command: strings.Join(words, " "),
			Code:    exit.ExitCode(),
			Stderr:  strings.TrimSpace(stderr.String()),
		}
	}
	return stdout.String(), stderr.String(), err
}

// an exit code other than 0 is no error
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

// in line, the arguments are $1 and on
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

func run(command *exec.Cmd) error {
	err := command.Run()
	awaitInterrupt(err)
	return err
}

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
