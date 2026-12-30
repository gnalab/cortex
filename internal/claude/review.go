// Claude Code's own review of a range of commits, and what its answer says.
package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"cortex/internal/process"
)

// any other severity, also none or one that the skill doesn't have, may be a bug of the change
const (
	PreExisting = "pre_existing"
	Nit         = "nit"
)

const vendored = "vendor/"

type Finding struct {
	File            string          `json:"file"`
	Line            json.RawMessage `json:"line"`
	Title           string          `json:"title"`
	Summary         string          `json:"summary"`
	FailureScenario string          `json:"failure_scenario"`
	Severity        string          `json:"severity"`
}

func (f Finding) Heading() string {
	if title := strings.TrimSpace(f.Title); title != "" {
		return title
	}
	first, _ := f.sentences()
	return first
}

func (f Finding) Details() string {
	first, rest := f.sentences()
	// the title is the heading, so the first sentence isn't said yet
	if title := strings.TrimSuffix(strings.TrimSpace(f.Title), "."); title != "" && title != first {
		return strings.TrimSpace(f.Summary)
	}
	return rest
}

var sentenceEnd = regexp.MustCompile(`\.\s+`)

func (f Finding) sentences() (string, string) {
	summary, rest := strings.TrimSpace(f.Summary), ""
	if end := sentenceEnd.FindStringIndex(summary); end != nil {
		summary, rest = summary[:end[0]], summary[end[1]:]
	}
	return strings.Join(strings.Fields(strings.TrimSuffix(summary, ".")), " "), rest
}

func (f Finding) Scenario() string {
	scenario := strings.TrimSpace(f.FailureScenario)
	if strings.EqualFold(strings.TrimSuffix(scenario, "."), "none") {
		return ""
	}
	return scenario
}

func (f Finding) Place() string {
	line := strings.Trim(string(f.Line), `"`)
	if line == "" || line == "null" {
		return f.File
	}
	return f.File + ":" + line
}

var readingTools = []string{"Read", "Grep", "Glob"}

// depth low leaves out the list by itself; a range that can't be read must not give an empty one, which means no issues
const request = "end with the whole list as one fenced JSON array of objects with file, line, summary, failure_scenario " +
	"and severity, [] without findings; if this range cannot be read, say so and answer without a list"

// It has no redirect of its input, since a sandbox that wants a terminal refuses one: the caller gives it an empty one.
func ReviewLine(depth, from, to string) string {
	words := []string{
		// bugs from before the change are hidden without the option, which needs Claude Code 2.1.339 or newer
		// https://code.claude.com/docs/en/code-review-local#show-nits-and-pre-existing-bugs
		"claude", "-p", fmt.Sprintf("/code-review %s --include-pre-existing %s..%s -- ':(exclude)%s' (%s)",
			depth, from, to, strings.TrimSuffix(vendored, "/"), request),
		// git gets no rule: one would allow every option after the words it names, such as git grep -O<command>. Claude
		// Code's own test of read-only commands decides, and dontAsk refuses the rest.
		// https://code.claude.com/docs/en/permissions#read-only-commands
		"--output-format", "json", "--no-session-persistence", "--permission-mode", "dontAsk",
		// the user's settings only, so that a repo's own hooks and plugins stay out
		"--allowedTools", strings.Join(readingTools, " "), "--setting-sources", "user",
	}
	for i, word := range words {
		words[i] = process.Quote(word)
	}
	return strings.Join(words, " ")
}

// https://code.claude.com/docs/en/headless
type Denial struct {
	Tool  string          `json:"tool_name"`
	Input json.RawMessage `json:"tool_input"`
}

func (d Denial) Call() string {
	return d.Tool + ": " + d.asked()
}

func (d Denial) asked() string {
	var shell struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(d.Input, &shell) == nil && shell.Command != "" {
		return shell.Command
	}
	return string(d.Input)
}

// also after an escape, such as \n in a quoted script
var gitWord = regexp.MustCompile(`(?:\b|\\[a-z])git\b`)

func (d Denial) ReadsChange() bool {
	// a review that fails for nothing only costs a second one, one that passes for nothing hides a bug
	return slices.Contains(readingTools, d.Tool) || len(d.Input) == 0 || gitWord.MatchString(d.asked())
}

var ErrNoList = errors.New("no list of issues in the answer")

// https://code.claude.com/docs/en/headless#get-structured-output
type reply struct {
	Type    string   `json:"type"`
	IsError bool     `json:"is_error"`
	Result  string   `json:"result"`
	Denials []Denial `json:"permission_denials"`
}

const fence = "```json"

// the refused calls come along with ErrNoList as well
func Findings(answer string) ([]Finding, []Denial, error) {
	found := lastResult(answer)
	text := strings.TrimSpace(found.Result)
	if !strings.HasPrefix(text, "[") {
		text = lastFencedList(text)
	}
	// a decoder ends at the list's own end, whatever its strings hold
	var findings []Finding
	if err := json.NewDecoder(strings.NewReader(text)).Decode(&findings); err != nil || found.IsError {
		return nil, found.Denials, ErrNoList
	}
	return slices.DeleteFunc(findings, func(f Finding) bool { return strings.HasPrefix(f.File, vendored) }), found.Denials, nil
}

// other lines may stand around the answer, such as those of a connection
func lastResult(answer string) reply {
	var last reply
	for rest := answer; rest != ""; {
		line, next, _ := strings.Cut(rest, "\n")
		if strings.HasPrefix(strings.TrimSpace(line), "{") {
			start := strings.TrimLeft(rest, " \t")
			decoder := json.NewDecoder(strings.NewReader(start))
			var object reply
			if decoder.Decode(&object) == nil {
				if object.Type == "result" {
					last = object
				}
				// the lines inside an object don't count
				next = start[decoder.InputOffset():]
			}
		}
		rest = next
	}
	return last
}

func lastFencedList(text string) string {
	// from the end, since an example may come before the list
	for i := len(text); i > 0; {
		if i = strings.LastIndex(text[:i], fence); i < 0 {
			return ""
		}
		// a JSON string can hold a fence, but not at the start of a line
		if i > 0 && text[i-1] != '\n' {
			continue
		}
		if _, block, found := strings.Cut(text[i:], "\n"); found && strings.HasPrefix(strings.TrimSpace(block), "[") {
			return strings.TrimSpace(block)
		}
	}
	return ""
}
