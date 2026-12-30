// The commits of a branch before they go out: on top of the target branch, and signed.
package pr

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/process"
)

func (m *proposing) countNew(name, tip string) (int, error) {
	commits, err := m.Repo.CountCommits(m.targetCommit, tip)
	if err == nil && commits == 0 {
		return 0, fmt.Errorf("%s has no commits that %s doesn't have", name, m.target)
	}
	return commits, err
}

// oldest first, and without those that a merge brought
func (m *proposing) own(tip string) ([]string, error) {
	list, err := m.Repo.Git("rev-list", "--first-parent", "--reverse", m.targetCommit+".."+tip)
	return strings.Fields(list), err
}

// Without it, a rebase leaves out every commit whose patch the target branch has as well, also if it was reverted there.
const reapply = "--reapply-cherry-picks"

func (m *proposing) rebased(at *git.Repo, s *sending) (string, error) {
	name := s.branch
	if m.Repo.Includes(s.local, m.targetCommit) {
		return s.local, nil
	}
	if s.asIs {
		hint, err := m.commandInBranch(name, "merge", m.RemoteBranch(m.target))
		if err != nil {
			return "", err
		}
		return "", output.CommandProblem(fmt.Sprintf("%s has a merge commit and isn't on top of %s", name, m.target), hint)
	}
	// notes.rewriteRef would have the rebase change the owner's notes
	quiet := at.WithVariable("GIT_NOTES_REWRITE_REF", "")
	rebase := []string{"rebase", "--quiet", "--no-update-refs", "--no-gpg-sign", m.targetCommit}
	taken, err := m.taken(s.local)
	if err != nil {
		return "", err
	}
	if len(taken) > 0 {
		_, err := quiet.Git(append(rebase, reapply)...)
		if s.reapplies = err == nil; !s.reapplies {
			at.Git("rebase", "--abort")
			// such as one whose lines the target branch has changed since
			m.warnOfTaken("left out", taken)
		}
	}
	if s.reapplies {
		if err := m.warnOfReapplied(at, taken); err != nil {
			return "", err
		}
	} else if _, err := quiet.Git(rebase...); err != nil {
		files, _ := at.Paths("diff", "--name-only", "-z", "--diff-filter=U")
		at.Git("rebase", "--abort")
		if len(files) > 0 {
			rebase := []string{"rebase", m.RemoteBranch(m.target)}
			if !m.isHere(name) {
				rebase = append(rebase, name)
			}
			return "", output.CommandProblem(fmt.Sprintf("%s conflicts with %s in %s", name, m.target, strings.Join(files, ", ")),
				git.Shown(rebase...))
		}
		var failed *process.Error
		if errors.As(err, &failed) {
			failed.Command = git.Shown("rebase", m.RemoteBranch(m.target))
		}
		return "", err
	}
	result, err := at.Git("rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	m.P.Ok(rebaseStep, "onto "+m.RemoteBranch(m.target))
	return result, nil
}

type takenCommit struct{ hash, written, subject string }

// those whose patch the target branch has as well, oldest first
func (m *proposing) taken(tip string) ([]takenCommit, error) {
	list, err := m.Repo.Git("log", "--reverse", "--cherry-mark", "--right-only", "--no-show-signature", "--raw",
		"--ignore-submodules=none", "--format=%x00%m%H %at %s", m.targetCommit+"..."+tip)
	var taken []takenCommit
	for _, entry := range git.SplitAtNUL(list) {
		// a rebase keeps what was empty from the start
		if commit, marked := strings.CutPrefix(entry, "="); marked && strings.Contains(commit, "\n:") {
			line, _, _ := strings.Cut(commit, "\n")
			fields := strings.SplitN(line, " ", 3)
			taken = append(taken, takenCommit{fields[0], fields[1], fields[2]})
		}
	}
	return taken, err
}

// git can't tell a commit that the target branch reverted from one whose text it moved, so the reader has to
func (m *proposing) warnOfReapplied(at *git.Repo, taken []takenCommit) error {
	// a rebase keeps when a commit was written and its subject
	list, err := at.Git("log", "--no-show-signature", "--format=%at %s", m.targetCommit+"..HEAD")
	again := slices.DeleteFunc(taken, func(commit takenCommit) bool {
		return !slices.Contains(strings.Split(list, "\n"), commit.written+" "+commit.subject)
	})
	if len(again) > 0 {
		m.warnOfTaken("applied again", again)
	}
	return err
}

func (m *proposing) warnOfTaken(what string, commits []takenCommit) {
	var lines []string
	for _, commit := range commits {
		lines = append(lines, git.Short(commit.hash)+" "+commit.subject)
	}
	m.P.Warning("commits that "+m.target+" has taken before are "+what, lines...)
}

func (m *proposing) hasMerge(tip string) (bool, error) {
	merge, err := m.Repo.Git("rev-list", "--merges", "--max-count=1", m.targetCommit+".."+tip)
	return merge != "", err
}

func (m *proposing) commandInBranch(branch string, arguments ...string) (string, error) {
	folder, err := m.WorktreeOf(branch)
	switch {
	case m.isHere(branch):
		return git.Shown(arguments...), nil
	case folder != "":
		return git.Shown(append([]string{"-C", folder}, arguments...)...), nil
	}
	return git.Shown("switch", branch) + " && " + git.Shown(arguments...), err
}

func (m *proposing) rebaseShown(signs bool, s *sending) string {
	rebase := []string{"rebase"}
	if s.reapplies {
		rebase = append(rebase, reapply)
	}
	if signs {
		rebase = append(rebase, "--force-rebase", "-S")
	}
	return git.Shown(append(rebase, m.RemoteBranch(m.target), s.branch)...)
}

func (m *proposing) isHere(branch string) bool {
	current, found := m.Repo.CheckedOut()
	return found && current == branch
}

func (m *proposing) hasUnsigned(tip string) (bool, error) {
	own, err := m.own(tip)
	for _, commit := range own {
		if signed, err := m.Repo.Signed(commit); err != nil || !signed {
			return true, err
		}
	}
	return false, err
}

// also those that someone else wrote
func (m *proposing) signCommits(tip string) (string, error) {
	own, err := m.own(tip)
	if err != nil {
		return "", err
	}
	last, anew := m.targetCommit, false
	for _, commit := range own {
		signed, err := m.Repo.Signed(commit)
		if err != nil {
			return "", err
		}
		if signed && !anew {
			last = commit
			continue
		}
		if last, err = m.signCommit(commit, last); err != nil {
			return "", err
		}
		anew = true
	}
	return last, nil
}

func (m *proposing) signCommit(commit, parent string) (string, error) {
	const format = "%T%x00%an%x00%ae%x00%ad%x00%B"
	text, err := m.Repo.Git("log", "-1", "--no-show-signature", "--encoding=UTF-8", "--date=raw", "--format="+format, commit)
	if err != nil {
		return "", err
	}
	fields := strings.SplitN(text, "\x00", 5)
	return m.Repo.WithVariable("GIT_AUTHOR_NAME", fields[1]).WithVariable("GIT_AUTHOR_EMAIL", fields[2]).WithVariable("GIT_AUTHOR_DATE", fields[3]).
		Git(m.CommitTreeArguments(fields[0], []string{parent}, fields[4], true)...)
}

func (m *proposing) signingFailed(err error) {
	below := err.Error()
	var failed *process.Error
	if errors.As(err, &failed) {
		below = failed.Stderr
	}
	m.P.Warning("signing failed, the commits go out unsigned", output.Lines(below)...)
}
