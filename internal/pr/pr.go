// Package pr is cortex pr: it brings a branch into the remote's default branch as a pull request.
package pr

import (
	"errors"
	"flag"
	"fmt"
	"strconv"

	"cortex/internal/forge"
	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/settings"
	"cortex/internal/way"
)

const (
	Name       = "pr"
	rebaseStep = "rebase"
	pushStep   = "push"
)

const usage = "cortex pr [<branch> | <pull request number>] [<options>]"

const help = "usage: " + usage + `

Brings a branch up to date, runs the checks, pushes it, and opens or updates its pull request,
or shows the link for opening it.

  <branch>        default: the current one
  <number>        a pull request by someone else: shows it, always asks, and opens it on the forge
  --text <file>   its title and text, written like a commit message
                  default: those of the first commit; an open one keeps its own
  --yes           doesn't ask; not with a number
  --dry-run       lists the git commands, changes nothing`

func Run(p *output.Printer, arguments []string) int {
	options := flag.NewFlagSet(Name, flag.ContinueOnError)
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
	names, helped, err := p.Parse(options, arguments, help)
	if helped {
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
	// a session has a key of its own, signs nothing and is asked nothing
	session                bool
	signs                  bool
	targetPlace, pushPlace place
	origin                 forge.Location
	// as git has it
	originAddress string
	// nil without one, and noForge says why
	api                  *forge.API
	noForge              string
	target, targetCommit string
	// in the project's file on the target branch; its settings don't count then
	mistake *settings.Error
}

type sending struct {
	branch string
	// each empty without one; theirs is the last commit of someone else's pull request
	local, remoteCommit, outgoing, theirs string
	// it has a merge commit: a rebase or a new signature would give what that brought new hashes, or lose changes in it
	asIs bool
	// the rebase applies commits again that the target branch had taken
	reapplies bool
	open      *forge.Pull
	words     message
}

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
	if err := m.locate(); err != nil {
		return err
	}
	if err := m.connect(); err != nil {
		return err
	}
	if name == m.target {
		return output.UsageError(name+" can't go into itself", usage)
	}
	commits, err := m.countNew(name, tip)
	if err != nil {
		return err
	}
	s := &sending{branch: name, local: tip}
	if s.asIs, err = m.hasMerge(tip); err != nil {
		return err
	}
	if err := m.findAtPushPlace(s); err != nil {
		return err
	}
	if err := m.losesNothing(s); err != nil {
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
	if s.outgoing, err = m.rebased(at, s); err != nil {
		return err
	}
	if _, err := m.countNew(name, s.outgoing); err != nil {
		return err
	}
	if err := m.checkProjectFile(m.Repo, s.outgoing, name); err != nil {
		return err
	}
	// before the checks, so that nobody waits for them in vain
	moves := s.outgoing != tip
	if !moves && m.signs && !s.asIs {
		if moves, err = m.hasUnsigned(tip); err != nil {
			return err
		}
	}
	if moves {
		if _, err := m.Following(name, tip, s.outgoing); err != nil {
			return err
		}
	}
	if !m.Check(at, m.targetCommit) {
		return nil
	}
	switch {
	case file != "":
		s.words = given
	case s.open != nil:
		s.words = openMessage(s.open)
	default:
		if s.words, err = m.firstMessage(s.outgoing); err != nil {
			return err
		}
	}
	return m.propose(s)
}

func (m *proposing) propose(s *sending) error {
	unsigned, err := m.hasUnsigned(s.outgoing)
	if err != nil {
		return err
	}
	checked, signs := s.outgoing, m.signs && unsigned && !s.asIs
	var failed error
	if signs && !m.dryRun {
		var signed string
		if signed, failed = m.signCommits(checked); failed == nil {
			s.outgoing = signed
		}
	}
	if m.nothingNew(s) && !(signs && m.dryRun) {
		if failed != nil {
			m.signingFailed(failed)
		}
		return m.send(s)
	}
	if !m.session {
		if m.api != nil {
			m.showWords(s.words)
		}
		stat, err := m.Repo.Stat(m.targetCommit, checked)
		if err != nil {
			return err
		}
		if stat != "" {
			m.P.Line(stat)
		}
	}
	if err := m.showWidening(m.Repo, m.targetCommit, checked); err != nil {
		return err
	}
	if failed != nil {
		m.signingFailed(failed)
	}
	var commands []string
	if m.dryRun {
		m.skipsRequest("")
		if checked != s.local || signs {
			commands = append(commands, m.rebaseShown(signs, s))
		}
		if checked != s.remoteCommit || signs {
			commands = append(commands, m.pushShown(s))
		}
		commands = append(commands, m.requestShown(s)...)
	}
	if !m.Confirm(capitalized(m.action(s)), commands, m.yes || m.session, m.dryRun) {
		return nil
	}
	return m.send(s)
}

func (m *proposing) showWords(words message) {
	for _, line := range words.lines() {
		m.P.Line(line)
	}
}

func (m *proposing) checkProjectFile(repo *git.Repo, revision, name string) error {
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
		// the target branch has the same one, so the error names that place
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

func (m *proposing) showWidening(repo *git.Repo, from, to string) error {
	file, err := settings.ProjectFile(m.Memory, m.Repo)
	if err != nil {
		return err
	}
	return settings.ShowWidening(m.P, repo, file, from, to)
}
