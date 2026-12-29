// The findings file: what the review found, and checks that failed, go to the project's session as a file in its
// exchange folder.
package review

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"cortex/internal/claude"
	"cortex/internal/git"
	"cortex/internal/output"
)

// handoverFile is the file in the exchange folder that the issues go to.
const handoverFile = "review-findings.md"

// statePath is where a file of the review's state is kept: in the repo's git directory, which no session empties.
func (r *reviewing) statePath(name string) (string, error) {
	common, err := r.Repo.CommonDir()
	return filepath.Join(common, "cortex", name), err
}

// start is what the state of a review holds for: main, and the commit if it is one alone.
func (r *reviewing) start(reviewed *what) string {
	if reviewed.only {
		return r.onto.main + " " + reviewed.to
	}
	return r.onto.main
}

// summary is the line on what was reviewed, for the pull request's text, with each issue it was merged with.
func summary(commits int, result found) string {
	reviewed := "Reviewed: " + output.Count(commits, "commit")
	switch {
	case !result.ran:
		return output.Count(commits, "commit") + ", not reviewed."
	case len(result.issues) == 0:
		return reviewed + ", no issues."
	}
	lines := []string{reviewed + ", merged with " + output.Count(len(result.issues), "issue") + ":"}
	for _, issue := range result.issues {
		lines = append(lines, "- "+issue.Place()+" "+issue.Heading())
	}
	return strings.Join(lines, "\n")
}

// section is one thing in the handover: a heading and the text below it.
type section struct{ heading, text string }

// group is sections under a heading of their own; without a heading, they stand at the top level.
type group struct {
	heading  string
	sections []section
}

// findingSection is an issue under its place and heading: the paragraphs given, the rest of its summary and its
// scenario, each that has something to say.
func findingSection(issue claude.Finding, above ...string) section {
	paragraphs := append(above, issue.Details())
	if scenario := issue.Scenario(); scenario != "" {
		paragraphs = append(paragraphs, "Scenario: "+scenario)
	}
	paragraphs = slices.DeleteFunc(paragraphs, func(paragraph string) bool { return paragraph == "" })
	return section{issue.Place() + " " + issue.Heading(), strings.Join(paragraphs, "\n\n")}
}

// handOverFindings writes what the review found to the findings file, and says where it is.
func (r *reviewing) handOverFindings(reviewed *what, result found) error {
	issues := group{heading: "Issues"}
	for _, issue := range result.issues {
		issues.sections = append(issues.sections, findingSection(issue))
	}
	minor := group{heading: "Minor issues"}
	for _, issue := range result.minor {
		minor.sections = append(minor.sections, findingSection(issue, "Severity: "+issue.Severity))
	}
	counted := output.Count(len(result.issues), "issue")
	if len(result.minor) > 0 {
		counted += fmt.Sprintf(", %d minor", len(result.minor))
	}
	var groups []group
	for _, g := range []group{issues, minor} {
		if len(g.sections) > 0 {
			groups = append(groups, g)
		}
	}
	return r.handOver(fmt.Sprintf("%s..%s of %s", git.Short(reviewed.from), git.Short(reviewed.to), r.onto.devName),
		fmt.Sprintf("Claude Code's /code-review at depth %s found %s.", r.depth, counted), groups)
}

// handOver writes the groups to the exchange folder of the project's memory, where the session that asked for the
// review finds them.
func (r *reviewing) handOver(about, intro string, groups []group) error {
	name, err := r.Repo.Name()
	if err != nil {
		return err
	}
	var text strings.Builder
	fmt.Fprintf(&text, "# Issues found by cortex review\n\n%s, %s, %s.\n%s\n", name, about, time.Now().Format(time.RFC3339),
		intro)
	for _, g := range groups {
		level := "##"
		if g.heading != "" {
			fmt.Fprintf(&text, "\n## %s\n", g.heading)
			level = "###"
		}
		for _, s := range g.sections {
			fmt.Fprintf(&text, "\n%s %s\n", level, s.heading)
			if s.text != "" {
				fmt.Fprintf(&text, "\n%s\n", s.text)
			}
		}
	}
	folder := filepath.Join(r.Memory.Folder, claude.Exchange)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	path := filepath.Join(folder, handoverFile)
	if err := os.WriteFile(path, []byte(text.String()), 0o644); err != nil {
		return err
	}
	r.P.Text("Details in " + r.P.Path(path))
	return nil
}
