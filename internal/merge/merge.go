// Package merge is cortex merge: a finished branch, or a pull request from GitHub, into dev once the check passes.
package merge

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"cortex/internal/forge"
	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/settings"
	"cortex/internal/way"
)

// The command's name, and that of its own step.
const (
	Name       = "merge"
	rebaseStep = "rebase"
)

// The forms the command takes: all of them, and the one for a branch.
const (
	usage       = "cortex merge [<branch> | <pull request number>] [--yes] [--dry-run]"
	branchUsage = "cortex merge <branch>"
)

// Run is cortex merge in the current repo.
func Run(p *output.Printer, arguments []string) int {
	options := flag.NewFlagSet(Name, flag.ContinueOnError)
	options.SetOutput(io.Discard)
	yes := options.Bool("yes", false, "")
	dryRun := options.Bool("dry-run", false, "")
	names, err := way.Parse(options, arguments)
	if err != nil || len(names) > 1 {
		p.Error(output.UsageError("merge takes a branch or the number of a pull request, --yes and --dry-run", usage))
		return p.Code()
	}
	w, err := way.Open(p)
	if err != nil {
		p.Error(err)
		return p.Code()
	}
	m := &merging{Way: w, yes: *yes, dryRun: *dryRun}
	name := ""
	if len(names) == 1 {
		name = names[0]
	}
	if number, parsed := strconv.Atoi(name); parsed == nil && number > 0 {
		err = m.pull(name, number)
	} else {
		err = m.branch(name)
	}
	if err != nil {
		p.Error(err)
	}
	return p.Code()
}

type merging struct {
	*way.Way
	yes, dryRun bool
}

// branch rebases a branch onto dev where it isn't on top of it, checks the result and pushes it to dev.
func (m *merging) branch(name string) error {
	dev := m.Settings.Branches.Dev
	if name == "" {
		current, found := m.Repo.CheckedOut()
		if !found {
			return output.UsageError("not on a branch", branchUsage)
		}
		name = current
	}
	if name == dev || name == m.Settings.Branches.Main {
		return output.UsageError(name+" can't be merged into "+dev, branchUsage)
	}
	tip, err := m.Repo.Git("rev-parse", "--verify", "--quiet", "refs/heads/"+name+"^{commit}")
	if err != nil {
		return output.UsageError("branch '"+name+"' not found", branchUsage)
	}
	if err := m.Fetch(); err != nil {
		return err
	}
	onto, err := m.Commit(dev)
	if err != nil {
		return err
	}
	repo, err := m.Repo.Name()
	if err != nil {
		return err
	}
	count, err := m.Repo.Git("rev-list", "--count", onto+".."+tip)
	if err != nil {
		return err
	}
	commits, _ := strconv.Atoi(count)
	m.P.Head(repo, fmt.Sprintf("%s -> %s, %s", name, dev, output.Count(commits, "commit")))
	if err := m.RunStatus(name); err != nil {
		return err
	}
	at, remove, err := m.Worktree(tip)
	if err != nil {
		return err
	}
	defer remove()
	if _, err := at.Git("merge-base", "--is-ancestor", onto, tip); err != nil {
		if err := m.rebase(at, name, onto); err != nil {
			return err
		}
	}
	result, err := at.Git("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if !m.Check(at, onto) {
		return nil
	}
	moves, err := m.toDev(onto, result)
	if err != nil {
		return err
	}
	commands := moves.commands
	kept, err := m.CheckedOut(name)
	if err != nil {
		return err
	}
	if kept == "" {
		commands = append(commands, git.Shown("branch", "-D", name))
	}
	if err := m.shown(m.Repo, onto, result); err != nil {
		return err
	}
	if err := m.widening(m.Repo, onto, result); err != nil {
		return err
	}
	if !m.Confirm("Merge into "+dev, way.Plan{Commands: commands}, m.yes, m.dryRun) {
		return nil
	}
	if err := moves.run(); err != nil {
		return err
	}
	m.P.Ok(way.MergeStep, fmt.Sprintf("%s is now at %s", dev, git.Short(result)))
	if kept != "" {
		m.P.Skipped(way.DeleteStep, fmt.Sprintf("%s is checked out in %s", name, m.P.Paths(kept)))
		return nil
	}
	if _, err = m.Repo.Git("branch", "-D", name); err != nil {
		return err
	}
	m.P.Ok(way.DeleteStep, name)
	return nil
}

// shown are the commits from..to that go onto dev, each with its hash and subject, and git's summary of the change.
func (m *merging) shown(repo *git.Repo, from, to string) error {
	log, err := repo.Git("log", "--reverse", "--format=%h %s", from+".."+to)
	if err != nil {
		return err
	}
	stat, err := repo.Stat(from, to)
	if err != nil {
		return err
	}
	for line := range strings.Lines(log) {
		m.P.Line(strings.TrimSuffix(line, "\n"))
	}
	if stat != "" {
		m.P.Line(stat)
	}
	return nil
}

// rebase puts the branch on top of dev in its own checkout; a conflict stops it and names the files.
func (m *merging) rebase(at *git.Repo, name, onto string) error {
	if _, err := at.Git("rebase", "--quiet", onto); err == nil {
		m.P.Ok(rebaseStep, "onto "+m.Name(m.Settings.Branches.Dev))
		return nil
	}
	files, _ := at.Paths("diff", "--name-only", "-z", "--diff-filter=U")
	at.Git("rebase", "--abort")
	return output.Problem(fmt.Sprintf("%s conflicts with %s in %s", name, m.Settings.Branches.Dev,
		strings.Join(files, ", ")), "git rebase "+m.Name(m.Settings.Branches.Dev))
}

// widening shows what the change from..to in repo, which holds the objects of the repo merged into, does to the
// project's file.
func (m *merging) widening(repo *git.Repo, from, to string) error {
	file, err := settings.ProjectFile(m.Memory, m.Repo)
	if err != nil {
		return err
	}
	return settings.ShowWidening(m.P, repo, file, from, to)
}

// mergeName stands for the merge of a pull request in the commands a dry run lists, since it doesn't exist yet.
const mergeName = "<merge>"

// moves are the steps that bring a commit onto dev: a push, or the local branch without a remote.
type moves struct {
	commands []string
	run      func() error
}

func (m *merging) toDev(onto, result string) (moves, error) {
	dev := m.Settings.Branches.Dev
	if m.Remote {
		push := []string{"push", way.Remote, result + ":refs/heads/" + dev}
		return moves{commands: []string{git.Shown(push...)}, run: func() error {
			_, err := m.Repo.Git(push...)
			return err
		}}, nil
	}
	follow, err := m.Following(dev, onto, result)
	if err != nil {
		return moves{}, err
	}
	return moves{commands: follow.Commands(), run: follow.Run}, nil
}

// commits shows each commit of the hashes with its author and whole message as the commit holds them, since a line
// below the subject, such as Fixes #n, acts on GitHub once main has it, and git would re-encode or cut what it shows.
func (m *merging) commits(apart *git.Apart, hashes []string) error {
	for _, hash := range hashes {
		author, message, err := apart.Commit(hash)
		if err != nil {
			return err
		}
		lines := strings.Split(strings.TrimRight(message, "\n"), "\n")
		m.P.Line(git.Short(hash) + " " + lines[0])
		m.P.Detail("Author: " + author)
		body := lines[1:]
		for len(body) > 0 && body[0] == "" {
			body = body[1:]
		}
		for _, line := range body {
			m.P.Detail(line)
		}
	}
	return nil
}

// warnings names what in the change runs with the owner's rights, or hides: lines with hidden characters, files
// that become executable, the flake and its lock, which the checks run and use, and what runs on the owner's runners.
func (m *merging) warnings(changed []output.Changed) {
	for _, file := range changed {
		for _, line := range file.Hidden {
			m.P.Warning(fmt.Sprintf("%s:%d has hidden characters, shown as escapes", file.Path, line))
		}
	}
	for _, file := range changed {
		if file.Executable {
			m.P.Warning(file.Path + " becomes executable")
		}
	}
	for _, file := range changed {
		switch {
		case file.Path == settings.FlakeFile:
			m.P.Warning(file.Path + " changes, which the checks run")
		case file.Path == settings.FlakeLockFile:
			m.P.Warning(file.Path + " changes, which the checks use")
		case slices.ContainsFunc(forge.WorkflowFolders, func(folder string) bool {
			return strings.HasPrefix(file.Path, folder)
		}):
			m.P.Warning(file.Path + " changes, which runs on your runner")
		}
	}
}

// pull merges a pull request from GitHub into dev: its commits stay as they are, and nothing of it runs before the
// owner has seen it and said yes, also with --yes.
func (m *merging) pull(name string, number int) error {
	if m.Repo.Exists("refs/heads/" + name) {
		return errors.New(name + " is both a branch and a pull request number")
	}
	owner := m.Settings.Forge.Owner
	if owner == "" {
		return errors.New("forge.owner is not set in " + settings.UserFile())
	}
	repo, err := m.Repo.Name()
	if err != nil {
		return err
	}
	if err := m.Fetch(); err != nil {
		return err
	}
	dev, main := m.Settings.Branches.Dev, m.Settings.Branches.Main
	onto, err := m.Commit(dev)
	if err != nil {
		return err
	}
	base, err := m.Commit(main)
	if err != nil {
		return err
	}
	pull, err := forge.GitHubPull(owner, repo, number)
	if err != nil {
		return err
	}
	address := forge.GitHubRepo(owner, repo)
	if _, err := m.Repo.Git("fetch", "--quiet", address, forge.PullRef(number)); err != nil {
		return err
	}
	head, err := m.Repo.Git("rev-parse", "FETCH_HEAD^{commit}")
	if err != nil {
		return err
	}
	if head != pull.Head.SHA {
		return fmt.Errorf("#%d changed while it was fetched", number)
	}
	since, err := m.Repo.Git("merge-base", base, head)
	if err != nil {
		return fmt.Errorf("#%d and %s have unrelated histories", number, m.Name(main))
	}
	// the pull request is based on main, which shares only old history with dev, so main is the base of the merge
	merged, err := m.Repo.Git("merge-tree", "--write-tree", "--name-only", "--merge-base="+since, onto, head)
	if err != nil {
		// the tree, the files in conflict, then after an empty line git's messages
		files, _, _ := strings.Cut(merged, "\n\n")
		lines := strings.Split(files, "\n")
		if len(lines) < 2 {
			return err
		}
		return fmt.Errorf("#%d conflicts with %s in %s", number, dev, strings.Join(lines[1:], ", "))
	}
	tree := strings.SplitN(merged, "\n", 2)[0]
	// what it shows comes from git apart from the owner's settings and the repo's attributes, which could hide a part
	apart, err := m.Repo.Apart()
	if err != nil {
		return err
	}
	defer apart.Close()
	hashes, err := apart.Commits(since + ".." + head)
	if err != nil {
		return err
	}
	link := m.P.Link(fmt.Sprintf("#%d", number), pull.URL)
	m.P.Head(repo, fmt.Sprintf("%s by @%s -> %s, %s", link, pull.User.Login, dev, output.Count(len(hashes), "commit")),
		pull.Title)
	if err := m.commits(apart, hashes); err != nil {
		return err
	}
	stat, err := apart.Stat(onto, tree)
	if err != nil {
		return err
	}
	m.P.Line(stat)
	change, err := apart.Diff(onto, tree)
	if err != nil {
		return err
	}
	binaries := 0
	var failed error
	changed := m.P.Diff(change, func(path string, created bool) (string, string) {
		mode, size, found, err := apart.File(tree, path)
		if err != nil || !found {
			failed = errors.Join(failed, err)
			return "", ""
		}
		binaries++
		state, executable := "changed", "not executable"
		if created {
			state = "new"
		}
		if mode == git.ExecutableMode {
			executable = "executable"
		}
		return fmt.Sprintf("binary, %s, %s, %s", output.Size(size), state, executable),
			git.Shown("show", head+":"+path) + " | cat -v"
	})
	if failed != nil {
		return failed
	}
	if pull.State != "open" {
		m.P.Warning(fmt.Sprintf("pull request #%d is %s", number, pull.State))
	}
	m.warnings(changed)
	if err := m.widening(apart.Repo, onto, tree); err != nil {
		return err
	}
	if binaries > 0 {
		// someone else wrote it, and the checks run it with the owner's rights
		it := "it"
		if binaries > 1 {
			it = "them"
		}
		m.P.Warning(fmt.Sprintf("%s not shown; the checks may run %s", output.Count(binaries, "binary file"), it))
	}
	message := way.PullMerge(number, pull.User.Login, pull.Head.Ref)
	commitTree := m.CommitTree(tree, []string{onto, head}, message)
	commands := []string{git.Shown(commitTree...), m.Settings.Repo.Check + " # in a checkout of the merge"}
	var follow *way.Follow
	if m.Remote {
		commands = append(commands, git.Shown("push", way.Remote, mergeName+":refs/heads/"+dev))
	} else {
		// the merge doesn't exist yet, so the check of the local branch uses the tree in its place
		if follow, err = m.FollowingApart(dev, onto, tree, apart); err != nil {
			return err
		}
		commands = append(commands, git.Shown("update-ref", "refs/heads/"+dev, mergeName))
	}
	plan := way.Plan{Commands: commands}
	if !m.Confirm(fmt.Sprintf("Run checks and merge #%d into %s", number, dev), plan, false, m.dryRun) {
		return nil
	}
	commit, err := m.Repo.Git(commitTree...)
	if err != nil {
		return err
	}
	at, remove, err := m.WorktreeApart(commit, apart)
	if err != nil {
		return err
	}
	defer remove()
	if !m.Check(at, onto) {
		return nil
	}
	if m.Remote {
		if _, err := m.Repo.Git("push", way.Remote, commit+":refs/heads/"+dev); err != nil {
			return err
		}
	} else {
		if follow, err = m.FollowingApart(dev, onto, commit, apart); err != nil {
			return err
		}
		if err := follow.Run(); err != nil {
			return err
		}
	}
	m.P.Ok(way.MergeStep, fmt.Sprintf("%s is now at %s, with #%d", dev, git.Short(commit), number))
	return nil
}
