// Where the target branch comes from and where the branch goes: the remote, or in a session the forge over HTTPS and
// the fork of the session's account.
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
	"cortex/internal/way"
)

// place is a repo as git reaches it.
type place struct {
	// git is the repo here, signed in at the forge if the place needs it.
	git *git.Repo
	// at is the remote's name, or the address, and name how cortex names the place.
	at, name string
	// repo is its name on the forge, as owner/repo.
	repo string
}

// connect finds the forge, the places and the target branch, and fetches the remote's branches.
func (m *proposing) connect() error {
	if !m.Remote {
		return errors.New("remote '" + way.Remote + "' not found")
	}
	file, setting := m.Settings.Forge.TokenFile, settings.ForgeToken
	if m.session {
		file, setting = m.Settings.Session.TokenFile, settings.SessionToken
		if file == "" {
			return errors.New(setting + " is not set, so this session can't open pull requests")
		}
	}
	m.from = place{git: m.Repo, at: way.Remote, name: way.Remote}
	m.to = m.from
	origin, err := m.Repo.Git("remote", "get-url", way.Remote)
	if err != nil {
		return err
	}
	address := m.Settings.Forge.URL
	owner, repo, there := forge.Locate(address, origin)
	switch {
	case address == "":
		m.noForge = "forge.url not set"
	case !there:
		m.noForge = way.Remote + " is on another host than forge.url"
	case file == "":
		return errors.New(setting + " is not set, and forge.url needs it")
	default:
		token, err := forge.ReadToken(string(file), setting)
		if err != nil {
			return err
		}
		m.forgejo = forge.NewForgejo(address, owner, repo, token)
		m.to.repo = m.forgejo.Name()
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
	return m.fetch()
}

// signIn has a session reach the forge over HTTPS with its own key, and push into the fork of the key's account if
// session.fork is set.
func (m *proposing) signIn(signedIn *git.Repo) error {
	name := m.forgejo.Name()
	m.from = place{git: signedIn, at: m.forgejo.Address(name), name: way.Remote, repo: name}
	m.to = m.from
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
	m.to = place{git: signedIn, at: m.forgejo.Address(fork), name: fork, repo: fork}
	return nil
}

// fetch brings the remote-tracking branches up to date, and finds the remote's default branch.
func (m *proposing) fetch() error {
	if m.from.at == way.Remote {
		if err := m.Fetch(); err != nil {
			return err
		}
	} else if _, err := m.from.git.Git("fetch", "--quiet", "--prune", "--no-tags", m.from.at,
		"+refs/heads/*:"+m.Ref("*")); err != nil {
		return err
	}
	refs, err := m.from.git.Git("ls-remote", "--symref", m.from.at, "HEAD")
	if err != nil {
		return err
	}
	for line := range strings.Lines(refs) {
		if branch, ok := strings.CutPrefix(line, "ref: refs/heads/"); ok && strings.HasSuffix(branch, "\tHEAD\n") {
			m.target = strings.TrimSuffix(branch, "\tHEAD\n")
		}
	}
	if m.target == "" {
		return errors.New(way.Remote + " has no default branch")
	}
	onto, found := m.Repo.Resolved(m.Ref(m.target))
	if !found {
		return errors.New(m.Name(m.target) + " not found")
	}
	m.onto = onto
	return nil
}

// find looks up what the branch is where it goes: its commit there, and its open pull request.
func (m *proposing) find(s *sending) error {
	ref := "refs/heads/" + s.branch
	refs, err := m.to.git.Git("ls-remote", m.to.at, ref)
	if err != nil {
		return err
	}
	for line := range strings.Lines(refs) {
		if commit, name, _ := strings.Cut(strings.TrimSpace(line), "\t"); name == ref {
			s.there = commit
		}
	}
	if m.forgejo == nil {
		return nil
	}
	pulls, err := m.forgejo.OpenPulls(m.target, m.to.repo)
	if err != nil {
		return err
	}
	for _, pull := range pulls {
		// a pull request can also come from a push to refs/for/, and then only looks like one of this branch
		if pull.Head.Ref == s.branch && s.there != "" {
			s.open = &pull
		}
	}
	return nil
}

// wasHere makes sure that the push loses no commit that the branch has where it goes. A branch with a merge has to have
// them all, also those that this repo pushed itself, such as a later merge of the pull request that it merges. Any
// other one may replace what the target branch has, or what the local branch had once.
func (m *proposing) wasHere(s *sending) error {
	mine, how := []string{s.local}, "--no-rebase"
	if !s.asIs {
		how = "--rebase"
		had, _ := m.Repo.Git("rev-list", "--walk-reflogs", "refs/heads/"+s.branch)
		mine = append(mine, strings.Fields(had)...)
	}
	if s.there == "" || m.holds(s.there, mine...) {
		return nil
	}
	hint, err := m.inBranch(s.branch, "pull", how, m.to.at, s.branch)
	if err != nil {
		return err
	}
	return output.CommandProblem(fmt.Sprintf("%s on %s has commits that aren't here", s.branch, m.to.name), hint)
}

// holds tells whether the target branch and the other commits have every commit that tip has.
func (m *proposing) holds(tip string, others ...string) bool {
	arguments := []string{"rev-list", "--max-count=1", "--ignore-missing", tip, "--not", m.onto}
	lost, err := m.Repo.Git(append(arguments, others...)...)
	return err == nil && lost == "" && m.Repo.Exists(tip)
}

// replaceable makes sure that the merge of someone else's pull request replaces nothing but the one of an earlier run, or
// what the target branch has.
func (m *proposing) replaceable(s *sending, number int) error {
	if s.there == "" || m.holds(s.there) || m.ownMerge(s) {
		return nil
	}
	hint := git.Shown("switch", s.branch) + " && " + git.Shown("pull", "--ff-only")
	if !m.includes(s.there, s.theirs) {
		hint += " && " + git.Shown("merge", s.theirs)
	}
	return output.CommandProblem(fmt.Sprintf("%s has commits that cortex pr %d would remove", s.branch, number), hint)
}

// pushedHere tells whether the commit was pushed from this repo as the branch.
func (m *proposing) pushedHere(branch, commit string) bool {
	// the second part is what git writes into the reflog after a push from here
	moves, _ := m.Repo.Git("log", "--walk-reflogs", "--no-show-signature", "--format=%H %gs", m.Ref(branch))
	return slices.Contains(strings.Split(moves, "\n"), commit+" update by push")
}

// ownMerge tells whether the branch where it goes is the merge of an earlier run, which may be replaced: all the target
// branch lacks is one merge that holds only what git makes of its two parents, and it was pushed from here or brought
// nothing but commits of the pull request.
func (m *proposing) ownMerge(s *sending) bool {
	own, err := m.own(s.there)
	if err != nil || len(own) != 1 {
		return false
	}
	names, _ := m.Repo.Git("rev-parse", s.there+"^{tree}", s.there+"^@")
	parts := strings.Fields(names)
	if len(parts) != 3 {
		return false
	}
	tree, err := m.Repo.Git("merge-tree", "--write-tree", "--no-messages", parts[1], parts[2])
	return err == nil && tree == parts[0] &&
		(m.pushedHere(s.branch, s.there) || m.holds(parts[2], s.theirs))
}
