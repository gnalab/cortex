// The review: Claude Code's own code review of a range of commits, and the issues in the form its skill returns.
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

// The severities of the review's skill that don't count as an issue of the change: a bug that was there before it, and a
// nit. A severity the skill doesn't have, or none, may be a bug, so it counts like important.
const (
	PreExisting = "pre_existing"
	Nit         = "nit"
)

// vendored is the folder of other people's code, which the review leaves out.
const vendored = "vendor/"

// Finding is one issue the review found: where, a title if it has one, what is wrong, the input and what comes out,
// and how bad.
type Finding struct {
	File            string          `json:"file"`
	Line            json.RawMessage `json:"line"`
	Title           string          `json:"title"`
	Summary         string          `json:"summary"`
	FailureScenario string          `json:"failure_scenario"`
	Severity        string          `json:"severity"`
}

// Heading is the issue's title, or the first sentence of its summary without its period.
func (f Finding) Heading() string {
	if title := strings.TrimSpace(f.Title); title != "" {
		return title
	}
	first, _ := f.sentences()
	return first
}

// Details is what the summary says beyond the heading: what follows its first sentence, or all of it if the issue has
// a title that isn't that sentence.
func (f Finding) Details() string {
	first, rest := f.sentences()
	if title := strings.TrimSuffix(strings.TrimSpace(f.Title), "."); title != "" && title != first {
		return strings.TrimSpace(f.Summary)
	}
	return rest
}

// sentenceEnd ends the first sentence of a summary.
var sentenceEnd = regexp.MustCompile(`\.\s+`)

// sentences are the summary's first sentence, on one line and without its period, and the rest as it is.
func (f Finding) sentences() (string, string) {
	summary, rest := strings.TrimSpace(f.Summary), ""
	if end := sentenceEnd.FindStringIndex(summary); end != nil {
		summary, rest = summary[:end[0]], summary[end[1]:]
	}
	return strings.Join(strings.Fields(strings.TrimSuffix(summary, ".")), " "), rest
}

// Scenario is the input and what comes out, or nothing where the review says there is none.
func (f Finding) Scenario() string {
	scenario := strings.TrimSpace(f.FailureScenario)
	if strings.EqualFold(strings.TrimSuffix(scenario, "."), "none") {
		return ""
	}
	return scenario
}

// Place is the finding's file and line.
func (f Finding) Place() string {
	line := strings.Trim(string(f.Line), `"`)
	if line == "" || line == "null" {
		return f.File
	}
	return f.File + ":" + line
}

var readingTools = []string{"Read", "Grep", "Glob"}

// request is what the prompt asks for beyond the review: the list, which depth low leaves out by itself, and none for a
// range that can't be read, since an empty list means no issues.
const request = "end with the whole list as one fenced JSON array of objects with file, line, summary, failure_scenario " +
	"and severity, [] without findings; if this range cannot be read, say so and answer without a list"

// ReviewLine is the command line that runs the review of the commits from..to at a depth: in print mode, with the
// tools that read only, and with the user's settings only, so that a repo's own hooks and plugins stay out. Git has no
// rule of its own: a rule allows every option after the words it names, such as git grep -O<command> or git log
// --output=<file>, so Claude Code's own test of read-only commands decides, and dontAsk refuses the rest.
// https://code.claude.com/docs/en/permissions#read-only-commands
// It takes no redirect of its input: a sandbox that wants a terminal refuses one, so whoever runs it gives it an
// empty one.
// Claude Code hides bugs that were there before the change; the option that shows them needs 2.1.339 or newer.
// https://code.claude.com/docs/en/code-review-local#show-nits-and-pre-existing-bugs
func ReviewLine(depth, from, to string) string {
	words := []string{
		"claude", "-p", fmt.Sprintf("/code-review %s --include-pre-existing %s..%s -- ':(exclude)%s' (%s)",
			depth, from, to, strings.TrimSuffix(vendored, "/"), request),
		"--output-format", "json", "--no-session-persistence", "--permission-mode", "dontAsk",
		"--allowedTools", strings.Join(readingTools, " "), "--setting-sources", "user",
	}
	for i, word := range words {
		words[i] = process.Quote(word)
	}
	return strings.Join(words, " ")
}

// Denial is a tool call that the permissions refused the review, as the result lists it.
// https://code.claude.com/docs/en/headless
type Denial struct {
	Tool  string          `json:"tool_name"`
	Input json.RawMessage `json:"tool_input"`
}

// Call is the refused call as the owner reads it.
func (d Denial) Call() string {
	return d.Tool + ": " + d.asked()
}

// asked is the command of a call that runs one, otherwise its input.
func (d Denial) asked() string {
	var shell struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(d.Input, &shell) == nil && shell.Command != "" {
		return shell.Command
	}
	return string(d.Input)
}

// git is the word anywhere in a call, also after an escape such as \n in a quoted script.
var git = regexp.MustCompile(`(?:\b|\\[a-z])git\b`)

// ReadsChange tells whether the review may have missed some of the change without the call: one of the reading tools, or
// anything that names git, wherever it stands, or that can't be looked at. A review that fails for nothing only costs a
// second one, but one that passes for nothing hides a bug.
func (d Denial) ReadsChange() bool {
	return slices.Contains(readingTools, d.Tool) || len(d.Input) == 0 || git.MatchString(d.asked())
}

// ErrNoFindings is an answer without the list of issues, such as one cut short by a limit.
var ErrNoFindings = errors.New("no list of issues in the answer")

// reply is claude's answer in print mode with JSON output, of which the review needs the text, whether it is an error,
// and the refused calls.
// https://code.claude.com/docs/en/headless#get-structured-output
type reply struct {
	Type    string   `json:"type"`
	IsError bool     `json:"is_error"`
	Result  string   `json:"result"`
	Denials []Denial `json:"permission_denials"`
}

// fence opens the block the list of findings stands in, at the start of a line, where no JSON string can have it.
const fence = "```json"

// Findings reads the findings from claude's JSON answer, which may come with other lines around it, such as those of
// a connection; the answer is the last object of type result. Its list is the result, or the last fenced block in it
// that starts with a list, since an example may come before it; an error counts as an answer without one. Findings in
// vendored code are left out. The tool calls the permissions refused come along, also with ErrNoFindings.
func Findings(answer string) ([]Finding, []Denial, error) {
	found := result(answer)
	text := strings.TrimSpace(found.Result)
	if !strings.HasPrefix(text, "[") {
		text = lastFenced(text)
	}
	// a decoder ends at the list's own end, whatever its strings hold
	var findings []Finding
	if err := json.NewDecoder(strings.NewReader(text)).Decode(&findings); err != nil || found.IsError {
		return nil, found.Denials, ErrNoFindings
	}
	return slices.DeleteFunc(findings, func(f Finding) bool { return strings.HasPrefix(f.File, vendored) }), found.Denials, nil
}

// result is the last object of type result that starts a line of the answer, or an empty one; the lines inside an object
// don't count.
func result(answer string) reply {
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
				next = start[decoder.InputOffset():]
			}
		}
		rest = next
	}
	return last
}

// lastFenced is the content of the last block in text whose fence starts a line and whose content starts with a list,
// or "".
func lastFenced(text string) string {
	for i := len(text); i > 0; {
		if i = strings.LastIndex(text[:i], fence); i < 0 {
			return ""
		}
		if i > 0 && text[i-1] != '\n' {
			continue
		}
		if _, block, found := strings.Cut(text[i:], "\n"); found && strings.HasPrefix(strings.TrimSpace(block), "[") {
			return strings.TrimSpace(block)
		}
	}
	return ""
}
