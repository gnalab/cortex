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

func (m *proposing) locate() (err error) {
	if m.originAddress, err = m.RemoteAddress(); err == nil {
		m.origin = forge.Locate(m.Settings.Forge.URL, m.originAddress)
	}
	return err
}

func (m *proposing) connect() (err error) {
	m.targetPlace = place{git: m.Repo, at: git.Remote, name: git.Remote}
	m.pushPlace = m.targetPlace
	if err := m.findAPI(); err != nil {
		return err
	}
	if m.target, m.targetCommit, err = m.FetchTarget(m.targetPlace.git, m.targetPlace.at); err != nil {
		return err
	}
	// what goes out may correct a mistake
	m.mistake, err = settings.ProjectMistake(m.ReadProject(m.target))
	return err
}

func (m *proposing) findAPI() error {
	file, setting := m.Settings.Forge.TokenFile, settings.ForgeToken
	if m.session {
		file, setting = m.Settings.Session.TokenFile, settings.SessionToken
		if file == "" {
			return errors.New(setting + " is not set, so this session can't open pull requests")
		}
	}
	forks, address := m.session && m.Settings.Session.Fork, m.Settings.Forge.URL
	switch {
	case forks && m.origin.WithoutForks():
		return errors.New("session.fork doesn't work on " + m.origin.Host)
	case m.origin.WithoutClient():
		m.noForge = "cortex doesn't open pull requests on " + m.origin.Host + " yet"
	case m.origin.AtForgeURL && file == "":
		return errors.New(setting + " is not set, and forge.url needs it")
	case m.origin.AtForgeURL:
		key, err := forge.ReadToken(string(file), setting)
		if err != nil {
			return err
		}
		m.useKey(key)
		if m.session {
			return m.signIn(key.SignedIn(m.Repo, address))
		}
	case forks && address == "":
		return errors.New("forge.url is not set, and session.fork needs it")
	case forks:
		return errors.New(anotherHost + ", and session.fork needs the forge")
	// a session only has the key that its setting names
	case m.origin.Known() && !m.session:
		key, found := forge.KeyFromGit(m.Repo, m.origin, m.originAddress)
		if !found {
			m.noForge = "git has no key for " + m.origin.Host
			return nil
		}
		m.useKey(key)
	case address == "":
		m.noForge = "forge.url not set"
	default:
		m.noForge = anotherHost
	}
	return nil
}

const anotherHost = git.Remote + " is on another host than forge.url"

func (m *proposing) useKey(key forge.Key) {
	m.api = forge.NewAPI(m.origin, key)
	m.pushPlace.fullName = m.origin.FullName
}

// true if the push and the link are left
func (m *proposing) goesOnWithout(err error) bool {
	var unusable forge.Unusable
	if !errors.As(err, &unusable) {
		return false
	}
	m.api, m.noForge = nil, unusable.Error()
	return true
}

func (m *proposing) signIn(signedIn *git.Repo) error {
	name := m.origin.FullName
	m.targetPlace = place{git: signedIn, at: m.api.Address(name), name: git.Remote, fullName: name}
	m.pushPlace = m.targetPlace
	if !m.Settings.Session.Fork {
		return nil
	}
	fork, found, err := m.api.OwnFork()
	if err != nil {
		return err
	}
	if !found {
		return errors.New("this session's account has no fork of " + name)
	}
	m.pushPlace = place{git: signedIn, at: m.api.Address(fork), name: fork, fullName: fork}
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
	if m.api == nil {
		return nil
	}
	pulls, err := m.api.OpenPulls(m.target, m.pushPlace.fullName, s.branch)
	if m.goesOnWithout(err) {
		return nil
	}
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
