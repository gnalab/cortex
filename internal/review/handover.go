// The findings file: what the review found goes to the project's session as a file in its exchange folder.
package review

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cortex/internal/claude"
	"cortex/internal/git"
)

// handoverFile is the file in the exchange folder that the issues go to.
const handoverFile = "review-findings.md"

// handOver replaces the findings file of an earlier review in the exchange folder of the project's memory with the
// issues, the pre-existing and the minor ones, and says where they are; without any, the file goes.
func (r *reviewing) handOver(found string, issues, preExisting, minor []claude.Finding) error {
	folder := filepath.Join(r.Memory.Folder, claude.Exchange)
	path := filepath.Join(folder, handoverFile)
	// what is there can be a link from the branch, which a write would follow
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(issues)+len(preExisting)+len(minor) == 0 {
		return nil
	}
	var text strings.Builder
	fmt.Fprintf(&text, "# Issues found by cortex review\n\n%s, %s (%s..%s), %s.\nClaude Code's /code-review at depth %s found %s.\n",
		r.repo, r.about, git.Short(r.from), git.Short(r.to), time.Now().Format(time.RFC3339), r.depth, found)
	for _, group := range []struct {
		heading  string
		findings []claude.Finding
	}{{"Issues", issues}, {"Pre-existing issues", preExisting}, {"Minor issues", minor}} {
		if len(group.findings) > 0 {
			fmt.Fprintf(&text, "\n## %s\n", group.heading)
		}
		for _, finding := range group.findings {
			fmt.Fprintf(&text, "\n### %s %s\n", finding.Place(), finding.Heading())
			if finding.Severity == claude.Nit {
				fmt.Fprintf(&text, "\nSeverity: %s\n", finding.Severity)
			}
			if details := finding.Details(); details != "" {
				fmt.Fprintf(&text, "\n%s\n", details)
			}
			if scenario := finding.Scenario(); scenario != "" {
				fmt.Fprintf(&text, "\nScenario: %s\n", scenario)
			}
		}
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = file.WriteString(text.String())
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	r.P.Text("Details in " + r.P.Path(path))
	return nil
}
