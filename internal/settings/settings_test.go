// Test of the settings: the three places, the names, and the state of a project's file that counts.
package settings_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cortex/internal/git"
	"cortex/internal/gittest"
	"cortex/internal/settings"
)

func TestSettings(t *testing.T) {
	cases := []struct {
		name string
		// setup makes the repo cortex runs in, and the user's settings if the case has any.
		setup func(t *testing.T) string
		check string
		plain bool
		// mounts are the container's extra_mounts, from the home folder.
		mounts    []string
		noMemory  bool
		errorFile string
		errorLine int
	}{
		{
			name: "the later place wins",
			setup: func(t *testing.T) string {
				gittest.UserSettings(t, "[repo]\ncheck = \"user\"\nformat = \"user\"\n[commit]\nplain = true\n")
				repo := gittest.New(t, "weather")
				repo.Commit("first", map[string]string{".claude/cortex.toml": "[repo]\ncheck = \"project\"\n"})
				return repo.Top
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
			errorFile: "config.toml",
			errorLine: 3,
		},
		{
			name: "a name a project may not set",
			setup: func(t *testing.T) string {
				repo := gittest.New(t, "weather")
				repo.Commit("first", map[string]string{".claude/cortex.toml": "[repo]\ncheck = \"x\"\n[branches]\ndev = \"x\"\n"})
				return repo.Top
			},
			errorFile: "cortex.toml on HEAD",
			errorLine: 3,
		},
		{
			name: "a depth Claude's review doesn't have on the machine",
			setup: func(t *testing.T) string {
				repo := gittest.New(t, "weather")
				repo.Commit("first", map[string]string{".claude/cortex.toml": "[repo]\ncheck = \"x\"\n[review]\ndepth = \"ultra\"\n"})
				return repo.Top
			},
			errorFile: "cortex.toml on HEAD",
			errorLine: 4,
		},
		{
			name: "from branches.dev",
			setup: func(t *testing.T) string {
				repo := gittest.New(t, "weather")
				repo.Commit("first", map[string]string{".claude/cortex.toml": "[repo]\ncheck = \"dev\"\n"})
				repo.Git("switch", "--quiet", "-c", "dev")
				repo.Git("switch", "--quiet", "-c", "work")
				repo.Commit("second", map[string]string{".claude/cortex.toml": "[repo]\ncheck = \"work\"\n"})
				repo.Write(map[string]string{".claude/cortex.toml": "[repo]\ncheck = \"unsaved\"\n"})
				return repo.Top
			},
			check: "dev",
		},
		{
			name: "from the pushed state of a memory repo without dev",
			setup: func(t *testing.T) string {
				memories := gittest.New(t, "memories")
				memories.Git("remote", "add", "origin", gittest.Bare(t))
				memories.Commit("first", map[string]string{"projects/weather/cortex.toml": "[repo]\ncheck = \"pushed\"\n"})
				memories.Git("push", "--quiet", "--set-upstream", "origin", "main")
				memories.Commit("second", map[string]string{"projects/weather/cortex.toml": "[repo]\ncheck = \"committed\"\n"})
				gittest.UserSettings(t, "[memory]\nproject = \""+memories.Top+"/projects/{repo}\"\n")
				return gittest.New(t, "weather").Top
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
			name: "~ and {repo} in a list of paths",
			setup: func(t *testing.T) string {
				repo := gittest.New(t, "weather")
				repo.Commit("first", map[string]string{
					".claude/cortex.toml": "[container]\nextra_mounts = [\"~/hosts\", \"~/{repo}-data\"]\n"})
				return repo.Top
			},
			check:  settings.DefaultCheck,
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
			var mistake *settings.Error
			if c.errorFile != "" {
				if !errors.As(err, &mistake) || !strings.HasSuffix(mistake.File, c.errorFile) || mistake.Line != c.errorLine {
					t.Fatalf("want an error in %s at line %d, got %v", c.errorFile, c.errorLine, err)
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
