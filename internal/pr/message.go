// The title and the text of a pull request, written like a commit message.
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

type message struct{ title, text string }

func parseMessage(whole string) message {
	title, text, _ := strings.Cut(strings.ReplaceAll(whole, "\r\n", "\n"), "\n")
	return message{strings.TrimRight(title, " \t\r"), strings.TrimRight(strings.TrimLeft(text, "\n"), " \t\r\n")}
}

func (w message) String() string {
	if w.text == "" {
		return w.title
	}
	return w.title + "\n\n" + w.text
}

func (w message) lines() []string {
	if w.text == "" {
		return []string{w.title}
	}
	return append([]string{w.title}, strings.Split(w.text, "\n")...)
}

func readMessage(file string) (message, error) {
	content, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return message{}, errors.New(file + " not found")
	}
	if err != nil {
		return message{}, err
	}
	words := parseMessage(string(content))
	if words.title == "" {
		return words, errors.New(file + " has no title in its first line")
	}
	return words, nil
}

func openMessage(open *forge.Pull) message {
	return parseMessage(open.Title + "\n\n" + open.Body)
}

func (m *proposing) firstMessage(tip string) (message, error) {
	own, err := m.own(tip)
	if err != nil {
		return message{}, err
	}
	text, err := m.Repo.Git("log", "-1", "--no-show-signature", "--format=%B", own[0])
	return parseMessage(text), err
}

const (
	scissors = "\n#" + hooks.Scissors
	editHelp = scissors + `
# The title of the merge and of its pull request, then an empty line and the text.
# The line with >8 and everything below it is left out, and an empty title stops cortex.
`
)

func withoutHelp(text string) string {
	text = "\n" + strings.ReplaceAll(text, "\r\n", "\n")
	// the text may hold a line like the one above the help, so the last one counts
	if end := strings.LastIndex(text, scissors+"\n"); end >= 0 {
		text = text[:end]
	}
	return strings.TrimPrefix(text, "\n")
}

// false is the owner's no
func (m *proposing) edited(words message) (message, bool, error) {
	for {
		text, err := m.Edit(fmt.Sprintln(words) + editHelp)
		if err != nil {
			return words, false, err
		}
		words = parseMessage(withoutHelp(text))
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
