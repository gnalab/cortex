// Package way holds the git steps that cortex merge and cortex review share on the way from a branch to main.
package way

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"cortex/internal/check"
	"cortex/internal/git"
	"cortex/internal/memory"
	"cortex/internal/output"
	"cortex/internal/process"
	"cortex/internal/settings"
)

// Remote is the remote that dev and main are pushed to.
const Remote = "origin"

// The names of the steps that merge, review and save share, as their rows name them.
const (
	PushStep   = "push"
	MergeStep  = "merge"
	DeleteStep = "delete"
	statusStep = "status"
)

// Way is a repo on its way to main: its settings, its memory, and whether it has a remote.
type Way struct {
	P        *output.Printer
	Repo     *git.Repo
	Settings settings.Settings
	Memory   memory.Memory
	// Remote tells whether the repo has the remote origin; without it, dev and main are the local branches.
	Remote bool
}

// Open is the way of the repo in the current folder.
func Open(p *output.Printer) (*Way, error) {
	repo, err := git.Here()
	if err != nil {
		return nil, err
	}
	found, memory, err := settings.ForRepo(repo)
	if err != nil {
		return nil, err
	}
	_, err = repo.Git("config", "--get", "remote."+Remote+".url")
	return &Way{P: p, Repo: repo, Settings: found, Memory: memory, Remote: err == nil}, nil
}

// Fetch brings the remote's branches up to date; it changes nothing but the remote-tracking refs.
func (w *Way) Fetch() error {
	if !w.Remote {
		return nil
	}
	// branches the forge deleted, such as a merged pull request's, go from the remote-tracking refs too
	_, err := w.Repo.Git("fetch", "--quiet", "--prune", Remote)
	return err
}

// Ref is the ref a branch has as last pushed, or the local branch without a remote.
func (w *Way) Ref(branch string) string {
	if w.Remote {
		return "refs/remotes/" + Remote + "/" + branch
	}
	return "refs/heads/" + branch
}

// Name is a ref as the owner would type it.
func (w *Way) Name(branch string) string {
	if w.Remote {
		return Remote + "/" + branch
	}
	return branch
}

// Commit returns the commit a branch has as last pushed, or an error that names it.
func (w *Way) Commit(branch string) (string, error) {
	commit, err := w.Repo.Git("rev-parse", "--verify", "--quiet", w.Ref(branch)+"^{commit}")
	if err != nil {
		return "", w.Missing(w.Name(branch))
	}
	return commit, nil
}

// Missing is the error for a branch that cortex needs and doesn't find, named as given.
func (w *Way) Missing(name string) error {
	return output.Problem(name+" not found", "cortex needs the branches "+w.Settings.Branches.Dev+" and "+
		w.Settings.Branches.Main)
}

// Worktree checks out a commit in a temporary folder of its own, and returns it with the function that removes it.
func (w *Way) Worktree(commit string) (*git.Repo, func(), error) {
	return w.worktree(commit, nil)
}

// WorktreeApart is Worktree for someone else's commit: git apart from the owner's settings writes its files, so no
// filter or conversion that a setting or an attribute names runs on them, and the check sees the files the change
// showed.
func (w *Way) WorktreeApart(commit string, apart *git.Apart) (*git.Repo, func(), error) {
	return w.worktree(commit, apart)
}

func (w *Way) worktree(commit string, apart *git.Apart) (*git.Repo, func(), error) {
	folder, err := os.MkdirTemp("", "cortex-worktree-")
	if err != nil {
		return nil, nil, err
	}
	// an interrupt removes it as well, with its entry in git worktree list
	remove := process.Temporary(func() {
		w.Repo.Git("worktree", "remove", "--force", folder)
		os.RemoveAll(folder)
		w.Repo.Git("worktree", "prune")
	})
	add := []string{"worktree", "add", "--quiet", "--detach"}
	if apart != nil {
		add = append(add, "--no-checkout")
	}
	if _, err := w.Repo.Git(append(add, folder, commit)...); err != nil {
		remove()
		return nil, nil, err
	}
	at, err := git.Open(folder)
	if err != nil {
		remove()
		return nil, nil, err
	}
	if apart != nil {
		index, err := at.Index()
		if err == nil {
			err = apart.CheckOut(commit, folder, index)
		}
		if err != nil {
			remove()
			return nil, nil, err
		}
	}
	return at, remove, nil
}

// Check runs the repo's check in a checkout of what goes onto target, and tells whether it passed. A change that removes the flake the default check needs fails, since nothing would be checked.
func (w *Way) Check(at *git.Repo, target string) bool {
	command := w.Settings.Repo.Check
	if settings.WithoutFlake(command, at.Top) {
		_, had, err := w.Repo.File(target, settings.FlakeFile)
		if err != nil {
			w.P.Error(err)
			return false
		}
		if had {
			w.P.Failed(check.Step, settings.FlakeFile+" removed", "the checks need it")
			return false
		}
	}
	_, passed := check.Command(w.P, at, command)
	return passed
}

// CommitTree is the command that makes a commit of a tree; commit.gpgSign doesn't apply to commit-tree, so it signs
// with -S where that is set.
func (w *Way) CommitTree(tree string, parents []string, message string) []string {
	arguments := []string{"commit-tree"}
	if signing, _ := w.Repo.Git("config", "--type=bool", "commit.gpgSign"); signing == "true" {
		arguments = append(arguments, "-S")
	}
	arguments = append(arguments, tree)
	for _, parent := range parents {
		arguments = append(arguments, "-p", parent)
	}
	return append(arguments, "-m", message)
}

// Plan is what will happen: what it is about, with an empty line where a gap goes, and the commands and requests
// that do it, which only a dry run lists.
type Plan struct {
	Lines, Commands []string
}

// Confirm shows the plan and asks the question, which names the action; with yes it doesn't ask, and a dry run lists
// the commands instead.
func (w *Way) Confirm(question string, plan Plan, yes, dryRun bool) bool {
	for _, line := range plan.Lines {
		if line == "" {
			w.P.Gap()
		} else {
			w.P.Line(line)
		}
	}
	if !dryRun {
		return yes || w.P.Ask(question)
	}
	for _, command := range plan.Commands {
		w.P.Command(command)
	}
	return false
}

// CheckedOut is the folder of the worktree that has the branch checked out, or "".
func (w *Way) CheckedOut(branch string) (string, error) {
	list, err := w.Repo.Git("worktree", "list", "--porcelain")
	if err != nil {
		return "", err
	}
	folder := ""
	for line := range strings.Lines(list) {
		line = strings.TrimSuffix(line, "\n")
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			folder = path
		}
		if line == "branch refs/heads/"+branch {
			return folder, nil
		}
	}
	return "", nil
}

// Follow is a local branch that comes along when cortex moves the branch on from old to new.
type Follow struct {
	w                *Way
	branch, old, new string
	// worktree has the branch checked out; its files that new changes come along.
	worktree string
	// apart writes them, if new is someone else's.
	apart *git.Apart
}

// Following tells how a local branch comes along to new. One that is gone or elsewhere than at old is an error; one
// checked out in a worktree has to have the files that new changes as they are at old, there and in its index.
func (w *Way) Following(branch, old, new string) (*Follow, error) {
	return w.following(branch, old, new, nil)
}

// FollowingApart is Following for someone else's commit: git apart from the owner's settings writes the files of the
// worktree that has the branch checked out, as in WorktreeApart.
func (w *Way) FollowingApart(branch, old, new string, apart *git.Apart) (*Follow, error) {
	return w.following(branch, old, new, apart)
}

func (w *Way) following(branch, old, new string, apart *git.Apart) (*Follow, error) {
	f := &Follow{w: w, branch: branch, old: old, new: new, apart: apart}
	local, err := w.Repo.Git("rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	switch {
	case err != nil:
		return nil, fmt.Errorf("branch '%s' not found, expected at %s", branch, git.Short(old))
	case local != old:
		return nil, fmt.Errorf("%s points to %s, expected %s", branch, git.Short(local), git.Short(old))
	}
	if f.worktree, err = w.CheckedOut(branch); err != nil || f.worktree == "" {
		return f, err
	}
	at, err := git.Open(f.worktree)
	if err != nil {
		return nil, err
	}
	// files only touched since the index was written would otherwise count as changed
	at.Git("update-index", "-q", "--refresh")
	if _, err := at.Git("read-tree", "-m", "-u", "-n", old, new); err != nil {
		return nil, fmt.Errorf("%s is checked out in %s with changes that would be overwritten", branch,
			w.P.Paths(f.worktree))
	}
	return f, nil
}

// Commands are the git commands that move the branch, as shown.
func (f *Follow) Commands() []string {
	var commands []string
	if f.worktree != "" {
		commands = append(commands, git.Shown("-C", f.worktree, "read-tree", "-m", "-u", f.old, f.new))
	}
	return append(commands, git.Shown("update-ref", "refs/heads/"+f.branch, f.new))
}

// Run moves the branch, and the files of the worktree that has it checked out; if the branch moved meanwhile, the
// files go back, so that they, the index and the branch agree.
func (f *Follow) Run() error {
	var at *git.Repo
	if f.worktree != "" {
		var err error
		if at, err = f.files(); err != nil {
			return err
		}
		if _, err := at.Git("read-tree", "-m", "-u", f.old, f.new); err != nil {
			return err
		}
	}
	_, err := f.w.Repo.Git("update-ref", "refs/heads/"+f.branch, f.new, f.old)
	if err != nil && at != nil {
		if _, back := at.Git("read-tree", "-m", "-u", f.new, f.old); back != nil {
			return errors.Join(err, back)
		}
	}
	return err
}

// files is the git that writes the files of the worktree: the worktree's own, or git apart for it.
func (f *Follow) files() (*git.Repo, error) {
	at, err := git.Open(f.worktree)
	if err != nil || f.apart == nil {
		return at, err
	}
	index, err := at.Index()
	if err != nil {
		return nil, err
	}
	return f.apart.WorkTree(f.worktree, index), nil
}

// RunStatus shows what memory.status_command says about a branch, if it is set: its line as ok if it exits with 0,
// otherwise its output as it is. It decides nothing.
func (w *Way) RunStatus(branch string) error {
	command := w.Settings.Memory.StatusCommand
	if command == "" {
		return nil
	}
	name, err := w.Repo.Name()
	if err != nil {
		return err
	}
	text, code, err := process.Command{Dir: w.Repo.Top, Env: w.Repo.Env()}.Shell(
		command + " " + process.Quote(name) + " " + process.Quote(branch))
	if err != nil {
		return err
	}
	if code == 0 {
		w.P.Ok(statusStep, strings.TrimSpace(text))
	} else {
		w.P.Warning(fmt.Sprintf("memory.status_command exited with %d", code), output.Lines(text)...)
	}
	return nil
}

// Parse reads options wherever they stand among the other arguments, and returns those.
func Parse(options *flag.FlagSet, arguments []string) ([]string, error) {
	var rest []string
	for {
		if err := options.Parse(arguments); err != nil {
			return nil, err
		}
		if options.NArg() == 0 {
			return rest, nil
		}
		rest = append(rest, options.Arg(0))
		arguments = options.Args()[1:]
	}
}

// PullMerge is the message of the merge that takes a pull request of someone else into dev, as git writes it.
func PullMerge(number int, login, branch string) string {
	return fmt.Sprintf("Merge pull request #%d from %s/%s", number, login, branch)
}

var pullMerge = regexp.MustCompile(`^Merge pull request #(\d+) from [^/\s]+/\S+$`)

// PullMerged reads the number back from PullMerge's message.
func PullMerged(subject string) (int, bool) {
	match := pullMerge.FindStringSubmatch(subject)
	if match == nil {
		return 0, false
	}
	number, _ := strconv.Atoi(match[1])
	return number, true
}
