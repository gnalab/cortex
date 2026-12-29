// The title and the text of a pull request: from a file, from a commit, or from the editor, each written like a commit
// message.
package pr

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"cortex/internal/forge"
	"cortex/internal/hooks"
	"cortex/internal/way"
)

// message is a title and the text below it.
type message struct{ title, text string }

// parse takes a message apart: its first line is the title, and the text starts after the empty lines below it.
func parse(whole string) message {
	title, text, _ := strings.Cut(strings.ReplaceAll(whole, "\r\n", "\n"), "\n")
	return message{strings.TrimRight(title, " \t\r"), strings.TrimRight(strings.TrimLeft(text, "\n"), " \t\r\n")}
}

func (w message) String() string {
	if w.text == "" {
		return w.title
	}
	return w.title + "\n\n" + w.text
}

// lines are the title and the lines of the text, as they are shown.
func (w message) lines() []string {
	if w.text == "" {
		return []string{w.title}
	}
	return append([]string{w.title}, strings.Split(w.text, "\n")...)
}

// readMessage reads the file of --text.
func readMessage(file string) (message, error) {
	content, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return message{}, errors.New(file + " not found")
	}
	if err != nil {
		return message{}, err
	}
	words := parse(string(content))
	if words.title == "" {
		return words, errors.New(file + " has no title in its first line")
	}
	return words, nil
}

// openMessage is the message an open pull request has.
func openMessage(open *forge.Pull) message {
	return parse(open.Title + "\n\n" + open.Body)
}

// firstMessage is the message of the first commit that the target branch lacks.
func (m *proposing) firstMessage(tip string) (message, error) {
	own, err := m.own(tip)
	if err != nil {
		return message{}, err
	}
	text, err := m.Repo.Git("log", "-1", "--no-show-signature", "--format=%B", own[0])
	return parse(text), err
}

const (
	scissors = "\n#" + hooks.Scissors
	editHelp = scissors + `
# The title of the merge and of its pull request, then an empty line and the text.
# The line with >8 and everything below it is left out, and an empty title stops cortex.
`
)

// written is what the editor gives back without cortex's help. The text may hold a line like the one above the help, so
// the last one counts.
func written(text string) string {
	text = "\n" + strings.ReplaceAll(text, "\r\n", "\n")
	if end := strings.LastIndex(text, scissors+"\n"); end >= 0 {
		text = text[:end]
	}
	return strings.TrimPrefix(text, "\n")
}

// edited has the owner write the message in their editor, until it has the form a commit needs; false is their no.
func (m *proposing) edited(words message) (message, bool, error) {
	for {
		text, err := m.Edit(fmt.Sprintln(words) + editHelp)
		if err != nil {
			return words, false, err
		}
		words = parse(written(text))
		if words.title == "" {
			return words, false, way.ErrEmptyTitle
		}
		problems := hooks.MessageProblems(m.Settings, strings.Split(words.String(), "\n"))
		if len(problems) == 0 {
			return words, true, nil
		}
		if !m.P.AskAgain(problems, "Edit it again") {
			return words, false, nil
		}
	}
}
