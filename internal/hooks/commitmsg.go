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
	form = regexp.MustCompile(`^([a-z]+)(\([^()\s]+\))?(!)?: (\S.*)$`)
	// the messages git writes itself for a merge, a revert, a reapply and the three kinds of autosquash
	gitsOwn = []string{"Merge ", "Revert \"", "Reapply \"", "fixup! ", "squash! ", "amend! "}
)

// Subject is a subject in the form type(scope)!: text, in the parts that a proposal of cortex review uses.
type Subject struct {
	Kind, Text string
	Breaking   bool
}

// ParseSubject takes a subject apart, if it has the form.
func ParseSubject(subject string) (Subject, bool) {
	match := form.FindStringSubmatch(subject)
	if match == nil {
		return Subject{}, false
	}
	return Subject{Kind: match[1], Breaking: match[3] == "!", Text: match[4]}, true
}

func commitMessage(p *output.Printer, file string) int {
	repo, err := git.Here()
	if err != nil {
		p.Error(err)
		return 1
	}
	found, _, err := settings.ForRepo(repo)
	if err != nil {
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

// MessageProblems are what makes a message, as git stores it, fail commit.form and commit.plain.
func MessageProblems(found settings.Settings, lines []string) []error {
	var problems []error
	subject := ""
	if len(lines) > 0 {
		subject = lines[0]
	}
	if found.Commit.Form && !isGitsOwn(subject) {
		if _, ok := ParseSubject(subject); !ok {
			problems = append(problems, fmt.Errorf("the subject %q isn't type(scope): text", subject))
		} else if length := utf8.RuneCountInString(subject); length > subjectLength {
			problems = append(problems, fmt.Errorf("the subject has %d characters, at most %d fit", length,
				subjectLength))
		}
	}
	if found.Commit.Plain {
		for number, line := range lines {
			if problem := special(line); problem != "" {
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

// Scissors is the line that git cuts a message at, below the text, after what starts a comment.
const Scissors = " ------------------------ >8 ------------------------"

// stored returns the message as git stores it: cut at the scissors line that -v adds, without comment lines and leading
// blank lines.
func stored(message, comment string) []string {
	scissors := comment + Scissors
	var lines []string
	for line := range strings.Lines(message) {
		line = strings.TrimSuffix(line, "\n")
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

// commentString is what starts a comment line in a message; "auto" picks one per message, and starts out as #.
func commentString(repo *git.Repo) string {
	for _, name := range []string{"core.commentString", "core.commentChar"} {
		if value, err := repo.Git("config", "--get", name); err == nil && value != "" && value != "auto" {
			return value
		}
	}
	return "#"
}
