// Package git runs git in one repo.
package git

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cortex/internal/process"
)

// ExecutableMode is the mode of a file that git checks out as executable.
const ExecutableMode = "100755"

// ErrNotARepo is a folder that lies in no git repository.
var ErrNotARepo = errors.New("not a git repository")

// Repo is a work tree, and the environment git runs in there.
type Repo struct {
	Top string
	env []string
}

// Here is the repo of the current folder, with the variables git set if it runs cortex as a hook.
func Here() (*Repo, error) {
	return open(".", os.Environ())
}

// Open is the repo that folder lies in, without the variables of the repo a hook runs in.
func Open(folder string) (*Repo, error) {
	return open(folder, WithoutRepo(os.Environ()))
}

func open(folder string, env []string) (*Repo, error) {
	top, err := process.Command{Dir: folder, Env: env}.Output("git", "rev-parse", "--show-toplevel")
	var failed *process.Error
	if errors.As(err, &failed) && strings.Contains(failed.Stderr, "not a git repository") {
		return nil, ErrNotARepo
	}
	if err != nil {
		return nil, err
	}
	return &Repo{Top: strings.TrimSpace(top), env: env}, nil
}

// Env is the environment git runs in for this repo.
func (r *Repo) Env() []string {
	return r.env
}

// The variables that name the git dir, the work tree and the index git uses, if they aren't those of the folder.
const (
	DirVariable      = "GIT_DIR"
	WorkTreeVariable = "GIT_WORK_TREE"
	IndexVariable    = "GIT_INDEX_FILE"
)

// RepoVariables are the variables git sets for the repo it runs a hook in; a program that works anywhere else must not inherit them.
var RepoVariables = []string{
	DirVariable, WorkTreeVariable, IndexVariable, "GIT_PREFIX", "GIT_OBJECT_DIRECTORY", "GIT_COMMON_DIR",
}

// WithoutRepo returns env without the variables git sets for one repo.
func WithoutRepo(env []string) []string {
	return process.Without(env, RepoVariables...)
}

// WithIndex is the same repo with another index file.
func (r *Repo) WithIndex(file string) *Repo {
	return r.With(IndexVariable, file)
}

// With is the same repo with one more variable set.
func (r *Repo) With(name, value string) *Repo {
	return &Repo{Top: r.Top, env: process.Set(r.env, name, value)}
}

// Git runs git in the repo's top folder and returns its output without the final line break.
func (r *Repo) Git(arguments ...string) (string, error) {
	output, err := process.Command{Dir: r.Top, Env: r.env}.Output("git", arguments...)
	return strings.TrimSuffix(output, "\n"), shownIn(err, arguments)
}

// shownIn is the error of a git command that failed, with the command as Shown writes it.
func shownIn(err error, arguments []string) error {
	var failed *process.Error
	if errors.As(err, &failed) {
		failed.Command = Shown(arguments...)
	}
	return err
}

// Paths runs git for a list of paths separated by NUL, as -z gives it.
func (r *Repo) Paths(arguments ...string) ([]string, error) {
	list, err := r.Git(arguments...)
	return Split(list), err
}

// Split takes apart a list of paths separated by NUL.
func Split(list string) []string {
	return slices.DeleteFunc(strings.Split(list, "\x00"), func(path string) bool { return path == "" })
}

// Index is the path of the repo's own index, also in a hook whose GIT_INDEX_FILE names another; git would return that.
func (r *Repo) Index() (string, error) {
	index, err := process.Command{Dir: r.Top, Env: process.Without(r.env, IndexVariable)}.Output(
		"git", "rev-parse", "--path-format=absolute", "--git-path", "index")
	return strings.TrimSpace(index), err
}

// Within tells whether path is the folder top or lies in it, both with their links resolved.
func Within(path, top string) bool {
	return path == top || strings.HasPrefix(path, top+string(filepath.Separator))
}

// Exists tells whether a revision names a commit.
func (r *Repo) Exists(revision string) bool {
	_, err := r.Git("rev-parse", "--verify", "--quiet", revision+"^{commit}")
	return err == nil
}

// CommonDir is the git directory a repo shares with its linked worktrees.
func (r *Repo) CommonDir() (string, error) {
	return commonDir(process.Command{Dir: r.Top, Env: r.env})
}

// CommonDirHere is the common git directory of the current folder, with the variables git set if it runs cortex as a
// hook; unlike Here, it needs no work tree, so it holds in a git directory too.
func CommonDirHere() (string, error) {
	return commonDir(process.Command{Env: os.Environ()})
}

func commonDir(in process.Command) (string, error) {
	dir, err := in.Output("git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(strings.TrimSpace(dir))
}

// Name is the name of the folder that holds the common git directory, the same for every worktree of a repo.
func (r *Repo) Name() (string, error) {
	dir, err := r.CommonDir()
	return filepath.Base(filepath.Dir(dir)), err
}

// CheckedOut is the branch checked out, and whether one is.
func (r *Repo) CheckedOut() (string, bool) {
	branch, err := r.Git("symbolic-ref", "--quiet", "--short", "HEAD")
	return branch, err == nil
}

// Branch is the branch checked out, or the commit's hash if none is.
func (r *Repo) Branch() (string, error) {
	if branch, found := r.CheckedOut(); found {
		return branch, nil
	}
	head, err := r.Git("rev-parse", "HEAD")
	return Short(head), err
}

// Stat is git's summary of the change from..to with the options of git diff, such as 3 files changed, 40
// insertions, 2 deletions; empty if nothing changed.
func (r *Repo) Stat(from, to string, options ...string) (string, error) {
	stat, err := r.Git(append(append([]string{"diff", "--shortstat", "--no-ext-diff"}, options...), from, to)...)
	return strings.TrimSpace(strings.NewReplacer("(+)", "", "(-)", "").Replace(stat)), err
}

// EmptyTree is the hash of the tree without files, in the repo's hash.
func (r *Repo) EmptyTree() (string, error) {
	return r.Git("hash-object", "-t", "tree", os.DevNull)
}

// File returns a file's content at a revision, and whether it is there.
func (r *Repo) File(revision, path string) ([]byte, bool, error) {
	object := revision + ":" + filepath.ToSlash(path)
	if _, err := r.Git("cat-file", "-e", object); err != nil {
		return nil, false, nil
	}
	content, err := process.Command{Dir: r.Top, Env: r.env}.Output("git", "cat-file", "blob", object)
	return []byte(content), err == nil, err
}

// Shown is a git command as the owner reads it: hashes cut to seven characters, words quoted for the shell.
func Shown(arguments ...string) string {
	words := []string{"git"}
	for _, argument := range arguments {
		// a refspec starts with the commit it pushes, after a + if it replaces what is there
		force, rest := "", argument
		if strings.HasPrefix(rest, "+") {
			force, rest = "+", rest[1:]
		}
		if commit, ref, _ := strings.Cut(rest, ":"); isHash(commit) {
			argument = force + strings.TrimSuffix(commit[:7]+":"+ref, ":")
		}
		words = append(words, process.Quote(argument))
	}
	return strings.Join(words, " ")
}

func isHash(word string) bool {
	return len(word) == 40 && strings.Trim(word, "0123456789abcdef") == ""
}

// Short is a commit's hash as git log --oneline shows it.
func Short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}
