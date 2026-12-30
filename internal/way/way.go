// Package way holds a repo with its remote for cortex pr and cortex review, and the git steps that bring a branch there.
package way

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cortex/internal/check"
	"cortex/internal/git"
	"cortex/internal/hooks"
	"cortex/internal/memory"
	"cortex/internal/output"
	"cortex/internal/process"
	"cortex/internal/settings"
)

// Way is a repo on its way to its remote, with its settings and its memory. Until ReadProject, the settings are the
// user's alone and the memory is empty.
type Way struct {
	P        *output.Printer
	Repo     *git.Repo
	Settings settings.Settings
	Memory   memory.Memory
}

// Open is the way of the repo in the current folder.
func Open(p *output.Printer) (*Way, error) {
	repo, err := git.Here()
	if err != nil {
		return nil, err
	}
	found, err := settings.ForUser(repo)
	if err != nil {
		return nil, err
	}
	return &Way{P: p, Repo: repo, Settings: found}, nil
}

// Origin is the address of the remote.
func (w *Way) Origin() (string, error) {
	address, err := w.Repo.Git("remote", "get-url", git.Remote)
	if err != nil {
		return "", errors.New("remote '" + git.Remote + "' not found")
	}
	return address, nil
}

// Target brings the remote-tracking branches up to date, and returns the remote's default branch and the commit it has.
// The remote is reached as from and at: the repo here, signed in if that needs it, and the remote's name or its address.
func (w *Way) Target(from *git.Repo, at string) (branch, commit string, err error) {
	// branches the forge deleted, such as a merged pull request's, go from the remote-tracking refs too
	fetch := []string{"fetch", "--quiet", "--prune", at}
	if at != git.Remote {
		fetch = []string{"fetch", "--quiet", "--prune", "--no-tags", at, "+refs/heads/*:" + git.Tracking("*")}
	}
	if _, err := from.Git(fetch...); err != nil {
		return "", "", err
	}
	refs, err := from.Git("ls-remote", "--symref", at, "HEAD")
	if err != nil {
		return "", "", err
	}
	for line := range strings.Lines(refs) {
		if name, ok := strings.CutPrefix(line, "ref: refs/heads/"); ok && strings.HasSuffix(name, "\tHEAD\n") {
			branch = strings.TrimSuffix(name, "\tHEAD\n")
		}
	}
	if branch == "" {
		return "", "", errors.New(git.Remote + " has no default branch")
	}
	commit, found := w.Repo.Resolved(git.Tracking(branch))
	if !found {
		return "", "", errors.New(w.Name(branch) + " not found")
	}
	return branch, commit, nil
}

// ReadProject adds the project's settings and finds its memory, from the remote's default branch as Target brought it.
func (w *Way) ReadProject(branch string) error {
	var err error
	w.Settings, w.Memory, err = settings.AsPushed(w.Repo, branch)
	return err
}

// Current is the branch checked out; without one, the call lacks a name, and the error shows its usage.
func (w *Way) Current(usage string) (string, error) {
	branch, found := w.Repo.CheckedOut()
	if !found {
		return "", output.UsageError("not on a branch", usage)
	}
	return branch, nil
}

// InSession tells whether cortex runs in a session.
func InSession() bool {
	return os.Getenv(hooks.ProjectVariable) != ""
}

// NotInSession is the error of a call that only works outside a session, named as it is typed.
func NotInSession(call string) error {
	return errors.New(call + " runs on your machine, not in a session")
}

// Name is the remote-tracking branch as the owner would type it.
func (w *Way) Name(branch string) string {
	return git.Remote + "/" + branch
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
	return check.Command(w.P, at, command)
}

// Signs tells whether git is set to sign commits.
func (w *Way) Signs() bool {
	signing, _ := w.Repo.Git("config", "--type=bool", "commit.gpgSign")
	return signing == "true"
}

// CommitTree is the command that makes a commit of a tree; commit.gpgSign doesn't apply to commit-tree, so it signs
// with -S if it should.
func (w *Way) CommitTree(tree string, parents []string, message string, signs bool) []string {
	arguments := []string{"commit-tree"}
	if signs {
		arguments = append(arguments, "-S")
	}
	arguments = append(arguments, tree)
	for _, parent := range parents {
		arguments = append(arguments, "-p", parent)
	}
	return append(arguments, "-m", message)
}

// Same tells whether an earlier commit is the one made now: the same tree, parents and message. The hashes differ by
// the time, and a signature differs each time.
func (w *Way) Same(earlier, commit string) (bool, error) {
	if earlier == "" {
		return false, nil
	}
	parts := []string{}
	for _, c := range []string{earlier, commit} {
		part, err := w.Repo.Git("show", "--no-patch", "--no-show-signature", "--format=%T %P%n%B", c)
		if err != nil {
			return false, err
		}
		parts = append(parts, part)
	}
	return parts[0] == parts[1], nil
}

// ErrEmptyTitle is a text that comes back from Edit without a title, which stops the command.
var ErrEmptyTitle = errors.New("aborting due to empty title")

// Edit opens the text in the editor git uses, and returns it as saved.
func (w *Way) Edit(text string) (string, error) {
	file, err := os.CreateTemp("", "cortex-text-*.txt")
	if err != nil {
		return "", err
	}
	defer process.Temporary(func() { os.Remove(file.Name()) })()
	if _, err := file.WriteString(text); err != nil {
		return "", err
	}
	file.Close()
	editor, err := w.Repo.Git("var", "GIT_EDITOR")
	if err != nil {
		return "", err
	}
	// as git starts it: the editor's command line, with the file as its argument
	if err := (process.Command{Dir: w.Repo.Top, Env: w.Repo.Env()}).Attached(editor+` "$@"`, editor, file.Name()); err != nil {
		return "", err
	}
	edited, err := os.ReadFile(file.Name())
	return string(edited), err
}

// Confirm asks the question, which names the action; with yes it doesn't ask, and a dry run lists the commands and
// requests instead.
func (w *Way) Confirm(question string, commands []string, yes, dryRun bool) bool {
	if !dryRun {
		return yes || w.P.Ask(question)
	}
	for _, command := range commands {
		w.P.Command(command)
	}
	return false
}

// worktree is a folder of the repo with the branch checked out there, or "".
type worktree struct{ folder, branch string }

func (w *Way) worktrees() ([]worktree, error) {
	list, err := w.Repo.Paths("worktree", "list", "--porcelain", "-z")
	var found []worktree
	for _, line := range list {
		if folder, ok := strings.CutPrefix(line, "worktree "); ok {
			found = append(found, worktree{folder: folder})
		}
		if branch, ok := strings.CutPrefix(line, "branch refs/heads/"); ok {
			found[len(found)-1].branch = branch
		}
	}
	return found, err
}

// CheckedOut is the folder of the worktree that has the branch checked out, or "".
func (w *Way) CheckedOut(branch string) (string, error) {
	worktrees, err := w.worktrees()
	for _, tree := range worktrees {
		if tree.branch == branch {
			return tree.folder, nil
		}
	}
	return "", err
}

// underway are the files in which git notes the branches that a rebase or a bisect holds, for which a worktree counts
// as having no branch checked out. git branch --force refuses to move those.
var underway = []struct{ file, name string }{
	{"rebase-merge/head-name", "rebased"},
	{"rebase-merge/update-refs", "rebased"},
	{"rebase-apply/head-name", "rebased"},
	{"BISECT_START", "bisected"},
}

// free returns an error if a rebase or a bisect holds the branch, which would find it elsewhere when it goes on.
func (w *Way) free(branch string) error {
	worktrees, err := w.worktrees()
	if err != nil {
		return err
	}
	for _, tree := range worktrees {
		at, err := git.Open(tree.folder)
		if err != nil {
			// a worktree whose folder is gone
			continue
		}
		for _, state := range underway {
			path, err := at.Path(state.file)
			if err != nil {
				return err
			}
			content, _ := os.ReadFile(path)
			for line := range strings.Lines(string(content)) {
				if strings.TrimPrefix(strings.TrimSpace(line), "refs/heads/") == branch {
					return fmt.Errorf("%s is being %s in %s", branch, state.name, w.P.Paths(tree.folder))
				}
			}
		}
	}
	return nil
}

// Follow is a local branch that comes along when cortex moves the branch on from old to new.
type Follow struct {
	w                *Way
	branch, old, new string
	// worktree has the branch checked out; its files that new changes come along.
	worktree string
}

// Following tells how a local branch comes along to new. One that is gone, elsewhere than at old, or held by a rebase
// or a bisect is an error; one checked out in a worktree has to have the files that new changes as they are at old, there
// and in its index, and no other file where new has one.
func (w *Way) Following(branch, old, new string) (*Follow, error) {
	f := &Follow{w: w, branch: branch, old: old, new: new}
	local, found := w.Repo.Resolved("refs/heads/" + branch)
	switch {
	case !found:
		return nil, fmt.Errorf("branch '%s' not found, expected at %s", branch, git.Short(old))
	case local != old:
		return nil, fmt.Errorf("%s points to %s, expected %s", branch, git.Short(local), git.Short(old))
	}
	if err := w.free(branch); err != nil {
		return nil, err
	}
	var err error
	if f.worktree, err = w.CheckedOut(branch); err != nil || f.worktree == "" {
		return f, err
	}
	at, err := git.Open(f.worktree)
	if err != nil {
		return nil, err
	}
	// files only touched since the index was written would otherwise count as changed
	at.Git("update-index", "-q", "--refresh")
	files, clear, err := inTheWay(at, old, new)
	if err != nil {
		return nil, err
	}
	if !clear {
		return nil, output.FilesProblem(fmt.Sprintf("%s is checked out in %s with changes that would be overwritten",
			branch, w.P.Paths(f.worktree)), files)
	}
	return f, nil
}

// inTheWay are the files of the work tree that would be overwritten if it moved on from old to new, and whether it is
// clear to move. If git refuses for a reason that no file shows, such as one marked as unchanged, they are its words.
func inTheWay(at *git.Repo, old, new string) ([]string, bool, error) {
	files, err := untracked(at, old, new)
	if err != nil {
		return nil, false, err
	}
	_, refused := at.Git("read-tree", "-m", "-u", "-n", old, new)
	if refused == nil {
		return files, len(files) == 0, nil
	}
	changes, err := at.Paths("diff", "--name-only", "--no-renames", "-z", old, new)
	if err != nil {
		return nil, false, err
	}
	for _, where := range [][]string{{old}, {"--cached", old}} {
		mine, err := at.Paths(append([]string{"diff", "--name-only", "--no-renames", "-z"}, where...)...)
		if err != nil {
			return nil, false, err
		}
		for _, path := range mine {
			if slices.Contains(changes, path) {
				files = append(files, path)
			}
		}
	}
	if len(files) == 0 {
		return output.Lines(refused.Error()), false, nil
	}
	slices.Sort(files)
	return slices.Compact(files), false, nil
}

// untracked are the files that git doesn't track where new has one that old lacks. read-tree looks out for those
// itself, but takes one that git ignores for worthless; such a file is left out if it has the content that new has.
func untracked(at *git.Repo, old, new string) ([]string, error) {
	added, err := at.Paths("diff", "--name-only", "--no-renames", "--diff-filter=A", "-z", old, new)
	if err != nil || len(added) == 0 {
		return nil, err
	}
	list, err := at.Paths("ls-files", "-z")
	if err != nil {
		return nil, err
	}
	tracked := map[string]bool{}
	for _, path := range list {
		tracked[path] = true
	}
	var found []string
	for _, path := range added {
		// the path itself, a file or link where it needs a folder, or the files of a folder where it needs a file
		filepath.WalkDir(filepath.Join(at.Top, firstFile(at.Top, path)), func(there string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return nil
			}
			there, _ = filepath.Rel(at.Top, there)
			if !tracked[there] && !(there == path && entry.Type().IsRegular() && same(at, new, path)) {
				found = append(found, there)
			}
			return nil
		})
	}
	slices.Sort(found)
	return slices.Compact(found), nil
}

// firstFile is the path, or the first part of it that is no folder, without following a link.
func firstFile(top, path string) string {
	for i, letter := range path {
		if letter != '/' {
			continue
		}
		if info, err := os.Lstat(filepath.Join(top, path[:i])); err == nil && !info.IsDir() {
			return path[:i]
		}
	}
	return path
}

// same tells whether git ignores the file and it has the content that the commit has at its path.
func same(at *git.Repo, commit, path string) bool {
	if _, err := at.Git("check-ignore", "--quiet", "--", path); err != nil {
		return false
	}
	here, err := at.Git("hash-object", "--no-filters", "--", path)
	there, _ := at.Git("rev-parse", commit+":"+path)
	return err == nil && here == there
}

// Run moves the branch, and the files of the worktree that has it checked out; if the branch moved meanwhile, the
// files go back, so that they, the index and the branch agree.
func (f *Follow) Run() error {
	var at *git.Repo
	if f.worktree != "" {
		var err error
		if at, err = git.Open(f.worktree); err != nil {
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
