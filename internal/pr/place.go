// Where the target branch comes from and where the branch goes: the remote, or in a session the forge over HTTPS.
package pr

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"cortex/internal/forge"
	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/settings"
)

type place struct {
	// signed in at the forge if the place needs it
	git *git.Repo
	// at is the remote's name or an address, name what messages call the place
	at, name string
	fullName string
}

func (m *proposing) connect() error {
	origin, err := m.RemoteAddress()
	if err != nil {
		return err
	}
	file, setting := m.Settings.Forge.TokenFile, settings.ForgeToken
	if m.session {
		file, setting = m.Settings.Session.TokenFile, settings.SessionToken
		if file == "" {
			return errors.New(setting + " is not set, so this session can't open pull requests")
		}
	}
	m.targetPlace = place{git: m.Repo, at: git.Remote, name: git.Remote}
	m.pushPlace = m.targetPlace
	address := m.Settings.Forge.URL
	owner, repo, there := forge.Locate(address, origin)
	switch {
	case address == "":
		m.noForge = "forge.url not set"
	case !there:
		m.noForge = git.Remote + " is on another host than forge.url"
	case file == "":
		return errors.New(setting + " is not set, and forge.url needs it")
	default:
		token, err := forge.ReadToken(string(file), setting)
		if err != nil {
			return err
		}
		m.forgejo = forge.NewForgejo(address, owner, repo, token)
		m.pushPlace.fullName = m.forgejo.FullName()
		if m.session {
			if err := m.signIn(token.SignedIn(m.Repo, address)); err != nil {
				return err
			}
		}
	}
	if m.forgejo == nil && m.session && m.Settings.Session.Fork {
		if address == "" {
			return errors.New("forge.url is not set, and session.fork needs it")
		}
		return errors.New(m.noForge + ", and session.fork needs the forge")
	}
	if m.target, m.targetCommit, err = m.FetchTarget(m.targetPlace.git, m.targetPlace.at); err != nil {
		return err
	}
	// what goes out may correct a mistake
	m.mistake, err = settings.ProjectMistake(m.ReadProject(m.target))
	return err
}

func (m *proposing) signIn(signedIn *git.Repo) error {
	name := m.forgejo.FullName()
	m.targetPlace = place{git: signedIn, at: m.forgejo.Address(name), name: git.Remote, fullName: name}
	m.pushPlace = m.targetPlace
	if !m.Settings.Session.Fork {
		return nil
	}
	fork, found, err := m.forgejo.OwnFork()
	if err != nil {
		return err
	}
	if !found {
		return errors.New("this session's account has no fork of " + name)
	}
	m.pushPlace = place{git: signedIn, at: m.forgejo.Address(fork), name: fork, fullName: fork}
	return nil
}

func (m *proposing) findAtPushPlace(s *sending) error {
	ref := "refs/heads/" + s.branch
	refs, err := m.pushPlace.git.Git("ls-remote", m.pushPlace.at, ref)
	if err != nil {
		return err
	}
	for line := range strings.Lines(refs) {
		if commit, name, _ := strings.Cut(strings.TrimSpace(line), "\t"); name == ref {
			s.remoteCommit = commit
		}
	}
	if m.forgejo == nil {
		return nil
	}
	pulls, err := m.forgejo.OpenPulls(m.target, m.pushPlace.fullName)
	if err != nil {
		return err
	}
	for _, pull := range pulls {
		// a pull request can also come from a push to refs/for/, and then only looks like one of this branch
		if pull.Head.Ref == s.branch && s.remoteCommit != "" {
			s.open = &pull
		}
	}
	return nil
}

func (m *proposing) losesNothing(s *sending) error {
	mine, how := []string{s.local}, "--no-rebase"
	// a branch may replace what it had once, but not one with a merge: the forge can have a later merge, also from here
	if !s.asIs {
		how = "--rebase"
		had, _ := m.Repo.Git("rev-list", "--walk-reflogs", "refs/heads/"+s.branch)
		mine = append(mine, strings.Fields(had)...)
	}
	if s.remoteCommit == "" || m.holds(s.remoteCommit, mine...) {
		return nil
	}
	hint, err := m.commandInBranch(s.branch, "pull", how, m.pushPlace.at, s.branch)
	if err != nil {
		return err
	}
	return output.CommandProblem(fmt.Sprintf("%s on %s has commits that aren't here", s.branch, m.pushPlace.name), hint)
}

// the target branch counts as one of the others
func (m *proposing) holds(tip string, others ...string) bool {
	arguments := []string{"rev-list", "--max-count=1", "--ignore-missing", tip, "--not", m.targetCommit}
	lost, err := m.Repo.Git(append(arguments, others...)...)
	return err == nil && lost == "" && m.Repo.Exists(tip)
}

func (m *proposing) replaceable(s *sending, number int) error {
	if s.remoteCommit == "" || m.holds(s.remoteCommit) || m.ownMerge(s) {
		return nil
	}
	hint := git.Shown("switch", s.branch) + " && " + git.Shown("pull", "--ff-only")
	if !m.Repo.Includes(s.remoteCommit, s.theirs) {
		hint += " && " + git.Shown("merge", s.theirs)
	}
	return output.CommandProblem(fmt.Sprintf("%s has commits that cortex pr %d would remove", s.branch, number), hint)
}

func (m *proposing) pushedHere(branch, commit string) bool {
	// the second part is what git writes into the reflog after a push from here
	moves, _ := m.Repo.Git("log", "--walk-reflogs", "--no-show-signature", "--format=%H %gs", git.TrackingRef(branch))
	return slices.Contains(strings.Split(moves, "\n"), commit+" update by push")
}

func (m *proposing) ownMerge(s *sending) bool {
	own, err := m.own(s.remoteCommit)
	if err != nil || len(own) != 1 {
		return false
	}
	names, _ := m.Repo.Git("rev-parse", s.remoteCommit+"^{tree}", s.remoteCommit+"^@")
	parts := strings.Fields(names)
	if len(parts) != 3 {
		return false
	}
	tree, err := m.Repo.Git("merge-tree", "--write-tree", "--no-messages", parts[1], parts[2])
	// nobody changed the merge, and it was pushed from here or brought only commits of the pull request
	return err == nil && tree == parts[0] &&
		(m.pushedHere(s.branch, s.remoteCommit) || m.holds(parts[2], s.theirs))
}
