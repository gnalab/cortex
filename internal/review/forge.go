// The pull request into main on the forge, and the wait until the forge has merged it.
package review

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"cortex/internal/check"
	"cortex/internal/forge"
	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/way"
)

// branchPrefix starts the name of the branch a review pushes for its pull request, followed by the date.
const branchPrefix = "review/"

// forge is the Forgejo the pull request goes to, or nil without forge.url.
func (r *reviewing) forge() (*forge.Forgejo, error) {
	found := r.Settings.Forge
	if found.URL == "" {
		return nil, nil
	}
	if !r.Remote {
		return nil, errors.New("forge.url is set, but there is no remote " + way.Remote)
	}
	name, err := r.Repo.Name()
	if err != nil {
		return nil, err
	}
	return forge.NewForgejo(found.URL, found.Owner, string(found.TokenFile), name)
}

// open is the pull request of an earlier review that is still open, or nil.
func (r *reviewing) open() (*forge.Pull, error) {
	pulls, err := r.forgejo.OpenPulls(r.Settings.Branches.Main, branchPrefix)
	if err != nil || len(pulls) == 0 {
		return nil, err
	}
	return &pulls[0], nil
}

// goOn waits for the pull request an earlier review left open, after the question, since cortex may merge it.
func (r *reviewing) goOn(pull *forge.Pull) error {
	main := r.Settings.Branches.Main
	r.P.Head(r.name, fmt.Sprintf("%s -> %s, %s open", pull.Head.Ref, main, r.pullName(pull.Number, pull.URL)))
	plan := way.Plan{Commands: append([]string{fmt.Sprintf("merge pull request #%d into %s when checks pass",
		pull.Number, main)}, r.ifRed(pull.Head.Ref)...)}
	if !r.Confirm(fmt.Sprintf("Merge pull request #%d into %s when checks pass", pull.Number, main), plan, r.yes,
		r.dryRun) {
		return nil
	}
	return r.await(pull.Number, pull.Head.SHA)
}

// branch is the name of the branch for the pull request, and the commit on it if an earlier review pushed it and
// stopped before its pull request: without one, the date, and a number if a branch of that day exists.
func (r *reviewing) branch() (string, string, error) {
	left, err := r.Repo.Git("for-each-ref", "--count=1", "--format=%(refname:lstrip=3) %(objectname)",
		"refs/remotes/"+way.Remote+"/"+branchPrefix)
	if err != nil || left != "" {
		name, commit, _ := strings.Cut(left, " ")
		return name, commit, err
	}
	name := branchPrefix + time.Now().Format(time.DateOnly)
	for number := 2; r.Repo.Exists(r.Ref(name)); number++ {
		name = fmt.Sprintf("%s%s-%d", branchPrefix, time.Now().Format(time.DateOnly), number)
	}
	return name, "", nil
}

// same tells whether an earlier commit is the one made now: the same tree, parents and message. The hashes differ by
// the time, and a signature differs each time.
func (r *reviewing) same(earlier, commit string) (bool, error) {
	if earlier == "" {
		return false, nil
	}
	parts := []string{}
	for _, c := range []string{earlier, commit} {
		part, err := r.Repo.Git("show", "--no-patch", "--format=%T %P%n%B", c)
		if err != nil {
			return false, err
		}
		parts = append(parts, part)
	}
	return parts[0] == parts[1], nil
}

// requests are what a review asks of the forge for the branch, in words, as a dry run lists them.
func (r *reviewing) requests(branch string) []string {
	return append([]string{"then a pull request into " + r.Settings.Branches.Main + ", merged when checks pass"},
		r.ifRed(branch)...)
}

// ifRed is what ends a pull request whose checks fail, or don't finish, as a dry run lists it.
func (r *reviewing) ifRed(branch string) []string {
	return []string{"if checks fail: the pull request closed, " + git.Shown(deleteBranch(branch)...)}
}

// pullName is the pull request as its rows name it, its number a link where the terminal has them.
func (r *reviewing) pullName(number int, address string) string {
	return "pull request " + r.P.Link(fmt.Sprintf("#%d", number), address)
}

// deleteBranch is the push that deletes a branch on the remote.
func deleteBranch(branch string) []string {
	return []string{"push", way.Remote, "--delete", branch}
}

// pullRequest opens the pull request of the branch into main, has the forge merge it when the check is green, and
// waits for that.
func (r *reviewing) pullRequest(branch, commit string, p proposal, reviewed string) error {
	var text strings.Builder
	for _, line := range p.entry {
		text.WriteString(line + "\n")
	}
	if lines := p.lines(); len(lines) > 1 {
		text.WriteString("\n" + strings.Join(lines[1:], "\n") + "\n")
	}
	text.WriteString("\n" + reviewed + "\n")
	pull, err := r.forgejo.Open(branch, r.Settings.Branches.Main, p.title, strings.TrimLeft(text.String(), "\n"))
	if err != nil {
		return err
	}
	r.P.Ok(way.PushStep, r.pullName(pull.Number, pull.URL))
	if err := r.forgejo.Merge(pull.Number, commit, true); err != nil {
		return err
	}
	return r.await(pull.Number, commit)
}

// await waits until the forge has merged the pull request. The forge merges a scheduled one only on a success that
// comes after the schedule, and a merge that fails drops the schedule without a word, so once the check is green and
// the pull request still isn't merged after a while, cortex merges it itself.
func (r *reviewing) await(number int, commit string) error {
	named := fmt.Sprintf("pull request #%d", number)
	step := r.P.Start(check.Step, fmt.Sprintf("%s, at most %s", named, duration(forge.Wait.Limit)))
	deadline := time.Now().Add(forge.Wait.Limit)
	var green time.Time
	merging := false
	for {
		pull, err := r.forgejo.Read(number)
		if err != nil {
			step.End()
			return err
		}
		if pull.Merged {
			if green.IsZero() {
				step.Ok(named)
				step = r.P.Start(way.MergeStep, "")
			}
			step.Ok(fmt.Sprintf("%s is now at %s", r.Settings.Branches.Main, git.Short(commit)))
			return r.Fetch()
		}
		if pull.State != "open" {
			step.End()
			return errors.New(named + " was closed without merging")
		}
		status, err := r.forgejo.Status(commit)
		if err != nil {
			step.End()
			return err
		}
		switch {
		case green.IsZero() && (status.State == "failure" || status.State == "error"):
			step.End()
			return r.red(pull, commit, status)
		case green.IsZero() && status.State == "success" && len(status.Statuses) > 0:
			green = time.Now()
			step.Ok(named)
			step = r.P.Start(way.MergeStep, "")
		case !green.IsZero() && time.Since(green) >= forge.Wait.Grace && !merging:
			// the forge didn't merge it, so cortex does
			merging = true
			if err := r.forgejo.Merge(number, commit, false); err != nil {
				step.End()
				var refused *forge.StatusError
				if errors.As(err, &refused) {
					return output.Problem(fmt.Sprintf("%s can't be merged: %v", named, err), pull.URL)
				}
				return err
			}
		}
		if time.Now().After(deadline) {
			step.End()
			return fmt.Errorf("timed out after %s, %s is still open", duration(forge.Wait.Limit), named)
		}
		time.Sleep(forge.Wait.Poll)
	}
}

// red ends a pull request whose check is red: closed, its branch deleted. A check that failed in the code goes to
// the session as a finding; one that was canceled or ended in an error of the forge needs no change, so review only
// says so, and started again on the same state it tries once more.
func (r *reviewing) red(pull forge.Pull, commit string, status forge.Status) error {
	var faulty []string
	var details []forge.Check
	var sections []section
	for _, check := range status.Statuses {
		if check.Status != "failure" && check.Status != "error" {
			continue
		}
		details = append(details, check)
		if check.Faulty() {
			faulty = append(faulty, check.Context)
			sections = append(sections, section{check.Context, check.Description + "\n\nRun: " + check.TargetURL})
		}
	}
	named := fmt.Sprintf("pull request #%d", pull.Number)
	if len(faulty) == 0 {
		r.P.Failed(check.Step, named+", didn't finish")
	} else {
		r.P.Failed(check.Step, named)
	}
	for _, failed := range details {
		r.P.Line(failed.Context)
		r.P.Detail(failed.Description)
		r.P.Detail(failed.TargetURL)
	}
	if err := r.forgejo.Close(pull.Number); err != nil {
		return err
	}
	if _, err := r.Repo.Git(deleteBranch(pull.Head.Ref)...); err != nil {
		return err
	}
	r.P.Ok(way.DeleteStep, fmt.Sprintf("%s, %s closed", pull.Head.Ref, named))
	if len(faulty) == 0 {
		return nil
	}
	// services/actions/clear_tasks.go of Forgejo stops a task whose runner vanished as failed, like a failing step
	return r.handOver(fmt.Sprintf("checks on %s of %s", named, git.Short(commit)), fmt.Sprintf(
		"Checks failed on %s, %s. The pull request is closed and its branch deleted.\nIf the run's log ends without "+
			"a failing step, the runner was lost; then run cortex review again on the same state.", named, pull.URL),
		[]group{{sections: sections}})
}

// duration is a time span in whole minutes, or as Go writes it below a minute.
func duration(span time.Duration) string {
	if span < time.Minute {
		return span.String()
	}
	return fmt.Sprintf("%d min", int(span.Minutes()))
}
