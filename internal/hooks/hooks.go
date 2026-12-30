// Package hooks holds cortex's git hooks: pre-commit, commit-msg and reference-transaction.
package hooks

import (
	"errors"
	"os"
	"strings"

	"cortex/internal/output"
)

var events = []struct {
	name, argument string
	run            func(p *output.Printer, arguments []string) int
}{
	{"pre-commit", "", func(p *output.Printer, _ []string) int { return preCommit(p) }},
	{"commit-msg", "<file>", func(p *output.Printer, arguments []string) int { return commitMessage(p, arguments[0]) }},
	{"reference-transaction", "<state>", func(p *output.Printer, arguments []string) int {
		return guard(p, arguments[0], os.Stdin)
	}},
}

func Events() []string {
	var names []string
	for _, event := range events {
		names = append(names, event.name)
	}
	return names
}

func Run(p *output.Printer, event string, arguments []string) int {
	for _, known := range events {
		if known.name == event && len(arguments) == len(strings.Fields(known.argument)) {
			return known.run(p, arguments)
		}
	}
	p.Error(output.WrongCall(errors.New("no hook " + event + " with these arguments")))
	return p.Code()
}
