// Package gittest makes temporary git repos for tests, with the user's own configuration out of reach, and runs
// cortex's commands.
package gittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"cortex/internal/git"
	"cortex/internal/hooks"
	"cortex/internal/settings"
)

// Contributor is the author of a commit of someone else, such as one of a pull request.
const Contributor = "Contributor <contributor@example.org>"

// LeakedKey is a file's content that gitleaks' AWS rule takes for a key, in parts so that a scan of this file finds none.
const LeakedKey = "key = \"AKIA" + "QYLPMN5HHHFPZAM2\"\n"

// Isolate gives the test a home of its own, an empty git configuration and a fixed identity, and returns the home.
func Isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for name, value := range map[string]string{
		"HOME":                home,
		"XDG_CONFIG_HOME":     filepath.Join(home, ".config"),
		"GIT_CONFIG_GLOBAL":   filepath.Join(home, ".gitconfig"),
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME":     "Test",
		"GIT_AUTHOR_EMAIL":    "test@example.org",
		"GIT_COMMITTER_NAME":  "Test",
		"GIT_COMMITTER_EMAIL": "test@example.org",
		"GIT_EDITOR":          "true",
	} {
		t.Setenv(name, value)
	}
	for _, name := range append([]string{hooks.ProjectVariable, "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT"},
		git.RepoVariables...) {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	Run(t, home, "git", "config", "--global", "init.defaultBranch", "main")
	return home
}

// Run runs a program in folder and returns its output; the test fails if it exits with an error.
func Run(t *testing.T, folder string, name string, arguments ...string) string {
	t.Helper()
	command := exec.Command(name, arguments...)
	command.Dir = folder
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s in %s: %v\n%s", name, strings.Join(arguments, " "), folder, err, output)
	}
	return strings.TrimSuffix(string(output), "\n")
}

// StandIn puts a program of that name first on PATH, which runs the lines of script with sh.
func StandIn(t *testing.T, name, script string) {
	t.Helper()
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", folder+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// Repo is a temporary repo.
type Repo struct {
	t   *testing.T
	Top string
}

// New makes a repo with the branch main in a new folder of that name.
func New(t *testing.T, name string) *Repo {
	t.Helper()
	top := filepath.Join(t.TempDir(), name)
	Run(t, t.TempDir(), "git", "init", "--quiet", top)
	return &Repo{t: t, Top: top}
}

// Bare makes a bare repo to push to, and returns its path.
func Bare(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "remote.git")
	Run(t, t.TempDir(), "git", "init", "--quiet", "--bare", path)
	return path
}

// Git runs git in the repo.
func (r *Repo) Git(arguments ...string) string {
	r.t.Helper()
	return Run(r.t, r.Top, "git", arguments...)
}

// Write writes a file with the folders it lies in.
func Write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// UserSettings writes the user's settings file.
func UserSettings(t *testing.T, content string) {
	t.Helper()
	Write(t, settings.UserFile(), content)
}

// Write writes files into the repo, given as path and content.
func (r *Repo) Write(files map[string]string) {
	r.t.Helper()
	for path, content := range files {
		Write(r.t, filepath.Join(r.Top, path), content)
	}
}

// Read returns a file's content.
func (r *Repo) Read(path string) string {
	r.t.Helper()
	content, err := os.ReadFile(filepath.Join(r.Top, path))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(content)
}

// Commit writes files, adds them and commits them.
func (r *Repo) Commit(message string, files map[string]string) {
	r.t.Helper()
	r.Write(files)
	r.Git("add", "--all")
	r.Git("commit", "--quiet", "--allow-empty", "--no-verify", "-m", message)
}

// State is what a run of cortex could change in the repo and in its remote, if one is given: the refs other than the
// remote-tracking branches, HEAD, the index, the work tree and the remote's refs.
func (r *Repo) State(remote string) string {
	r.t.Helper()
	state := []string{r.Git("for-each-ref", "--format=%(refname) %(objectname)", "--exclude=refs/remotes"), r.Files()}
	if remote != "" {
		state = append(state, Run(r.t, remote, "git", "for-each-ref", "--format=%(refname) %(objectname)"))
	}
	return strings.Join(state, "\n")
}

// Files is HEAD, the index and the work tree.
func (r *Repo) Files() string {
	r.t.Helper()
	return strings.Join([]string{
		r.Git("rev-parse", "--symbolic-full-name", "HEAD"),
		r.Git("rev-parse", "HEAD"),
		r.Git("ls-files", "--stage"),
		// without optional locks, git status leaves the index as it is
		r.Git("--no-optional-locks", "status", "--porcelain", "--untracked-files=all"),
		r.Git("--no-optional-locks", "diff"),
	}, "\n")
}

// WithOrigin makes a repo with a first commit of files on main, and a bare origin that has it as main; it returns
// the repo and the origin's path.
func WithOrigin(t *testing.T, name string, files map[string]string) (*Repo, string) {
	t.Helper()
	repo := New(t, name)
	repo.Commit("chore: start", files)
	return repo, repo.AddOrigin("main")
}

// AddOrigin gives the repo a bare origin with its branches and that default branch, which origin/HEAD names; it returns
// the origin's path.
func (r *Repo) AddOrigin(branch string) string {
	r.t.Helper()
	remote := Bare(r.t)
	Run(r.t, remote, "git", "symbolic-ref", "HEAD", "refs/heads/"+branch)
	r.Git("remote", "add", "origin", remote)
	r.Git("push", "--quiet", "origin", "--all")
	r.Git("remote", "set-head", "origin", "--auto")
	return remote
}

// gitlinkMark starts the content that Gitlink gives, which no file of a test has.
const gitlinkMark = "\x00gitlink "

// Removed is a content for CommitOn that removes the file.
const Removed = "\x00removed"

// executableMark starts the content that Executable gives.
const executableMark = "\x00executable "

// Executable is a content for CommitOn that makes the file executable, mode 100755, with the content given.
func Executable(content string) string {
	return executableMark + content
}

// Gitlink is a content for CommitOn that makes the path a submodule's pointer to the commit, mode 160000.
func Gitlink(commit string) string {
	return gitlinkMark + commit
}

// CommitOn commits files on top of a revision, by the author if one is given, in a checkout of its own, so the
// repo's HEAD, index and work tree stay as they are; it returns the commit.
func (r *Repo) CommitOn(revision, message string, files map[string]string, author ...string) string {
	r.t.Helper()
	folder := filepath.Join(r.t.TempDir(), "commit")
	r.Git("worktree", "add", "--quiet", "--detach", folder, revision)
	var gitlinks []string
	for path, content := range files {
		if commit, ok := strings.CutPrefix(content, gitlinkMark); ok {
			gitlinks = append(gitlinks, "160000,"+commit+","+path)
			continue
		}
		if content == Removed {
			Run(r.t, folder, "git", "rm", "--quiet", "--", path)
			continue
		}
		executable, isExecutable := strings.CutPrefix(content, executableMark)
		if isExecutable {
			content = executable
		}
		Write(r.t, filepath.Join(folder, path), content)
		if isExecutable {
			if err := os.Chmod(filepath.Join(folder, path), 0o755); err != nil {
				r.t.Fatal(err)
			}
		}
	}
	Run(r.t, folder, "git", "add", "--all")
	for _, gitlink := range gitlinks {
		Run(r.t, folder, "git", "update-index", "--add", "--cacheinfo", gitlink)
	}
	arguments := []string{"commit", "--quiet", "--allow-empty", "--no-verify", "-m", message}
	for _, name := range author {
		arguments = append(arguments, "--author="+name)
	}
	Run(r.t, folder, "git", arguments...)
	commit := Run(r.t, folder, "git", "rev-parse", "HEAD")
	r.Git("worktree", "remove", "--force", folder)
	return commit
}

// Branch is the branch that OnBranch makes.
const Branch = "feat/forecast-view"

// OnBranch makes Branch from a revision, without an upstream, and switches to it.
func (r *Repo) OnBranch(from string) {
	r.t.Helper()
	r.Git("switch", "--quiet", "--no-track", "-c", Branch, from)
}

// OnMain commits files on the remote's main, as a merge would, without a word to the repo's remote-tracking branches; it
// returns the commit.
func (r *Repo) OnMain(remote, message string, files map[string]string) string {
	r.t.Helper()
	commit := r.CommitOn(Run(r.t, remote, "git", "rev-parse", "main"), message, files)
	r.Git("push", "--quiet", remote, commit+":refs/heads/main")
	return commit
}

// ContainsWrapped is Contains for an error or a hint with a folder or an address of the test in it, whose length decides
// where the text wraps: at a space, a command after a backslash, or inside a word.
func ContainsWrapped(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		var pattern strings.Builder
		for _, letter := range part {
			if letter == ' ' {
				pattern.WriteString(`( |( \\)?\n {7})`)
			} else {
				pattern.WriteString(regexp.QuoteMeta(string(letter)) + `(\n {7})?`)
			}
		}
		if !regexp.MustCompile(pattern.String()).MatchString(text) {
			t.Errorf("no %q in\n%s", part, text)
		}
	}
}

// Contains fails the test for each part that text lacks.
func Contains(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("no %q in\n%s", part, text)
		}
	}
}
