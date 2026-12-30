// Test of pre-commit: formatting what is staged, plain markdown, and instruction files with the memory elsewhere.
package hooks_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cortex/internal/gittest"
)

// The stand-in formatter formats every file of the copy, as nix fmt does without arguments.
const standIn = `[repo]
format = 'git ls-files -z | xargs -0 sed -i s/unformatted/formatted/'
`

func TestPreCommit(t *testing.T) {
	// corrects stages a text and the correction of a mistake that the default branch has
	corrects := func(text string) func(t *testing.T, repo *gittest.Repo) string {
		return func(t *testing.T, repo *gittest.Repo) string {
			repo.Commit("chore: a setting", mistaken)
			repo.AddOrigin("main")
			repo.Write(map[string]string{".claude/cortex.toml": "[repo]\n", "a.md": text})
			repo.Git("add", "--all")
			return repo.Top
		}
	}
	cases := []struct {
		name     string
		settings string
		// prepare changes the repo after its first commit; commit is the git command, which runs once more if again is set.
		prepare func(t *testing.T, repo *gittest.Repo) string
		commit  []string
		again   bool
		refused bool
		output  []string
		// files are the contents wanted in HEAD and in the work tree; staged are those wanted in the index apart from HEAD;
		// outside are those wanted in the files beside the repo.
		files, worktree, staged, outside map[string]string
	}{
		{
			name:     "formatted and taken back",
			settings: standIn,
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				repo.Write(map[string]string{"a.txt": "unformatted\n", "docs/b c.txt": "unformatted\n"})
				repo.Git("add", "a.txt", "docs/b c.txt")
				return repo.Top
			},
			commit:   []string{"commit", "-m", "feat: a"},
			files:    map[string]string{"a.txt": "formatted\n", "docs/b c.txt": "formatted\n"},
			worktree: map[string]string{"a.txt": "formatted\n", "docs/b c.txt": "formatted\n"},
		},
		{
			name:     "a file the commit doesn't change stays out",
			settings: standIn,
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				repo.Commit("feat: old", map[string]string{"old.txt": "unformatted\n"})
				repo.Write(map[string]string{"a.txt": "unformatted\n"})
				repo.Git("add", "a.txt")
				return repo.Top
			},
			commit:   []string{"commit", "-m", "feat: a"},
			files:    map[string]string{"a.txt": "formatted\n", "old.txt": "unformatted\n"},
			worktree: map[string]string{"old.txt": "unformatted\n"},
		},
		{
			name:     "a file staged in part is named and left as it is",
			settings: standIn,
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				repo.Write(map[string]string{"a.txt": "unformatted 1\n"})
				repo.Git("add", "a.txt")
				repo.Write(map[string]string{"a.txt": "unformatted 1\nunformatted 2\n"})
				return repo.Top
			},
			commit:   []string{"commit", "-m", "feat: a"},
			output:   []string{"skipped format   a.txt has unstaged changes\n"},
			files:    map[string]string{"a.txt": "unformatted 1\n"},
			worktree: map[string]string{"a.txt": "unformatted 1\nunformatted 2\n"},
		},
		{
			name:     "a commit of a named file stops once, and a file staged apart stays",
			settings: standIn,
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				repo.Commit("feat: two", map[string]string{"a.txt": "one\n", "g.txt": "one\n"})
				repo.Write(map[string]string{"g.txt": "unformatted g\n"})
				repo.Git("add", "g.txt")
				repo.Write(map[string]string{"a.txt": "unformatted a\n"})
				return repo.Top
			},
			commit:   []string{"commit", "-m", "feat: a", "a.txt"},
			again:    true,
			output:   []string{"error: formatted a.txt, commit again\n"},
			files:    map[string]string{"a.txt": "formatted a\n", "g.txt": "one\n"},
			worktree: map[string]string{"a.txt": "formatted a\n", "g.txt": "unformatted g\n"},
			staged:   map[string]string{"g.txt": "unformatted g\n"},
		},
		{
			name:     "a commit with -a at the first try",
			settings: standIn,
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				repo.Commit("feat: a", map[string]string{"a.txt": "one\n"})
				repo.Write(map[string]string{"a.txt": "unformatted\n"})
				return repo.Top
			},
			commit:   []string{"commit", "-a", "-m", "feat: a"},
			files:    map[string]string{"a.txt": "formatted\n"},
			worktree: map[string]string{"a.txt": "formatted\n"},
		},
		{
			name: "a formatter reached through links inside the repo",
			// the script and its rules each through a link, as a flake may import a file through one
			settings: "[repo]\nformat = 'sh scripts/format'\n",
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				repo.Write(map[string]string{
					"tools/format.sh":  "git ls-files -z -- '*.txt' | xargs -0 sed -i -f rules/format.sed\n",
					"tools/format.sed": "s/unformatted/formatted/\n",
				})
				link(t, "../tools/format.sh", filepath.Join(repo.Top, "scripts", "format"))
				link(t, "tools", filepath.Join(repo.Top, "rules"))
				repo.Commit("feat: a formatter", nil)
				repo.Write(map[string]string{"a.txt": "unformatted\n"})
				repo.Git("add", "a.txt")
				return repo.Top
			},
			commit:   []string{"commit", "-m", "feat: a"},
			files:    map[string]string{"a.txt": "formatted\n"},
			worktree: map[string]string{"a.txt": "formatted\n"},
		},
		{
			name: "links out of the repo, added and turned into one, and a link turned into a file",
			// a formatter that writes through links, and writes files where the copy has none
			settings: "[repo]\nformat = 'git ls-files -z | xargs -0 sed -i --follow-symlinks s/unformatted/formatted/" +
				" && printf \"formatted\\n\" | tee added.txt old.txt'\n",
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				beside := filepath.Dir(repo.Top)
				gittest.Write(t, filepath.Join(beside, "a.txt"), "unformatted\n")
				gittest.Write(t, filepath.Join(beside, "b.txt"), "unformatted\n")
				gittest.Write(t, filepath.Join(beside, "c.txt"), "unformatted\n")
				repo.Write(map[string]string{"old.txt": "one\n", "kept.txt": "unformatted\n"})
				link(t, "README.md", filepath.Join(repo.Top, "was-link.txt"))
				repo.Commit("feat: old", nil)
				repo.Git("rm", "--quiet", "old.txt", "was-link.txt")
				link(t, filepath.Join(beside, "a.txt"), filepath.Join(repo.Top, "added.txt"))
				link(t, filepath.Join(beside, "b.txt"), filepath.Join(repo.Top, "old.txt"))
				// out through a second link, absolutely into the work tree, and to nothing
				link(t, "second.txt", filepath.Join(repo.Top, "chain.txt"))
				link(t, filepath.Join("..", "c.txt"), filepath.Join(repo.Top, "second.txt"))
				link(t, filepath.Join(repo.Top, "kept.txt"), filepath.Join(repo.Top, "absolute.txt"))
				link(t, filepath.Join(beside, "missing.txt"), filepath.Join(repo.Top, "nothing.txt"))
				repo.Write(map[string]string{"was-link.txt": "unformatted\n"})
				repo.Git("add", "--all")
				return repo.Top
			},
			commit:   []string{"commit", "-m", "feat: links"},
			files:    map[string]string{"was-link.txt": "formatted\n", "kept.txt": "unformatted\n"},
			worktree: map[string]string{"was-link.txt": "formatted\n", "kept.txt": "unformatted\n"},
			outside:  map[string]string{"a.txt": "unformatted\n", "b.txt": "unformatted\n", "c.txt": "unformatted\n"},
		},
		{
			name:     "a commit in a linked worktree",
			settings: standIn,
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				folder := filepath.Join(t.TempDir(), "forecast-view")
				repo.Git("worktree", "add", "--quiet", "-b", "forecast-view", folder)
				gittest.Run(t, folder, "sh", "-c", "printf 'unformatted\\n' > a.txt && git add a.txt")
				return folder
			},
			commit:   []string{"commit", "-m", "feat: a"},
			files:    map[string]string{"a.txt": "formatted\n"},
			worktree: map[string]string{"a.txt": "formatted\n"},
		},
		{
			name: "a commit that changes no file, without the formatter",
			// the formatter would refuse the commit if it ran
			settings: "[repo]\nformat = 'echo the formatter ran; exit 1'\n",
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				return repo.Top
			},
			commit: []string{"commit", "--amend", "-m", "feat: start again"},
			files:  map[string]string{"README.md": "# weather\n"},
		},
		{
			name: "a flake without a formatter",
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				gittest.StandIn(t, "nix",
					`echo "error: flake 'git+file:///home/user/weather' does not provide attribute 'formatter.x86_64-linux'" >&2; exit 1`)
				repo.Write(map[string]string{"flake.nix": "{ }\n", "a.txt": "unformatted\n"})
				repo.Git("add", "--all")
				return repo.Top
			},
			commit: []string{"commit", "-m", "feat: a"},
			output: []string{"skipped format   no formatter in flake.nix\n"},
			files:  map[string]string{"a.txt": "unformatted\n"},
		},
		{
			name: "no flake",
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				repo.Write(map[string]string{"a.txt": "unformatted\n"})
				repo.Git("add", "--all")
				return repo.Top
			},
			commit: []string{"commit", "-m", "feat: a"},
			output: []string{"skipped format   no flake.nix\n"},
			files:  map[string]string{"a.txt": "unformatted\n"},
		},
		{
			name:     "an em dash in markdown with commit.plain",
			settings: "[commit]\nplain = true\n",
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				repo.Write(map[string]string{"README.md": "# weather\n\nsunny \u2014 warm\n"})
				repo.Git("add", "--all")
				return repo.Top
			},
			commit:  []string{"commit", "-m", "docs: weather"},
			refused: true,
			output:  []string{"README.md:3: U+2014 \"\u2014\" is a special character"},
		},
		{
			name:     "an em dash in a markdown line that starts with ++, with commit.plain",
			settings: "[commit]\nplain = true\n",
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				repo.Write(map[string]string{"README.md": "# weather\n++ sunny \u2014 warm\n"})
				repo.Git("add", "--all")
				return repo.Top
			},
			commit:  []string{"commit", "-m", "docs: weather"},
			refused: true,
			output:  []string{"README.md:2: U+2014 \"\u2014\" is a special character"},
		},
		{
			name:     "an em dash after a markdown line over 64 KiB, with commit.plain",
			settings: "[commit]\nplain = true\n",
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				repo.Write(map[string]string{"README.md": "# weather\n\n" + strings.Repeat("a", 70000) + "\nsunny \u2014 warm\n"})
				repo.Git("add", "--all")
				return repo.Top
			},
			commit:  []string{"commit", "-m", "docs: weather"},
			refused: true,
			output:  []string{"README.md:4: U+2014 \"\u2014\" is a special character"},
		},
		{
			name:     "an em dash that the markdown has already, with commit.plain",
			settings: "[commit]\nplain = true\n",
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				repo.Commit("docs: weather", map[string]string{"README.md": "sunny \u2014 warm\n"})
				repo.Write(map[string]string{"README.md": "sunny \u2014 warm\nand dry\n"})
				repo.Git("add", "--all")
				return repo.Top
			},
			commit: []string{"commit", "-m", "docs: dry"},
			files:  map[string]string{"README.md": "sunny \u2014 warm\nand dry\n"},
		},
		{
			name:     "über and keyboard signs in markdown with commit.plain",
			settings: "[commit]\nplain = true\n",
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				repo.Write(map[string]string{"README.md": "# weather\n\nüber Nacht, 20 °C, € 5, § 3\n"})
				repo.Git("add", "--all")
				return repo.Top
			},
			commit: []string{"commit", "-m", "docs: weather"},
			files:  map[string]string{"README.md": "# weather\n\nüber Nacht, 20 °C, € 5, § 3\n"},
		},
		{
			name: "instruction files added, with the memory elsewhere",
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				memoryElsewhere(t)
				repo.Write(map[string]string{"AGENTS.md": "# weather\n", "CLAUDE.md": "# weather\n"})
				repo.Git("add", "--all")
				return repo.Top
			},
			commit:  []string{"commit", "-m", "docs: memory"},
			refused: true,
			output: []string{"AGENTS.md belongs in the memory,", "CLAUDE.md belongs in the memory,",
				"\nhint:  git restore --staged CLAUDE.md\n"},
		},
		{
			name: "a file in .claude changed, with the memory elsewhere",
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				repo.Commit("docs: memory", map[string]string{".claude/log.md": "one\n"})
				memoryElsewhere(t)
				repo.Write(map[string]string{".claude/log.md": "two\n"})
				repo.Git("add", "--all")
				return repo.Top
			},
			commit:  []string{"commit", "-m", "docs: memory"},
			refused: true,
			output:  []string{".claude/log.md belongs in the memory"},
		},
		{
			name: ".claude and an instruction file as links, with the memory elsewhere",
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				repo.Commit("docs: memory", map[string]string{"CLAUDE.md": "one\n"})
				memoryElsewhere(t)
				repo.Git("rm", "--quiet", "CLAUDE.md")
				for _, name := range []string{".claude", "CLAUDE.md"} {
					link(t, t.TempDir(), filepath.Join(repo.Top, name))
				}
				repo.Git("add", "--all")
				return repo.Top
			},
			commit:  []string{"commit", "-m", "docs: memory"},
			refused: true,
			output:  []string{".claude belongs in the memory", "CLAUDE.md belongs in the memory"},
		},
		{
			name:     "a mistake in the project's file on the default branch: a warning, and nothing is formatted",
			settings: standIn + "[commit]\nplain = true\n",
			prepare:  corrects("unformatted\n"),
			commit:   []string{"commit", "-m", "fix: the setting"},
			output:   []string{warned},
			files:    map[string]string{"a.md": "unformatted\n", ".claude/cortex.toml": "[repo]\n"},
			worktree: map[string]string{"a.md": "unformatted\n"},
		},
		{
			name:     "a mistake in the project's file on the default branch: commit.plain of the user's settings counts",
			settings: "[commit]\nplain = true\n",
			prepare:  corrects("sunny \u2014 warm\n"),
			commit:   []string{"commit", "-m", "fix: the setting"},
			refused:  true,
			output:   []string{warned, "error: a.md:1: U+2014"},
		},
		{
			name: "an instruction file deleted, with the memory elsewhere",
			prepare: func(t *testing.T, repo *gittest.Repo) string {
				repo.Commit("docs: memory", map[string]string{"AGENTS.md": "one\n"})
				memoryElsewhere(t)
				repo.Git("rm", "--quiet", "AGENTS.md")
				return repo.Top
			},
			commit: []string{"commit", "-m", "docs: no memory"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo := setup(t, c.settings)
			folder := c.prepare(t, repo)
			before := gittest.Run(t, folder, "git", "rev-parse", "HEAD")
			text, ok := hooked(t, folder, c.commit...)
			if c.again {
				if ok || gittest.Run(t, folder, "git", "rev-parse", "HEAD") != before {
					t.Fatalf("the first try wasn't stopped:\n%s", text)
				}
				gittest.Contains(t, text, c.output...)
				text, ok = hooked(t, folder, c.commit...)
			} else {
				gittest.Contains(t, text, c.output...)
			}
			if ok == c.refused {
				t.Fatalf("refused %v, want %v:\n%s", !ok, c.refused, text)
			}
			if c.refused {
				if after := gittest.Run(t, folder, "git", "rev-parse", "HEAD"); after != before {
					t.Errorf("committed although refused")
				}
				return
			}
			for path, want := range c.files {
				if got := gittest.Run(t, folder, "git", "show", "HEAD:"+path); got+"\n" != want {
					t.Errorf("HEAD:%s is %q, want %q", path, got, want)
				}
			}
			for path, want := range c.worktree {
				if got, _ := os.ReadFile(filepath.Join(folder, path)); string(got) != want {
					t.Errorf("%s in the work tree is %q, want %q", path, got, want)
				}
			}
			for path, want := range c.outside {
				if got, _ := os.ReadFile(filepath.Join(filepath.Dir(repo.Top), path)); string(got) != want {
					t.Errorf("%s beside the repo is %q, want %q", path, got, want)
				}
			}
			// the index equals the commit, apart from what was staged for later
			diff := gittest.Run(t, folder, "git", "diff", "--cached", "--name-only")
			wantDiff := ""
			for path, want := range c.staged {
				wantDiff = path
				if got := gittest.Run(t, folder, "git", "show", ":"+path); got+"\n" != want {
					t.Errorf("the index has %s as %q, want %q", path, got, want)
				}
			}
			if diff != wantDiff {
				t.Errorf("the index differs from HEAD in %q, want %q", diff, wantDiff)
			}
		})
	}
}

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// memoryElsewhere sets memory.project to a folder outside the repo.
func memoryElsewhere(t *testing.T) {
	t.Helper()
	gittest.UserSettings(t, "[memory]\nproject = \""+filepath.Join(t.TempDir(), "{repo}")+"\"\n")
}
