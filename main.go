// cortex: one command for a repo's sessions, checks and way to main.
package main

import (
	"fmt"
	"os"
	"strings"

	"cortex/internal/check"
	"cortex/internal/hooks"
	"cortex/internal/output"
	"cortex/internal/pr"
	"cortex/internal/review"
	"cortex/internal/save"
	"cortex/internal/settings"
)

var usage = `usage: cortex <command> [<options>]

  check   runs the checks and scans unpushed commits for leaked keys
  save    checks, commits and pushes a memory that has a repo of its own
          --yes       pushes without asking
          --dry-run   lists the git commands, changes nothing
  pr      runs the checks on a branch, pushes it, and opens or updates its pull request
          <branch>    the branch; default: the current one
          <number>    a pull request by someone else; always asks
          --text      a file with its title and text
          --yes       doesn't ask; not with a number
          --dry-run   lists the git commands, changes nothing
  review  reviews dev and merges it into main as one commit
          <commit>    only this commit of dev
          --yes       merges without asking, with the proposed message; never with issues
          --dry-run   fetches, runs the checks, lists the git commands
          --depth     how thorough the review is: ` + strings.Join(settings.Depths, ", ")

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(arguments []string) int {
	p := output.New()
	if len(arguments) > 0 {
		switch arguments[0] {
		case "--help", "-h", "help":
			fmt.Println(usage)
			return 0
		case check.Name:
			return check.Run(p, arguments[1:])
		case save.Name:
			return save.Run(p, arguments[1:])
		case pr.Name:
			return pr.Run(p, arguments[1:])
		case review.Name:
			return review.Run(p, arguments[1:])
		case "hook":
			if len(arguments) == 2 && arguments[1] == "--events" {
				fmt.Println(strings.Join(hooks.Events(), "\n"))
				return 0
			}
			if len(arguments) > 1 {
				return hooks.Run(p, arguments[1], arguments[2:])
			}
		}
		p.Error(output.WrongCall(output.CommandProblem("no such command '"+strings.Join(arguments, " ")+"'", "cortex --help")))
		return p.Code()
	}
	fmt.Fprintln(os.Stderr, usage)
	return output.WrongCallCode
}
