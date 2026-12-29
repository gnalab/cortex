// The review of the change, run isolated by review.command, and what its issues mean for the merge.
package review

import (
	"errors"
	"fmt"
	"strings"

	"cortex/internal/claude"
	"cortex/internal/output"
	"cortex/internal/process"
)

// found is what the review found: the issues that block the merge, and the minor ones; ran tells whether it ran and
// its answer could be read.
type found struct {
	issues, minor []claude.Finding
	ran           bool
}

// errStop ends a review that the owner didn't want to go on with; it has nothing more to say.
var errStop = errors.New("stopped")

// reviewStep names the step of Claude's code review.
const reviewStep = "review"

// review runs the review of the commits from..to. Without review.command, or when it fails, or was refused a tool
// call and found no issue, it says so and asks whether to continue without it; a dry run doesn't run it.
func (r *reviewing) review(from, to string) (found, error) {
	command := r.Settings.Review.Command
	if r.dryRun {
		r.P.Skipped(reviewStep, "dry run")
		return found{}, nil
	}
	if command == "" {
		r.P.Skipped(reviewStep, "review.command not set")
		return found{}, r.without()
	}
	line := claude.ReviewLine(r.depth.String(), from, to)
	step := r.P.Start(reviewStep, r.depth.String())
	// standard input is the null device, so claude -p doesn't wait for input that never comes
	full := command + " " + process.Quote(line)
	answer, err := process.Command{Dir: r.Repo.Top, Env: r.Repo.Env()}.Output("sh", "-c", full)
	var failed *process.Error
	if errors.As(err, &failed) {
		// over ssh -tt the remote's errors arrive on standard output, and ssh's own on standard error
		step.Held(fmt.Sprintf("review.command exited with %d", failed.Code))
		r.P.Line(full)
		r.P.Raw(strings.TrimSpace(answer) + "\n" + failed.Stderr)
		return found{}, r.failed()
	}
	var findings []claude.Finding
	var denials []claude.Denial
	if err == nil {
		findings, denials, err = claude.Findings(answer)
	}
	if err != nil {
		step.Held(err.Error())
		if errors.Is(err, claude.ErrNoFindings) {
			r.P.Raw(answer)
		}
		r.refused(denials)
		return found{}, r.failed()
	}
	result := found{ran: true}
	for _, finding := range findings {
		if finding.Minor() {
			result.minor = append(result.minor, finding)
		} else {
			result.issues = append(result.issues, finding)
		}
	}
	counted := output.Count(len(result.issues), "issue")
	if len(result.issues) == 0 {
		counted = "no issues"
	}
	if len(result.minor) > 0 {
		counted += fmt.Sprintf(", %d minor", len(result.minor))
	}
	switch {
	case len(result.issues) == 0 && len(denials) > 0:
		// a review refused what it needed may have missed the change, and a refused call can be what the code asked for
		step.Held(fmt.Sprintf("%s refused; it may have missed the change", output.Count(len(denials), "tool call")))
		r.refused(denials)
		return found{}, r.failed()
	case len(result.issues) == 0:
		step.Ok(counted)
	default:
		step.Held(counted)
	}
	r.refused(denials)
	var pairs [][2]string
	for _, issue := range result.issues {
		pairs = append(pairs, [2]string{issue.Place(), issue.Heading()})
	}
	r.P.Pairs(pairs)
	return result, nil
}

// refused shows each tool call that the permissions refused the review.
func (r *reviewing) refused(denials []claude.Denial) {
	for _, denial := range denials {
		r.P.Warning("tool call refused: " + denial.Call())
	}
}

// without asks whether to continue without a review that isn't set up; --yes continues, and says so.
func (r *reviewing) without() error {
	if r.yes {
		r.P.Warning("continuing without the review (--yes)")
		return nil
	}
	if r.P.Ask("Continue without the review") {
		return nil
	}
	return errStop
}

// failed asks whether to continue without a review that failed, was cut short or couldn't be read; --yes stops,
// since only the owner can tell why.
func (r *reviewing) failed() error {
	if r.yes {
		r.P.Error(errors.New("the review failed, and --yes only merges after one"))
		return errStop
	}
	return r.without()
}

// anyway asks whether to merge despite the issues; --yes never does.
func (r *reviewing) anyway(issues int) error {
	if r.yes {
		r.P.Error(errors.New(output.Count(issues, "issue") + ", and --yes only merges without any"))
		return errStop
	}
	if r.P.Ask("Merge into " + r.Settings.Branches.Main + " anyway") {
		return nil
	}
	return errStop
}
