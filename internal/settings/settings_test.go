// Test of the settings: the three places, the names, and the state of a project's file that counts.
package settings_test

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cortex/internal/git"
	"cortex/internal/gittest"
	"cortex/internal/settings"
)

// pushed is a repo whose origin has two branches, the first one the default, each with its name as repo.check. A third
// one is checked out, pushed and tracked, and has commits and changes of its own.
func pushed(t *testing.T, branch, other string) *gittest.Repo {
	t.Helper()
	repo := gittest.New(t, "weather")
	check := func(name string) map[string]string {
		return map[string]string{".claude/cortex.toml": "[repo]\ncheck = \"" + name + "\"\n"}
	}
	branches := []string{branch, other, "work"}
	for _, name := range branches {
		repo.Git("switch", "--quiet", "-C", name)
		repo.Commit("first", check(name))
	}
	repo.AddOrigin(branch)
	for _, name := range branches {
		repo.Git("switch", "--quiet", name)
		repo.Git("branch", "--quiet", "--set-upstream-to", "origin/"+name)
		repo.Commit("second", check("committed"))
	}
	repo.Write(check("unsaved"))
	return repo
}

// project makes a repo whose project's file has the content, committed.
func project(content string) func(t *testing.T) string {
	return func(t *testing.T) string {
		repo := gittest.New(t, "weather")
		repo.Commit("first", map[string]string{".claude/cortex.toml": content})
		return repo.Top
	}
}

func TestSettings(t *testing.T) {
	cases := []struct {
		name string
		// setup makes the repo cortex runs in, and the user's settings if the case has any.
		setup func(t *testing.T) string
		check string
		plain bool
		// mounts are the container's extra_mounts, from the home folder.
		mounts   []string
		noMemory bool
		mistake  string
	}{
		{
			name: "the later place wins, also in a folder of the repo",
			setup: func(t *testing.T) string {
				gittest.UserSettings(t, "[repo]\ncheck = \"user\"\nformat = \"user\"\n[commit]\nplain = true\n")
				repo := gittest.New(t, "weather")
				repo.Commit("first", map[string]string{".claude/cortex.toml": "[repo]\ncheck = \"project\"\n"})
				return filepath.Join(repo.Top, ".claude")
			},
			check: "project",
			plain: true,
		},
		{
			name: "a name that isn't a setting",
			setup: func(t *testing.T) string {
				gittest.UserSettings(t, "[memory]\nshared = \"~/x\"\nprojects = \"~/y\"\n")
				return gittest.New(t, "weather").Top
			},
			mistake: "/config.toml:3: ",
		},
		{
			name:    "a project may not set session",
			setup:   project("[repo]\ncheck = \"x\"\n[session]\ntoken_file = \"x\"\n"),
			mistake: ".claude/cortex.toml:3 on HEAD: session can't be set by a project",
		},
		{
			name:    "a project may not set container.env_file",
			setup:   project("[container]\nextra_packages = [\"x\"]\nenv_file = \"x\"\n"),
			mistake: ".claude/cortex.toml:3 on HEAD: container.env_file can't be set by a project",
		},
		{
			name:    "a project may not set memory",
			setup:   project("[memory]\nproject = \"x\"\n"),
			mistake: ".claude/cortex.toml:1 on HEAD: memory can't be set by a project",
		},
		{
			name:    "a project may not set forge",
			setup:   project("[forge]\nurl = \"x\"\n"),
			mistake: ".claude/cortex.toml:1 on HEAD: forge can't be set by a project",
		},
		{
			name:    "a project may not set pr",
			setup:   project("[pr]\nothers = \"x\"\n"),
			mistake: ".claude/cortex.toml:1 on HEAD: pr can't be set by a project",
		},
		{
			name:    "a project may not set review.command",
			setup:   project("[review]\ndepth = \"low\"\ncommand = \"x\"\n"),
			mistake: ".claude/cortex.toml:3 on HEAD: review.command can't be set by a project",
		},
		{
			name:    "a depth Claude's review doesn't have on the machine",
			setup:   project("[repo]\ncheck = \"x\"\n[review]\ndepth = \"ultra\"\n"),
			mistake: ".claude/cortex.toml:4 on HEAD: ",
		},
		{
			name:    "a depth that is a number, which the decoder names without a line",
			setup:   project("[review]\ndepth = 3\n"),
			mistake: ".claude/cortex.toml on HEAD: invalid value '3' for review.depth",
		},
		{
			name: "from the default branch as pushed, not from another one pushed, committed or on its way",
			setup: func(t *testing.T) string {
				return pushed(t, "main", "trunk").Top
			},
			check: "main",
		},
		{
			name: "from a default branch with another name",
			setup: func(t *testing.T) string {
				return pushed(t, "trunk", "main").Top
			},
			check: "trunk",
		},
		{
			name: "from main if nothing names the default branch",
			setup: func(t *testing.T) string {
				repo := pushed(t, "trunk", "main")
				repo.Git("remote", "set-head", "origin", "--delete")
				return repo.Top
			},
			check: "main",
		},
		{
			name: "nothing from a repo whose remote has no default branch yet",
			setup: func(t *testing.T) string {
				repo := gittest.New(t, "weather")
				repo.Git("remote", "add", "origin", gittest.Bare(t))
				repo.Commit("first", map[string]string{".claude/cortex.toml": "[repo]\ncheck = \"committed\"\n"})
				repo.Git("push", "--quiet", "--set-upstream", "origin", "main:work")
				return repo.Top
			},
			check: settings.DefaultCheck,
		},
		{
			name: "nothing from a repo whose only remote is another one than origin",
			setup: func(t *testing.T) string {
				repo := pushed(t, "main", "trunk")
				repo.Git("remote", "rename", "origin", "upstream")
				return repo.Top
			},
			check: settings.DefaultCheck,
		},
		{
			name: "nothing if git can't tell the remotes",
			setup: func(t *testing.T) string {
				repo := gittest.New(t, "weather")
				repo.Commit("first", map[string]string{".claude/cortex.toml": "[repo]\ncheck = \"committed\"\n"})
				path, err := exec.LookPath("git")
				if err != nil {
					t.Fatal(err)
				}
				gittest.StandIn(t, "git", `test "$1" != remote && exec `+path+` "$@"`)
				return repo.Top
			},
			check: settings.DefaultCheck,
		},
		{
			name: "from the default branch of the repo that the memory lies in",
			setup: func(t *testing.T) string {
				memories, _ := gittest.WithOrigin(t, "memories", map[string]string{"projects/weather/cortex.toml": "[repo]\ncheck = \"pushed\"\n"})
				memories.Commit("second", map[string]string{"projects/weather/cortex.toml": "[repo]\ncheck = \"committed\"\n"})
				gittest.UserSettings(t, "[memory]\nproject = \""+memories.Top+"/projects/{repo}\"\n")
				return pushed(t, "trunk", "main").Top
			},
			check: "pushed",
		},
		{
			name: "from the last commit without a remote",
			setup: func(t *testing.T) string {
				memories := gittest.New(t, "memories")
				memories.Commit("first", map[string]string{"projects/weather/cortex.toml": "[repo]\ncheck = \"committed\"\n"})
				memories.Write(map[string]string{"projects/weather/cortex.toml": "[repo]\ncheck = \"unsaved\"\n"})
				gittest.UserSettings(t, "[memory]\nproject = \""+memories.Top+"/projects/{repo}\"\n")
				return gittest.New(t, "weather").Top
			},
			check: "committed",
		},
		{
			name: "nothing from a repo without a commit",
			setup: func(t *testing.T) string {
				repo := gittest.New(t, "weather")
				repo.Write(map[string]string{".claude/cortex.toml": "[repo]\ncheck = \"unsaved\"\n"})
				return repo.Top
			},
			check: settings.DefaultCheck,
		},
		{
			name:   "~ and {repo} in a list of paths, and a project's own commit.plain",
			setup:  project("[container]\nextra_mounts = [\"~/hosts\", \"~/{repo}-data\"]\n[commit]\nplain = true\n"),
			check:  settings.DefaultCheck,
			plain:  true,
			mounts: []string{"hosts", "weather-data"},
		},
		{
			name: "the name of the repo from a linked worktree",
			setup: func(t *testing.T) string {
				memories := gittest.New(t, "memories")
				memories.Commit("first", map[string]string{"projects/weather/cortex.toml": "[repo]\ncheck = \"weather\"\n"})
				gittest.UserSettings(t, "[memory]\nproject = \""+memories.Top+"/projects/{repo}\"\n")
				repo := gittest.New(t, "weather")
				repo.Commit("first", nil)
				worktree := filepath.Join(t.TempDir(), "forecast-view")
				repo.Git("worktree", "add", "--quiet", "-b", "forecast-view", worktree)
				return worktree
			},
			check: "weather",
		},
		{
			name: "a plain folder",
			setup: func(t *testing.T) string {
				folder := filepath.Join(t.TempDir(), "weather")
				gittest.Write(t, filepath.Join(folder, settings.FileName), "[repo]\ncheck = \"plain\"\n")
				gittest.UserSettings(t, "[memory]\nproject = \""+folder+"\"\n")
				return gittest.New(t, "weather").Top
			},
			check:    settings.DefaultCheck,
			noMemory: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := gittest.Isolate(t)
			folder := c.setup(t)
			t.Chdir(folder)
			repo, err := git.Here()
			if err != nil {
				t.Fatal(err)
			}
			found, memory, err := settings.ForRepo(repo)
			if c.mistake != "" {
				if err == nil || !strings.Contains(err.Error(), c.mistake) {
					t.Fatalf("want a mistake at %s, got %v", c.mistake, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if found.Repo.Check != c.check || found.Commit.Plain != c.plain || (memory.Repo == nil) != c.noMemory {
				t.Errorf("check %q, plain %v, plain folder %v", found.Repo.Check, found.Commit.Plain, memory.Repo == nil)
			}
			var mounts []settings.Path
			for _, mount := range c.mounts {
				mounts = append(mounts, settings.Path(filepath.Join(home, mount)))
			}
			if !slices.Equal(found.Container.ExtraMounts, mounts) {
				t.Errorf("extra_mounts %q, want %q", found.Container.ExtraMounts, mounts)
			}
		})
	}
}
