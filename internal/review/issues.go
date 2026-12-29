// The review itself: Claude's answer from review.command, and the issues in it.
package review

import (
	"errors"
	"fmt"
	"strings"

	"cortex/internal/claude"
	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/process"
)

// command is review.command with the command line that it runs for the commits from..to.
func (r *reviewing) command(from, to string) string {
	return r.Settings.Review.Command + " " + process.Quote(claude.ReviewLine(r.depth.String(), from, to))
}

// shown is the command as the owner reads it.
func (r *reviewing) shown() string {
	return r.command(git.Short(r.from), git.Short(r.to))
}

// review runs the review and shows its issues. One that fails, that gives no list, or that was refused a tool call and
// found no issue counts as failed.
func (r *reviewing) review() error {
	step := r.P.Start(Name, r.depth.String())
	// standard input is the null device, so claude -p doesn't wait for input that never comes
	answer, err := process.Command{Dir: r.Repo.Top, Env: r.Repo.Env()}.Output("sh", "-c", r.command(r.from, r.to))
	var failed *process.Error
	if errors.As(err, &failed) {
		step.Failed(fmt.Sprintf("review.command exited with %d", failed.Code))
		r.P.Command(r.shown())
		// over ssh -tt the remote's errors arrive on standard output, and ssh's own on standard error
		r.P.Raw(strings.TrimSpace(answer) + "\n" + failed.Stderr)
		return nil
	}
	if err != nil {
		step.End()
		return err
	}
	findings, denials, err := claude.Findings(answer)
	if err != nil {
		step.Failed(err.Error())
		r.P.Raw(answer)
		r.refused(denials)
		return nil
	}
	var issues, minor []claude.Finding
	var pairs [][2]string
	for _, finding := range findings {
		if finding.Minor() {
			minor = append(minor, finding)
			continue
		}
		issues = append(issues, finding)
		pairs = append(pairs, [2]string{finding.Place(), finding.Heading()})
	}
	counted := "no issues"
	if len(issues) > 0 {
		counted = output.Count(len(issues), "issue")
	}
	if len(minor) > 0 {
		counted += fmt.Sprintf(", %d minor", len(minor))
	}
	switch {
	case len(issues) > 0:
		step.Failed(counted)
	case len(denials) > 0:
		// a refused call can be what the code asked for
		step.Failed(output.Count(len(denials), "tool call") + " refused; it may have missed the change")
		r.refused(denials)
		return nil
	default:
		step.Ok(counted)
	}
	r.refused(denials)
	r.P.Pairs(pairs)
	return r.handOver(counted, issues, minor)
}

// refused shows each tool call that the permissions refused the review.
func (r *reviewing) refused(denials []claude.Denial) {
	for _, denial := range denials {
		r.P.Warning("tool call refused: " + denial.Call())
	}
}
