// Package git runs git in one repo.
package git

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"cortex/internal/process"
)

const ExecutableMode = "100755"

var ErrNotARepo = errors.New("not a git repository")

type Repo struct {
	Top string
	env []string
}

// with the variables that git set, if it runs cortex as a hook
func Here() (*Repo, error) {
	return open(".", os.Environ())
}

// without the variables of the repo that a hook runs in
func Open(folder string) (*Repo, error) {
	return open(folder, WithoutRepo(os.Environ()))
}

// The objects as they are pushed: without them, refs/replace and info/grafts change what git reads. The second one is
// only in git's source: https://github.com/git/git/blob/v2.56.1/environment.h
var asPushed = []string{"GIT_NO_REPLACE_OBJECTS=1", "GIT_GRAFT_FILE="}

func open(folder string, env []string) (*Repo, error) {
	env = append(env, asPushed...)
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

func (r *Repo) Env() []string {
	return r.env
}

const (
	DirVariable      = "GIT_DIR"
	WorkTreeVariable = "GIT_WORK_TREE"
	IndexVariable    = "GIT_INDEX_FILE"
)

// git sets them for a hook; a program that works in another repo must not inherit them
var RepoVariables = []string{
	DirVariable, WorkTreeVariable, IndexVariable, "GIT_PREFIX", "GIT_OBJECT_DIRECTORY", "GIT_COMMON_DIR",
}

func WithoutRepo(env []string) []string {
	return process.Without(env, RepoVariables...)
}

func (r *Repo) WithVariable(name, value string) *Repo {
	return &Repo{Top: r.Top, env: process.Set(r.env, name, value)}
}

// through the environment, so it counts over every settings file: https://git-scm.com/docs/git-config#ENVIRONMENT
func (r *Repo) withConfig(name, value string) *Repo {
	const count = "GIT_CONFIG_COUNT"
	number := 0
	// after the settings that are there already
	for _, entry := range r.env {
		if text, found := strings.CutPrefix(entry, count+"="); found {
			number, _ = strconv.Atoi(text)
		}
	}
	return r.WithVariable(count, strconv.Itoa(number+1)).WithVariable(fmt.Sprintf("GIT_CONFIG_KEY_%d", number), name).
		WithVariable(fmt.Sprintf("GIT_CONFIG_VALUE_%d", number), value)
}

const passwordVariable = "CORTEX_GIT_PASSWORD"

// with a user name, since git asks for one: https://git-scm.com/docs/gitcredentials#_custom_helpers
const passwordHelper = `!f() { test "$1" = get && printf 'username=cortex\npassword=%s\n' "$` + passwordVariable + `"; }; f`

// origin is a protocol with a host, not git's remote; no other host gets the password
func (r *Repo) WithPassword(origin, password string) *Repo {
	// the empty helper removes all others, so none of them hears of the password
	return r.withConfig("credential.helper", "").withConfig("credential."+origin+".helper", passwordHelper).
		WithVariable(passwordVariable, password).withoutAsking()
}

// an empty GIT_ASKPASS switches off core.askPass and SSH_ASKPASS as well
func (r *Repo) withoutAsking() *Repo {
	return r.WithVariable("GIT_TERMINAL_PROMPT", "0").WithVariable("GIT_ASKPASS", "")
}

// a helper may refresh its token over the network first, or wait for someone
const credentialTimeLimit = 10 * time.Second

// false if git has none for the address, or only after asking; a helper that asks by itself is told not to:
// https://git-scm.com/docs/git-config#Documentation/git-config.txt-credentialinteractive
// https://github.com/git-ecosystem/git-credential-manager/blob/main/docs/environment.md#GCM_INTERACTIVE
func (r *Repo) Credential(address string) (user, password string, found bool) {
	quiet := r.withConfig("credential.interactive", "false").withoutAsking().WithVariable("GCM_INTERACTIVE", "never")
	answer, err := process.Command{Dir: r.Top, Env: quiet.env, Input: "url=" + address + "\n\n", TimeLimit: credentialTimeLimit}.
		Output("git", "credential", "fill")
	if err != nil {
		return "", "", false
	}
	for line := range strings.Lines(answer) {
		switch name, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "="); name {
		case "username":
			user = value
		case "password":
			password = value
		}
	}
	return user, password, password != ""
}

// the output comes without its final line break
func (r *Repo) Git(arguments ...string) (string, error) {
	output, err := process.Command{Dir: r.Top, Env: r.env}.Output("git", arguments...)
	return strings.TrimSuffix(output, "\n"), withCommandShown(err, arguments)
}

// DISPLAY_PREFIX in https://github.com/git/git/blob/v2.56.1/sideband.c
const remotePrefix = "remote: "

func (r *Repo) Push(arguments ...string) (answer []string, err error) {
	arguments = append([]string{"push"}, arguments...)
	_, messages, err := process.Command{Dir: r.Top, Env: r.env}.Outputs("git", arguments...)
	for _, line := range strings.FieldsFunc(messages, func(letter rune) bool { return letter == '\n' || letter == '\r' }) {
		// the others are git's own, and those of a hook or of ssh here
		if text, found := strings.CutPrefix(line, remotePrefix); found {
			answer = append(answer, text)
		}
	}
	return answer, withCommandShown(err, arguments)
}

func withCommandShown(err error, arguments []string) error {
	var failed *process.Error
	if errors.As(err, &failed) {
		failed.Command = Shown(arguments...)
	}
	return err
}

// the arguments have to hold -z
func (r *Repo) Paths(arguments ...string) ([]string, error) {
	list, err := r.Git(arguments...)
	return SplitAtNUL(list), err
}

func SplitAtNUL(list string) []string {
	return slices.DeleteFunc(strings.Split(list, "\x00"), func(path string) bool { return path == "" })
}

// in a hook, GIT_INDEX_FILE names another index
func (r *Repo) Index() (string, error) {
	return (&Repo{Top: r.Top, env: process.Without(r.env, IndexVariable)}).GitPath("index")
}

// not always below .git: a linked worktree has a git directory of its own
func (r *Repo) GitPath(name string) (string, error) {
	return r.Git("rev-parse", "--path-format=absolute", "--git-path", name)
}

// both with their links resolved
func Within(path, top string) bool {
	return path == top || strings.HasPrefix(path, top+string(filepath.Separator))
}

func (r *Repo) Resolved(revision string) (string, bool) {
	commit, err := r.Git("rev-parse", "--verify", "--quiet", revision+"^{commit}")
	return commit, err == nil
}

func (r *Repo) Exists(revision string) bool {
	_, found := r.Resolved(revision)
	return found
}

// a commit includes itself
func (r *Repo) Includes(commit, other string) bool {
	_, err := r.Git("merge-base", "--is-ancestor", other, commit)
	return err == nil
}

func (r *Repo) CountCommits(from, to string) (int, error) {
	text, err := r.Git("rev-list", "--count", from+".."+to)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(text)
}

func (r *Repo) CommonDir() (string, error) {
	return commonDir(process.Command{Dir: r.Top, Env: r.env})
}

// unlike Here, it needs no work tree
func CommonDirHere() (string, error) {
	return commonDir(process.Command{Env: os.Environ()})
}

func CommonDirOf(folder string) (string, error) {
	return commonDir(process.Command{Env: WithoutRepo(os.Environ())}, "-C", folder)
}

func commonDir(in process.Command, options ...string) (string, error) {
	dir, err := in.Output("git", append(options, "rev-parse", "--path-format=absolute", "--git-common-dir")...)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(strings.TrimSpace(dir))
}

func (r *Repo) Name() (string, error) {
	dir, err := r.CommonDir()
	// the common one's folder, since a linked worktree lies in a folder with another name
	return filepath.Base(filepath.Dir(dir)), err
}

func (r *Repo) CheckedOut() (string, bool) {
	branch, err := r.Git("symbolic-ref", "--quiet", "--short", "HEAD")
	return branch, err == nil
}

func (r *Repo) BranchOrCommit() (string, error) {
	if branch, found := r.CheckedOut(); found {
		return branch, nil
	}
	head, err := r.Git("rev-parse", "HEAD")
	return Short(head), err
}

func (r *Repo) IsPartialClone() bool {
	_, err := r.Git("config", "--get-regexp", `^(extensions\.partialclone|remote\..*\.promisor)$`)
	return err == nil
}

// "3 files changed, 40 insertions, 2 deletions", or "" if nothing changed
func (r *Repo) Stat(from, to string, options ...string) (string, error) {
	stat, err := r.Git(append(append([]string{"diff", "--shortstat", "--no-ext-diff"}, options...), from, to)...)
	return strings.TrimSpace(strings.NewReplacer("(+)", "", "(-)", "").Replace(stat)), err
}

// asked of git, since the hash is another one in a repo with SHA-256
func (r *Repo) emptyTree() (string, error) {
	return r.Git("hash-object", "-t", "tree", os.DevNull)
}

func (r *Repo) File(revision, path string) ([]byte, bool, error) {
	object := revision + ":" + filepath.ToSlash(path)
	if _, err := r.Git("cat-file", "-e", object); err != nil {
		return nil, false, nil
	}
	content, err := process.Command{Dir: r.Top, Env: r.env}.Output("git", "cat-file", "blob", object)
	return []byte(content), err == nil, err
}

// the signature isn't verified
func (r *Repo) Signed(commit string) (bool, error) {
	raw, err := r.Git("cat-file", "commit", commit)
	headers, _, _ := strings.Cut(raw, "\n\n")
	return strings.Contains(headers, "\ngpgsig"), err
}

func Shown(arguments ...string) string {
	words := []string{"git"}
	for _, argument := range arguments {
		if commit, ref, _ := strings.Cut(argument, ":"); isHash(commit) {
			// a refspec starts with the commit it pushes
			argument = strings.TrimSuffix(Short(commit)+":"+ref, ":")
		} else if end := strings.LastIndex(argument, ":") + 1; isHash(argument[end:]) {
			// the commit that --force-with-lease expects
			argument = argument[:end] + Short(argument[end:])
		}
		words = append(words, process.Quote(argument))
	}
	return strings.Join(words, " ")
}

func isHash(word string) bool {
	return len(word) == 40 && strings.Trim(word, "0123456789abcdef") == ""
}

func Short(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}
