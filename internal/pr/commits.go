// The commits of a branch before they go out: on top of the target branch, and signed.
package pr

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/process"
)

// count is how many commits tip has that the target branch lacks; none is an error that names what has none.
func (m *proposing) count(name, tip string) (int, error) {
	text, err := m.Repo.Git("rev-list", "--count", m.onto+".."+tip)
	if err != nil {
		return 0, err
	}
	commits, _ := strconv.Atoi(text)
	if commits == 0 {
		return 0, fmt.Errorf("%s has no commits that %s doesn't have", name, m.target)
	}
	return commits, nil
}

// own are the branch's own commits that the target branch lacks, oldest first: the first parents, without those that a
// merge brought.
func (m *proposing) own(tip string) ([]string, error) {
	list, err := m.Repo.Git("rev-list", "--first-parent", "--reverse", m.onto+".."+tip)
	return strings.Fields(list), err
}

// rebased is the branch on top of the target branch: as it is here if it is there, otherwise rebased in its own
// checkout. A conflict stops it and names the files. So does a merge in the branch, which is never rebased.
func (m *proposing) rebased(at *git.Repo, s *sending) (string, error) {
	name := s.branch
	if m.includes(s.local, m.onto) {
		return s.local, nil
	}
	if s.asIs {
		hint, err := m.inBranch(name, "merge", m.Name(m.target))
		if err != nil {
			return "", err
		}
		return "", output.CommandProblem(fmt.Sprintf("%s has a merge commit and isn't on top of %s", name, m.target), hint)
	}
	// notes.rewriteRef would have the rebase change the owner's notes
	quiet := at.With("GIT_NOTES_REWRITE_REF", "")
	if _, err := quiet.Git("rebase", "--quiet", "--no-update-refs", "--no-gpg-sign", m.onto); err != nil {
		files, _ := at.Paths("diff", "--name-only", "-z", "--diff-filter=U")
		at.Git("rebase", "--abort")
		if len(files) > 0 {
			rebase := []string{"rebase", m.Name(m.target)}
			if !m.isHere(name) {
				rebase = append(rebase, name)
			}
			return "", output.CommandProblem(fmt.Sprintf("%s conflicts with %s in %s", name, m.target, strings.Join(files, ", ")),
				git.Shown(rebase...))
		}
		var failed *process.Error
		if errors.As(err, &failed) {
			failed.Command = git.Shown("rebase", m.Name(m.target))
		}
		return "", err
	}
	result, err := at.Git("rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	m.P.Ok(rebaseStep, "onto "+m.Name(m.target))
	return result, nil
}

// merges tells whether a commit that the target branch lacks is a merge.
func (m *proposing) merges(tip string) (bool, error) {
	merge, err := m.Repo.Git("rev-list", "--merges", "--max-count=1", m.onto+".."+tip)
	return merge != "", err
}

// inBranch is a git command to type that works on the branch where it is checked out, or checks it out first.
func (m *proposing) inBranch(branch string, arguments ...string) (string, error) {
	folder, err := m.CheckedOut(branch)
	switch {
	case m.isHere(branch):
		return git.Shown(arguments...), nil
	case folder != "":
		return git.Shown(append([]string{"-C", folder}, arguments...)...), nil
	}
	return git.Shown("switch", branch) + " && " + git.Shown(arguments...), err
}

// anewShown is the command that makes the branch anew as it goes out, as one would type it.
func (m *proposing) anewShown(signs bool, branch string) string {
	rebase := []string{"rebase"}
	if signs {
		rebase = append(rebase, "--force-rebase", "-S")
	}
	return git.Shown(append(rebase, m.Name(m.target), branch)...)
}

// includes tells whether commit has another one in its history, or is it.
func (m *proposing) includes(commit, other string) bool {
	_, err := m.Repo.Git("merge-base", "--is-ancestor", other, commit)
	return err == nil
}

// isHere tells whether the branch is the one checked out in this folder.
func (m *proposing) isHere(branch string) bool {
	current, found := m.Repo.CheckedOut()
	return found && current == branch
}

// unsigned tells whether one of the branch's own commits has no signature.
func (m *proposing) unsigned(tip string) (bool, error) {
	own, err := m.own(tip)
	for _, commit := range own {
		if signed, err := m.Repo.Signed(commit); err != nil || !signed {
			return true, err
		}
	}
	return false, err
}

// sign makes the commits of a branch without a merge anew with the owner's signature, from the first one without any,
// whoever wrote them.
func (m *proposing) sign(tip string) (string, error) {
	own, err := m.own(tip)
	if err != nil {
		return "", err
	}
	last, anew := m.onto, false
	for _, commit := range own {
		signed, err := m.Repo.Signed(commit)
		if err != nil {
			return "", err
		}
		if signed && !anew {
			last = commit
			continue
		}
		if last, err = m.signed(commit, last); err != nil {
			return "", err
		}
		anew = true
	}
	return last, nil
}

// signed makes one commit anew with the owner's signature, on top of parent.
func (m *proposing) signed(commit, parent string) (string, error) {
	const format = "%T%x00%an%x00%ae%x00%ad%x00%B"
	text, err := m.Repo.Git("log", "-1", "--no-show-signature", "--encoding=UTF-8", "--date=raw", "--format="+format, commit)
	if err != nil {
		return "", err
	}
	fields := strings.SplitN(text, "\x00", 5)
	return m.Repo.With("GIT_AUTHOR_NAME", fields[1]).With("GIT_AUTHOR_EMAIL", fields[2]).With("GIT_AUTHOR_DATE", fields[3]).
		Git(m.CommitTree(fields[0], []string{parent}, fields[4], true)...)
}

// signingFailed says that the commits go out as they are, and why.
func (m *proposing) signingFailed(err error) {
	below := err.Error()
	var failed *process.Error
	if errors.As(err, &failed) {
		below = failed.Stderr
	}
	m.P.Warning("signing failed, the commits go out unsigned", output.Lines(below)...)
}
