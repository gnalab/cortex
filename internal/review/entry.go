// The entry: the lines for someone who updates, which become the text of the commit on main below its title. The last
// try's message is kept in the repo's git directory and offered again when a review starts over on the same main.
package review

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cortex/internal/hooks"
	"cortex/internal/settings"
)

const (
	entryLinePrefix = "- "
	breakingPrefix  = entryLinePrefix + "Breaking: "
	fixedPrefix     = entryLinePrefix + "Fixed: "
	// triedFile keeps the last try's message, in the repo's git directory.
	triedFile = "review-entry"
)

// kindOrder is where a line of the entry goes in its list: what is new first, then breaking changes, then fixes.
func kindOrder(line string) int {
	switch {
	case strings.HasPrefix(line, breakingPrefix):
		return 1
	case strings.HasPrefix(line, fixedPrefix):
		return 2
	}
	return 0
}

// kindSorted are the lines in the order of their kinds, otherwise as they come.
func kindSorted(lines []string) []string {
	sorted := slices.Clone(lines)
	slices.SortStableFunc(sorted, func(a, b string) int { return kindOrder(a) - kindOrder(b) })
	return sorted
}

// entryProblems are the lines of an entry that aren't a list item, or that commit.plain refuses.
func entryProblems(found settings.Settings, entry []string) []error {
	var problems []error
	for _, line := range entry {
		if !strings.HasPrefix(line, entryLinePrefix) {
			problems = append(problems, errors.New("a changelog line doesn't start with \""+entryLinePrefix+"\": "+
				line))
		} else if found.Commit.Plain {
			if problem := hooks.PlainProblem("the changelog", line); problem != nil {
				problems = append(problems, problem)
			}
		}
	}
	return problems
}

// tried is the last try of a review: the start it holds for, the commit of dev it went to, and the
// title, Fixes and entry the owner confirmed.
type tried struct {
	key, to   string
	confirmed proposal
}

// lastTry is the last try for the key, if it went to a commit that the review now includes.
func (r *reviewing) lastTry(key, to string) (tried, error) {
	path, err := r.statePath(triedFile)
	if err != nil {
		return tried{}, err
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return tried{}, nil
	}
	lines := strings.Split(strings.TrimSuffix(string(text), "\n"), "\n")
	if len(lines) < 2 || lines[0] != key {
		return tried{}, nil
	}
	if _, err := r.Repo.Git("merge-base", "--is-ancestor", lines[1], to); err != nil {
		return tried{}, nil
	}
	confirmed, _ := parse(strings.Join(lines[2:], "\n"))
	return tried{key: key, to: lines[1], confirmed: confirmed}, nil
}

// keep saves this try, for a review that starts over after it.
func (r *reviewing) keep(try tried) error {
	path, err := r.statePath(triedFile)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	text := strings.Join([]string{try.key, try.to, try.confirmed.message()}, "\n") + "\n"
	return os.WriteFile(path, []byte(text), 0o644)
}
