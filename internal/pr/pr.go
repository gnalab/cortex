// Package pr is cortex pr: a branch into the remote's default branch as a pull request, up to date, checked and
// pushed.
package pr

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"

	"cortex/internal/forge"
	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/settings"
	"cortex/internal/way"
)

// The command's name, which its last step has too, and those of the steps before and after the checks.
const (
	Name       = "pr"
	rebaseStep = "rebase"
	pushStep   = "push"
)

const usage = "cortex pr [<branch> | <pull request number>] [<options>]"

const help = "usage: " + usage + `

Brings a branch up to date, runs the checks, pushes it, and opens or updates its pull request.

  <branch>        default: the current one
  <number>        a pull request by someone else: shows it, always asks, and opens yours with it
  --text <file>   its title and text, written like a commit message
                  default: those of the first commit; an open one keeps its own
  --yes           doesn't ask; not with a number
  --dry-run       lists the git commands, changes nothing`

// Run is cortex pr in the current repo.
func Run(p *output.Printer, arguments []string) int {
	options := flag.NewFlagSet(Name, flag.ContinueOnError)
	options.SetOutput(io.Discard)
	file := ""
	options.Func("text", "", func(value string) error {
		if value == "" {
			return errors.New("no file")
		}
		file = value
		return nil
	})
	yes := options.Bool("yes", false, "")
	dryRun := options.Bool("dry-run", false, "")
	names, err := way.Parse(options, arguments)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(p.Out, help)
		return 0
	}
	name := ""
	if len(names) > 0 {
		name = names[0]
	}
	number, notANumber := strconv.Atoi(name)
	isNumber := notANumber == nil && number > 0
	switch {
	case err != nil || len(names) > 1:
		err = output.UsageError("pr takes a branch or the number of a pull request, --text, --yes and --dry-run", usage)
	case isNumber && file != "":
		err = output.UsageError("--text goes with a branch, not with a number", usage)
	case isNumber && *yes:
		err = output.UsageError("--yes doesn't go with a number: someone else's pull request always asks", usage)
	}
	if err != nil {
		p.Error(err)
		return p.Code()
	}
	w, err := way.Open(p)
	if err != nil {
		p.Error(err)
		return p.Code()
	}
	m := &proposing{Way: w, yes: *yes, dryRun: *dryRun, session: way.InSession()}
	m.signs = !m.session && w.Signs()
	if isNumber {
		err = m.stranger(name, number)
	} else {
		err = m.branch(name, file)
	}
	if err != nil {
		p.Error(err)
	}
	return p.Code()
}

type proposing struct {
	*way.Way
	yes, dryRun bool
	// session tells whether cortex runs in a session, which has a key of its own, signs nothing and is asked nothing.
	session bool
	// signs tells whether git is set to sign commits.
	signs bool
	// from is the repo with the target branch, and to the one the branch is pushed into.
	from, to place
	// forgejo takes the pull request; without one, noForge says why.
	forgejo *forge.Forgejo
	noForge string
	// target is the remote's default branch, and onto its commit.
	target, onto string
	// mistake is what is wrong with the project's file there, if anything is; its settings don't count then.
	mistake *settings.Error
}

// sending is a branch on its way out.
type sending struct {
	branch string
	// local is the commit the local branch has, there the one it has where it goes, each empty without one; commit is
	// the one that goes out. A pull request of someone else has no local branch, and theirs is its last commit.
	local, there, commit, theirs string
	// asIs tells whether the branch has a merge commit. A rebase or a new signature would give the commits it brought new
	// hashes, or lose what was changed in it, so such a branch goes out as it is and replaces nothing.
	asIs bool
	// open is its pull request, if one is open.
	open  *forge.Pull
	words message
}

// branch brings a branch up to date, checks it, pushes it and opens or updates its pull request.
func (m *proposing) branch(name, file string) error {
	if name == "" {
		var err error
		if name, err = m.Current(usage); err != nil {
			return err
		}
	}
	tip, found := m.Repo.Resolved("refs/heads/" + name)
	if !found {
		return output.UsageError("branch '"+name+"' not found", usage)
	}
	var given message
	if file != "" {
		var err error
		if given, err = readMessage(file); err != nil {
			return err
		}
	}
	if err := m.connect(); err != nil {
		return err
	}
	if name == m.target {
		return output.UsageError(name+" can't go into itself", usage)
	}
	commits, err := m.count(name, tip)
	if err != nil {
		return err
	}
	s := &sending{branch: name, local: tip}
	if s.asIs, err = m.merges(tip); err != nil {
		return err
	}
	if err := m.find(s); err != nil {
		return err
	}
	if err := m.wasHere(s); err != nil {
		return err
	}
	repo, err := m.Repo.Name()
	if err != nil {
		return err
	}
	m.P.Head(repo, fmt.Sprintf("%s -> %s, %s", name, m.target, output.Count(commits, "commit")))
	at, remove, err := m.Worktree(tip)
	if err != nil {
		return err
	}
	defer remove()
	if s.commit, err = m.rebased(at, s); err != nil {
		return err
	}
	if _, err := m.count(name, s.commit); err != nil {
		return err
	}
	if err := m.project(m.Repo, s.commit, name); err != nil {
		return err
	}
	// before the checks, so that nobody waits for them in vain
	moves := s.commit != tip
	if !moves && m.signs && !s.asIs {
		if moves, err = m.unsigned(tip); err != nil {
			return err
		}
	}
	if moves {
		if _, err := m.Following(name, tip, s.commit); err != nil {
			return err
		}
	}
	if !m.Check(at, m.onto) {
		return nil
	}
	switch {
	case file != "":
		s.words = given
	case s.open != nil:
		s.words = openMessage(s.open)
	default:
		if s.words, err = m.firstMessage(s.commit); err != nil {
			return err
		}
	}
	return m.propose(s)
}

// propose signs the branch unless it has a merge, shows what goes out, asks, and sends it.
func (m *proposing) propose(s *sending) error {
	unsigned, err := m.unsigned(s.commit)
	if err != nil {
		return err
	}
	checked, signs := s.commit, m.signs && unsigned && !s.asIs
	var failed error
	if signs && !m.dryRun {
		var signed string
		if signed, failed = m.sign(checked); failed == nil {
			s.commit = signed
		}
	}
	if m.nothingNew(s) && !(signs && m.dryRun) {
		if failed != nil {
			m.signingFailed(failed)
		}
		return m.send(s)
	}
	if !m.session {
		if m.forgejo != nil {
			m.showWords(s.words)
		}
		stat, err := m.Repo.Stat(m.onto, checked)
		if err != nil {
			return err
		}
		if stat != "" {
			m.P.Line(stat)
		}
	}
	if err := m.widening(m.Repo, m.onto, checked); err != nil {
		return err
	}
	if failed != nil {
		m.signingFailed(failed)
	}
	var commands []string
	if m.dryRun {
		m.noRequest()
		if checked != s.local || signs {
			commands = append(commands, m.anewShown(signs, s.branch))
		}
		if checked != s.there || signs {
			commands = append(commands, m.pushShown(s))
		}
		commands = append(commands, m.request(s)...)
	}
	if !m.Confirm(capitalized(m.action(s)), commands, m.yes || m.session, m.dryRun) {
		return nil
	}
	return m.send(s)
}

// showWords shows the title and the text of a pull request.
func (m *proposing) showWords(words message) {
	for _, line := range words.lines() {
		m.P.Line(line)
	}
}

// project makes sure that the project's file has no mistake as it goes out, at a revision of repo that an error calls
// name, unless the target branch has the same one. If only the target branch has one, that is a warning.
func (m *proposing) project(repo *git.Repo, revision, name string) error {
	file, err := settings.ProjectFile(m.Memory, m.Repo)
	if err != nil {
		return err
	}
	if m.mistake != nil && file == "" {
		// it lies in another repo, where this doesn't correct it
		return m.mistake
	}
	if err := settings.CheckProject(repo, file, revision, name); err != nil {
		var mistake *settings.Error
		if m.mistake != nil && errors.As(err, &mistake) && mistake.Line == m.mistake.Line && mistake.Text == m.mistake.Text {
			return m.mistake
		}
		return err
	}
	if m.mistake != nil {
		m.mistake.Warn(m.P)
	}
	return nil
}

// widening shows what the change from..to in repo, which holds the objects of the repo merged into, does to the
// project's file.
func (m *proposing) widening(repo *git.Repo, from, to string) error {
	file, err := settings.ProjectFile(m.Memory, m.Repo)
	if err != nil {
		return err
	}
	return settings.ShowWidening(m.P, repo, file, from, to)
}
