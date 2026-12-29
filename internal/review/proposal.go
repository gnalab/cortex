// The commit's message on main: its title, the entry and the issues it closes, proposed from the commits since the last
// review and confirmed by the owner in their editor.
package review

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"cortex/internal/hooks"
	"cortex/internal/process"
)

// proposal is what the owner confirms: the title of the commit on main, the issues it closes and the entry.
type proposal struct {
	title string
	fixes []int
	entry []string
}

// change is a commit of dev since the last review, and the pull request it came with, if any.
type change struct {
	commit, subject string
	pull            *pull
	// offered is a change that the last try had in its title, Fixes and entry already, as the owner left them.
	offered bool
	// onMain is a change that review <commit> brought onto main already.
	onMain bool
	// fresh is a fix of files that all came in within the range, which no one who updates had.
	fresh bool
}

var (
	issue     = regexp.MustCompile(` \(#(\d+)\)$`)
	fixesLine = regexp.MustCompile(`^Fixes #(\d+)$`)
)

// The weights of the kinds of a change: a breaking change, something new, a fix.
const (
	fixWeight = iota + 1
	newWeight
	breakingWeight
)

// weight orders the kinds of a change for the title: a breaking change, then something new, then a fix.
func weight(subject string) int {
	parsed, ok := hooks.ParseSubject(subject)
	switch {
	case !ok:
		return 0
	case parsed.Breaking:
		return breakingWeight
	case parsed.Kind == "feat":
		return newWeight
	case parsed.Kind == "fix":
		return fixWeight
	}
	return 0
}

// propose takes the title from the first change of the heaviest kind, every issue a subject names for Fixes, and a
// line of the entry from each change that someone who updates notices. It starts with the last try's title, Fixes and
// entry, and a change that main has already counts only if all have.
func propose(changes []change, pulls []pull, last proposal) proposal {
	p := proposal{title: last.title, fixes: slices.Clone(last.fixes), entry: slices.Clone(last.entry)}
	if !slices.ContainsFunc(changes, func(c change) bool { return !c.onMain }) {
		for i := range changes {
			changes[i].onMain = false
		}
	}
	for _, c := range changes {
		if c.onMain || c.offered {
			continue
		}
		if p.title == "" || weight(c.subject) > weight(p.title) {
			p.title = c.subject
		}
		if match := issue.FindStringSubmatch(c.subject); match != nil {
			number, _ := strconv.Atoi(match[1])
			if !slices.Contains(p.fixes, number) {
				p.fixes = append(p.fixes, number)
			}
		}
		if line := entryLine(c); line != "" && !c.fresh && !slices.Contains(p.entry, line) {
			p.entry = append(p.entry, line)
		}
	}
	slices.Sort(p.fixes)
	for _, pull := range pulls {
		p.title = strings.TrimSuffix(p.title, " "+pull.name())
	}
	if pull := alone(changes, pulls); pull != nil {
		p.title += " " + pull.name()
	}
	p.entry = kindSorted(p.entry)
	return p
}

// alone is the pull request that every change of the review came through, or nil.
func alone(changes []change, pulls []pull) *pull {
	if len(pulls) != 1 {
		return nil
	}
	counted := 0
	for _, c := range changes {
		if c.onMain {
			continue
		}
		if c.pull == nil || c.pull.number != pulls[0].number {
			return nil
		}
		counted++
	}
	if counted == 0 {
		return nil
	}
	return &pulls[0]
}

// entryLine is the entry's line for a change that is new, breaking or a fix, as a sentence with its number.
func entryLine(c change) string {
	parsed, _ := hooks.ParseSubject(c.subject)
	if weight(c.subject) == 0 {
		return ""
	}
	text, number := parsed.Text, ""
	if found := issue.FindStringSubmatch(text); found != nil {
		text, number = strings.TrimSuffix(text, found[0]), found[0]
	} else if c.pull != nil {
		number = " " + c.pull.name()
	}
	if !strings.ContainsAny(text[len(text)-1:], ".!?") {
		text += "."
	}
	prefix := entryLinePrefix
	switch weight(c.subject) {
	case breakingWeight:
		prefix = breakingPrefix
	case fixWeight:
		prefix = fixedPrefix
	default:
		first, size := utf8.DecodeRuneInString(text)
		text = string(unicode.ToUpper(first)) + text[size:]
	}
	return prefix + text + number
}

// message is the commit's message on main: the title, a paragraph with the entry, and one of Fixes lines.
func (p proposal) message() string {
	lines := p.lines()
	paragraphs := []string{lines[0]}
	if len(p.entry) > 0 {
		paragraphs = append(paragraphs, strings.Join(p.entry, "\n"))
	}
	if len(lines) > 1 {
		paragraphs = append(paragraphs, strings.Join(lines[1:], "\n"))
	}
	return strings.Join(paragraphs, "\n\n")
}

func (p proposal) lines() []string {
	lines := []string{p.title}
	for _, number := range p.fixes {
		lines = append(lines, fmt.Sprintf("Fixes #%d", number))
	}
	return lines
}

// The text the owner edits: the line before the entry, and what the comments say.
const (
	entrySeparator = "# ---- changelog ----"
	editHelp       = `# The title of the commit on main, then a line Fixes #<n> per issue it closes.
# Changelog lines go below the separator and start with "- ".
# Lines starting with '#' are ignored; an empty title aborts the review.`
)

var errStopped = errors.New("aborting due to empty title")

// text is the proposal as the owner edits it, with the problems of the last try on top.
func (p proposal) text(problems []error) string {
	var text strings.Builder
	for _, problem := range problems {
		fmt.Fprintf(&text, "# %s\n", problem)
	}
	fmt.Fprintf(&text, "%s\n\n%s\n%s\n", strings.Join(p.lines(), "\n"), editHelp, entrySeparator)
	for _, line := range p.entry {
		text.WriteString(line + "\n")
	}
	return text.String()
}

// parse reads the text the owner edited back.
func parse(text string) (proposal, error) {
	message, entry, _ := strings.Cut(text, entrySeparator+"\n")
	var p proposal
	var lines []string
	for line := range strings.Lines(message) {
		line = strings.TrimRight(line, " \n")
		if !strings.HasPrefix(line, "#") && line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return p, errStopped
	}
	p.title = lines[0]
	var problem error
	for _, line := range lines[1:] {
		if strings.HasPrefix(line, entryLinePrefix) {
			p.entry = append(p.entry, line)
			continue
		}
		match := fixesLine.FindStringSubmatch(line)
		if match == nil {
			if problem == nil {
				problem = errors.New("a line is neither a changelog line nor Fixes #<n>: " + line)
			}
			continue
		}
		number, _ := strconv.Atoi(match[1])
		p.fixes = append(p.fixes, number)
	}
	for line := range strings.Lines(entry) {
		line = strings.TrimRight(line, " \n")
		if !strings.HasPrefix(line, "#") && line != "" {
			p.entry = append(p.entry, line)
		}
	}
	return p, problem
}

// problems are what makes the message fail commit.form or commit.plain, and the entry lines that aren't list items.
func (r *reviewing) problems(p proposal) []error {
	return append(hooks.MessageProblems(r.Settings, p.lines()), entryProblems(r.Settings, p.entry)...)
}

// confirm shows the proposal and has the owner confirm or change it in their editor, until it has no problems; with
// --yes the proposal stands, and a dry run only shows it.
func (r *reviewing) confirm(p proposal) (proposal, error) {
	if !r.yes && !r.dryRun {
		var problems []error
		for {
			edited, err := r.edit(p.text(problems))
			if err != nil {
				return p, err
			}
			next, err := parse(edited)
			if errors.Is(err, errStopped) {
				return p, err
			}
			problems = r.problems(next)
			if err != nil {
				problems = append(problems, err)
			}
			if len(problems) == 0 {
				p = next
				break
			}
			for _, problem := range problems {
				r.P.Warning(problem.Error())
			}
			p = next
		}
	}
	if r.yes {
		if problems := r.problems(p); len(problems) > 0 {
			return p, problems[0]
		}
	}
	return p, nil
}

// edit opens the text in the editor git uses, and returns it as saved.
func (r *reviewing) edit(text string) (string, error) {
	file, err := os.CreateTemp("", "cortex-review-*.txt")
	if err != nil {
		return "", err
	}
	defer process.Temporary(func() { os.Remove(file.Name()) })()
	if _, err := file.WriteString(text); err != nil {
		return "", err
	}
	file.Close()
	editor, err := r.Repo.Git("var", "GIT_EDITOR")
	if err != nil {
		return "", err
	}
	// as git starts it: the editor's command line, with the file as its argument
	if err := (process.Command{Dir: r.Repo.Top, Env: r.Repo.Env()}).Attached(editor+` "$@"`, editor, file.Name()); err != nil {
		return "", err
	}
	edited, err := os.ReadFile(file.Name())
	return string(edited), err
}

// shown is the proposal as the plan shows it: the commit's message, with an empty line between its paragraphs.
func (p proposal) shown() []string {
	return strings.Split(p.message(), "\n")
}
