// Package gittest makes temporary git repos for tests and runs cortex's commands in them.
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

const Contributor = "Contributor <contributor@example.org>"

// gitleaks' AWS rule takes it for a key; it is in parts, so that a scan of this file finds none
const LeakedKey = "key = \"AKIA" + "QYLPMN5HHHFPZAM2\"\n"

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

func StandIn(t *testing.T, name, script string) {
	t.Helper()
	folder := t.TempDir()
	Script(t, filepath.Join(folder, name), script)
	t.Setenv("PATH", folder+string(os.PathListSeparator)+os.Getenv("PATH"))
}

type Repo struct {
	t   *testing.T
	Top string
}

func New(t *testing.T, name string) *Repo {
	t.Helper()
	top := filepath.Join(t.TempDir(), name)
	Run(t, t.TempDir(), "git", "init", "--quiet", top)
	return &Repo{t: t, Top: top}
}

func Bare(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "remote.git")
	Run(t, t.TempDir(), "git", "init", "--quiet", "--bare", path)
	return path
}

func (r *Repo) Git(arguments ...string) string {
	r.t.Helper()
	return Run(r.t, r.Top, "git", arguments...)
}

func Write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func Script(t *testing.T, path, script string) {
	t.Helper()
	Write(t, path, "#!/bin/sh\n"+script+"\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

// gitDir is .git in a repo with files, and the repo itself in a bare one
func Hook(t *testing.T, gitDir, name, command string) {
	t.Helper()
	Script(t, filepath.Join(gitDir, "hooks", name), command)
}

func UserSettings(t *testing.T, content string) {
	t.Helper()
	Write(t, settings.UserFile(), content)
}

func (r *Repo) Write(files map[string]string) {
	r.t.Helper()
	for path, content := range files {
		Write(r.t, filepath.Join(r.Top, path), content)
	}
}

func (r *Repo) Read(path string) string {
	r.t.Helper()
	content, err := os.ReadFile(filepath.Join(r.Top, path))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(content)
}

func (r *Repo) Commit(message string, files map[string]string) {
	r.t.Helper()
	r.Write(files)
	r.Git("add", "--all")
	r.Git("commit", "--quiet", "--allow-empty", "--no-verify", "-m", message)
}

func (r *Repo) State(remote string) string {
	r.t.Helper()
	// every ref but the remote-tracking branches, since a rebase can also write notes
	state := []string{r.Git("for-each-ref", "--format=%(refname) %(objectname)", "--exclude=refs/remotes"), r.CheckoutState()}
	if remote != "" {
		state = append(state, Run(r.t, remote, "git", "for-each-ref", "--format=%(refname) %(objectname)"))
	}
	return strings.Join(state, "\n")
}

func (r *Repo) CheckoutState() string {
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

func WithOrigin(t *testing.T, name string, files map[string]string) (*Repo, string) {
	t.Helper()
	repo := New(t, name)
	repo.Commit("chore: start", files)
	return repo, repo.AddOrigin("main")
}

func (r *Repo) AddOrigin(branch string) string {
	r.t.Helper()
	remote := Bare(r.t)
	Run(r.t, remote, "git", "symbolic-ref", "HEAD", "refs/heads/"+branch)
	r.Git("remote", "add", "origin", remote)
	r.Git("push", "--quiet", "origin", "--all")
	r.Git("remote", "set-head", "origin", "--auto")
	return remote
}

// only CommitOn reads these marks, Commit writes them into the file; the NUL sets them apart from a test's content
const gitlinkMark = "\x00gitlink "

const Removed = "\x00removed"

const executableMark = "\x00executable "

func Executable(content string) string {
	return executableMark + content
}

func Gitlink(commit string) string {
	return gitlinkMark + commit
}

// in a checkout of its own, so that the repo's HEAD, index and work tree stay as they are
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

const Branch = "feat/forecast-view"

func (r *Repo) StartBranch(from string) {
	r.t.Helper()
	r.Git("switch", "--quiet", "--no-track", "-c", Branch, from)
}

// as a merge in the browser: the repo's remote-tracking branches don't show the commit
func (r *Repo) CommitOnRemote(remote, message string, files map[string]string) string {
	r.t.Helper()
	commit := r.CommitOn(Run(r.t, remote, "git", "rev-parse", "main"), message, files)
	r.Git("push", "--quiet", remote, commit+":refs/heads/main")
	return commit
}

// the length of a test's folder or address decides where a text wraps: at a space, after a backslash, or inside a word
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

func Contains(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("no %q in\n%s", part, text)
		}
	}
}
