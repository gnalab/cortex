// commit-msg: the message has the form of commit.form, and with commit.plain only plain characters.
package hooks

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/settings"
)

const subjectLength = 72

var (
	form    = regexp.MustCompile(`^[a-z]+(\([^()\s]+\))?!?: \S`)
	gitsOwn = []string{"Merge ", "Revert \"", "Reapply \"", "fixup! ", "squash! ", "amend! "}
)

func commitMessage(p *output.Printer, file string) int {
	repo, err := git.Here()
	if err != nil {
		p.Error(err)
		return 1
	}
	found, _, err := settings.ForRepo(repo)
	// pre-commit shows a mistake in the project's file
	if _, err = settings.ProjectMistake(err); err != nil {
		p.Error(err)
		return 1
	}
	content, err := os.ReadFile(file)
	if err != nil {
		p.Error(err)
		return 1
	}
	for _, problem := range MessageProblems(found, stored(string(content), commentString(repo))) {
		p.Error(problem)
	}
	return p.Code()
}

// lines are the message as git stores it
func MessageProblems(found settings.Settings, lines []string) []error {
	var problems []error
	subject := ""
	if len(lines) > 0 {
		subject = lines[0]
	}
	if found.Commit.Form && !isGitsOwn(subject) {
		if !form.MatchString(subject) {
			problems = append(problems, fmt.Errorf("the subject %q isn't type(scope): text", subject))
		} else if length := utf8.RuneCountInString(subject); length > subjectLength {
			problems = append(problems, fmt.Errorf("the subject has %d characters, at most %d fit", length,
				subjectLength))
		}
	}
	if found.Commit.Plain {
		for number, line := range lines {
			if problem := specialCharacter(line); problem != "" {
				problems = append(problems, fmt.Errorf("the message, line %d: %s", number+1, problem))
				break
			}
		}
	}
	return problems
}

func isGitsOwn(subject string) bool {
	for _, prefix := range gitsOwn {
		if strings.HasPrefix(subject, prefix) {
			return true
		}
	}
	return false
}

// git cuts a message at this line, which begins with the comment string
const Scissors = " ------------------------ >8 ------------------------"

func stored(message, comment string) []string {
	scissors := comment + Scissors
	var lines []string
	for line := range strings.Lines(message) {
		line = strings.TrimSuffix(line, "\n")
		// commit -v adds it, and the diff below it
		if line == scissors {
			break
		}
		if strings.HasPrefix(line, comment) || len(lines) == 0 && strings.TrimSpace(line) == "" {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

func commentString(repo *git.Repo) string {
	for _, name := range []string{"core.commentString", "core.commentChar"} {
		// "auto" picks one per message, and starts out as #
		if value, err := repo.Git("config", "--get", name); err == nil && value != "" && value != "auto" {
			return value
		}
	}
	return "#"
}
