// Package review is cortex review: the state of dev, or one commit of it, onto main as one commit once the check
// passes, with the entry as the commit's text.
package review

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"cortex/internal/forge"
	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/settings"
	"cortex/internal/way"
)

// The command's name, and that of its commit step.
const (
	Name       = "review"
	commitStep = "commit"
)

const usage = "cortex review [<commit>] [--yes] [--dry-run] [--depth <depth>]"

// Run is cortex review in the current repo.
func Run(p *output.Printer, arguments []string) int {
	options := flag.NewFlagSet(Name, flag.ContinueOnError)
	options.SetOutput(io.Discard)
	yes := options.Bool("yes", false, "")
	dryRun := options.Bool("dry-run", false, "")
	depth := options.String("depth", "", "")
	commits, err := way.Parse(options, arguments)
	if err != nil || len(commits) > 1 {
		p.Error(output.UsageError("review takes a commit, --yes, --dry-run and --depth", usage))
		return p.Code()
	}
	chosen, known := settings.ParseDepth(*depth)
	if *depth != "" && !known {
		p.Error(output.WrongCall(settings.DepthProblem(*depth, "--depth")))
		return p.Code()
	}
	w, err := way.Open(p)
	if err != nil {
		p.Error(err)
		return p.Code()
	}
	r := &reviewing{Way: w, yes: *yes, dryRun: *dryRun, depth: w.Settings.Review.Depth}
	if *depth != "" {
		r.depth = chosen
	}
	only := ""
	if len(commits) == 1 {
		only = commits[0]
	}
	if err := r.run(only); err != nil && !errors.Is(err, errStop) {
		p.Error(err)
	}
	return p.Code()
}

type reviewing struct {
	*way.Way
	yes, dryRun bool
	depth       settings.Depth
	onto        onto
	// forgejo takes the pull request; without a forge it is nil.
	forgejo *forge.Forgejo
	// name is the repo's.
	name string
}

// what is reviewed: the range of dev's commits, given to git log, and the tree that main gets.
type what struct {
	revisions []string
	from, to  string
	tree      string
	// checked is the commit the check runs on, with the files of tree.
	checked string
	// only is a single commit of dev, on top of main.
	only bool
}

func (r *reviewing) run(only string) error {
	if err := r.Fetch(); err != nil {
		return err
	}
	var err error
	if r.name, err = r.Repo.Name(); err != nil {
		return err
	}
	if r.forgejo, err = r.forge(); err != nil {
		return err
	}
	if r.forgejo != nil {
		open, err := r.open()
		if err != nil {
			return err
		}
		if open != nil {
			return r.goOn(open)
		}
	}
	branches := r.Settings.Branches
	dev, err := r.Commit(branches.Dev)
	if err != nil {
		return err
	}
	main, err := r.main()
	if err != nil {
		return err
	}
	r.onto = onto{repo: r.Repo, dev: dev, main: main, devName: branches.Dev, mainName: branches.Main}
	if err := r.onto.common(); err != nil {
		return err
	}
	if err := r.onto.lacking(); err != nil {
		return err
	}
	reviewed, err := r.what(only)
	if err != nil || reviewed == nil {
		return err
	}
	changes, err := r.changes(reviewed)
	if err != nil {
		return err
	}
	commits := ", " + output.Count(len(changes), "commit")
	if reviewed.only {
		commits = ""
	}
	r.P.Head(r.name, r.about(reviewed, commits))
	at, remove, err := r.Worktree(reviewed.checked)
	if err != nil {
		return err
	}
	passed := r.Check(at, r.onto.main)
	remove()
	if !passed {
		return nil
	}
	result, err := r.review(reviewed.from, reviewed.to)
	if err != nil {
		return err
	}
	if len(result.issues)+len(result.minor) > 0 {
		if err := r.handOverFindings(reviewed, result); err != nil {
			return err
		}
	}
	anyway := len(result.issues) > 0
	if anyway {
		if err := r.anyway(len(result.issues)); err != nil {
			return err
		}
	}
	pulls, err := r.onto.pulls(reviewed.revisions...)
	if err != nil {
		return err
	}
	key := r.start(reviewed)
	last, err := r.lastTry(key, reviewed.to)
	if err != nil {
		return err
	}
	for i := range changes {
		if last.to != "" {
			_, err := r.Repo.Git("merge-base", "--is-ancestor", changes[i].commit, last.to)
			changes[i].offered = err == nil
		}
	}
	proposed, err := r.confirm(propose(changes, pulls, last.confirmed))
	if err != nil {
		return err
	}
	if !r.dryRun {
		if err := r.keep(tried{key: key, to: reviewed.to, confirmed: proposed}); err != nil {
			return err
		}
	}
	return r.land(proposed, reviewed, pulls, summary(len(changes), result), anyway)
}

// main is the commit the new one goes on top of: main as pushed, or without a forge the local main, which it goes to.
func (r *reviewing) main() (string, error) {
	branch := r.Settings.Branches.Main
	if r.Settings.Forge.URL != "" {
		return r.Commit(branch)
	}
	commit, err := r.Repo.Git("rev-parse", "--verify", "--quiet", "refs/heads/"+branch+"^{commit}")
	if err != nil {
		return "", r.Missing("branch '" + branch + "'")
	}
	return commit, nil
}

// about is what the head says the review is about: dev, or the single commit, into main, and what follows.
func (r *reviewing) about(reviewed *what, after string) string {
	branches := r.Settings.Branches
	if reviewed != nil && reviewed.only {
		return git.Short(reviewed.to) + " -> " + branches.Main + after
	}
	return branches.Dev + " -> " + branches.Main + after
}

// upToDate is what the head says when main has everything already.
const upToDate = "already up to date"

// what is the whole of dev since the last review, or only the commit given.
func (r *reviewing) what(only string) (*what, error) {
	if only == "" {
		if r.onto.base == r.onto.dev {
			r.P.Head(r.name, r.about(nil, ", "+upToDate))
			return nil, nil
		}
		tree, err := r.Repo.Git("rev-parse", r.onto.dev+"^{tree}")
		return &what{revisions: []string{r.onto.base + ".." + r.onto.dev}, from: r.onto.base, to: r.onto.dev,
			tree: tree, checked: r.onto.dev}, err
	}
	commit, err := r.Repo.Git("rev-parse", "--verify", "--quiet", only+"^{commit}")
	if err != nil {
		return nil, output.UsageError("'"+only+"' is not a commit", usage)
	}
	if parents, err := r.Repo.Git("rev-list", "--parents", "--max-count=1", commit); err != nil {
		return nil, err
	} else if fields := strings.Fields(parents); len(fields) > 2 {
		second := git.Short(fields[2])
		return nil, output.WrongCall(output.Problem(git.Short(commit)+" is a merge commit, only its second parent "+
			second+" can be reviewed", "cortex review "+second))
	}
	tree, err := r.onto.only(commit)
	if err != nil {
		return nil, err
	}
	mainTree, err := r.Repo.Git("rev-parse", r.onto.main+"^{tree}")
	if err != nil {
		return nil, err
	}
	if tree == mainTree {
		r.P.Head(r.name, r.about(&what{to: commit, only: true}, ", "+upToDate))
		return nil, nil
	}
	// a commit of main's state to check out, which nothing refers to
	checked, err := r.Repo.Git("commit-tree", tree, "-p", r.onto.main, "-m", "the state for main")
	if err != nil {
		return nil, err
	}
	parent, err := r.Repo.Git("rev-parse", "--verify", "--quiet", commit+"^")
	if err != nil {
		return nil, errors.New(git.Short(commit) + " has no parent")
	}
	return &what{revisions: []string{"--no-walk", commit}, from: parent, to: commit, tree: tree,
		checked: checked, only: true}, err
}

// changes are the commits of the range that main doesn't have, oldest first, each with its pull request if it came
// with one.
func (r *reviewing) changes(reviewed *what) ([]change, error) {
	revisions := reviewed.revisions
	arguments := append([]string{"log", "--no-merges", "--reverse", "--topo-order", "--format=%H %s"}, revisions...)
	if revisions[0] != "--no-walk" {
		arguments = append(arguments, "--not", r.onto.main)
	}
	log, err := r.Repo.Git(arguments...)
	if err != nil {
		return nil, err
	}
	pulls, err := r.onto.pulls(revisions...)
	if err != nil {
		return nil, err
	}
	from := map[string]*pull{}
	for i := range pulls {
		commits, err := r.Repo.Git("rev-list", pulls[i].head, "--not", r.onto.main)
		if err != nil {
			return nil, err
		}
		for _, commit := range strings.Fields(commits) {
			from[commit] = &pulls[i]
		}
	}
	brought, err := r.onto.brought()
	if err != nil {
		return nil, err
	}
	var changes []change
	for line := range strings.Lines(log) {
		commit, subject, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		fresh, err := r.fresh(subject, commit, reviewed.from)
		if err != nil {
			return nil, err
		}
		changes = append(changes, change{commit: commit, subject: subject, pull: from[commit], fresh: fresh,
			onMain: r.onto.holds(commit, brought)})
	}
	// the owner's own first, since a pull request's commits are as old as their author made them
	slices.SortStableFunc(changes, func(a, b change) int { return boolOrder(a.pull != nil) - boolOrder(b.pull != nil) })
	return changes, nil
}

// fresh tells whether a commit is a fix of files that other commits of the range added: none of them was there at the
// start, and each was there before the fix. A fix that adds its own file isn't fresh.
func (r *reviewing) fresh(subject, commit, start string) (bool, error) {
	if weight(subject) != fixWeight {
		return false, nil
	}
	files, err := r.Repo.Paths("diff-tree", "-z", "--no-commit-id", "--name-only", "-r", commit)
	if err != nil || len(files) == 0 {
		return false, err
	}
	atStart, err := r.Repo.Paths(append([]string{"ls-tree", "-z", "-r", "--name-only", start, "--"}, files...)...)
	if err != nil || len(atStart) > 0 {
		return false, err
	}
	before, err := r.Repo.Paths(append([]string{"ls-tree", "-z", "-r", "--name-only", commit + "^", "--"}, files...)...)
	return len(before) == len(files), err
}

// land commits the state for main, with the message, onto main after the question, which a yes to merging anyway
// has answered already: with a forge through a pull request, without one onto the local main.
func (r *reviewing) land(p proposal, reviewed *what, pulls []pull, summary string, anyway bool) error {
	branches := r.Settings.Branches
	parents := []string{r.onto.main}
	for _, pull := range pulls {
		parents = append(parents, pull.head)
	}
	branch, left := "", ""
	if r.forgejo != nil {
		var err error
		if branch, left, err = r.branch(); err != nil {
			return err
		}
	}
	if r.dryRun {
		return r.showLanding(p, reviewed, parents, branch)
	}
	commit, err := r.Repo.Git(r.CommitTree(reviewed.tree, parents, p.message())...)
	if err != nil {
		return err
	}
	var specs []string
	var follows []*way.Follow
	if r.forgejo != nil {
		same, err := r.same(left, commit)
		if err != nil {
			return err
		}
		switch {
		case same:
			// what an earlier review pushed is the same commit, so that one goes on
			commit = left
		case left != "":
			specs = append(specs, "+"+commit+":refs/heads/"+branch)
		default:
			specs = append(specs, commit+":refs/heads/"+branch)
		}
	} else {
		follow, err := r.Following(branches.Main, r.onto.main, commit)
		if err != nil {
			return err
		}
		follows = append(follows, follow)
	}
	lines, err := r.shown(p, reviewed)
	if err != nil {
		return err
	}
	plan := way.Plan{Lines: lines}
	var commands []string
	if len(specs) > 0 {
		commands = append(commands, git.Shown(push(specs)...))
	}
	for _, follow := range follows {
		commands = append(commands, follow.Commands()...)
	}
	if r.forgejo != nil {
		commands = append(commands, r.requests(branch)...)
	}
	plan.Commands = commands
	if !r.Confirm("Merge into "+branches.Main, plan, r.yes || anyway, false) {
		return nil
	}
	if len(specs) > 0 {
		if _, err := r.Repo.Git(push(specs)...); err != nil {
			return err
		}
	}
	for _, follow := range follows {
		if err := follow.Run(); err != nil {
			return err
		}
	}
	if r.forgejo != nil {
		return r.pullRequest(branch, commit, p, summary)
	}
	r.P.Ok(commitStep, fmt.Sprintf("%s is now at %s", branches.Main, git.Short(commit)))
	return nil
}

// shown is what goes into main, as shown before the question: the commit's message, with an empty line between its
// paragraphs, and git's summary of the change.
func (r *reviewing) shown(p proposal, reviewed *what) ([]string, error) {
	lines := p.shown()
	stat, err := r.Repo.Stat(r.onto.main, reviewed.tree)
	if err != nil || stat == "" {
		return lines, err
	}
	if len(lines) > 1 {
		lines = append(lines, "")
	}
	return append(lines, stat), nil
}

// showLanding shows in a dry run what land would do, with the commit it would make named.
func (r *reviewing) showLanding(p proposal, reviewed *what, parents []string, branch string) error {
	const commitName, messageName = "<commit>", "<message>"
	commands := []string{git.Shown(r.CommitTree(reviewed.tree, parents, messageName)...)}
	if branch == "" {
		commands = append(commands, git.Shown("update-ref", "refs/heads/"+r.Settings.Branches.Main, commitName))
	} else {
		commands = append(commands, git.Shown(push([]string{commitName + ":refs/heads/" + branch})...))
		commands = append(commands, r.requests(branch)...)
	}
	lines, err := r.shown(p, reviewed)
	if err != nil {
		return err
	}
	r.Confirm("", way.Plan{Lines: lines, Commands: commands}, false, true)
	return nil
}

// push is the push of the refspecs to the remote, atomic if there are several: all of them or none.
func push(specs []string) []string {
	arguments := []string{"push"}
	if len(specs) > 1 {
		arguments = append(arguments, "--atomic")
	}
	return append(append(arguments, way.Remote), specs...)
}

func boolOrder(value bool) int {
	if value {
		return 1
	}
	return 0
}
