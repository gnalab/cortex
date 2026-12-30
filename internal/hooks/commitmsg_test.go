// Test of commit-msg: the form of the subject, git's own messages, and special characters.
package hooks_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cortex/internal/gittest"
)

func TestCommitMessage(t *testing.T) {
	long := "feat: " + strings.Repeat("a", 67)
	cases := []struct {
		name string
		// anyForm leaves commit.form out, and settings are more lines of [commit].
		anyForm  bool
		settings string
		message  string
		// verbose commits with -v through an editor that writes message above git's template.
		verbose bool
		// mistaken has a mistake in the project's file, in a repo without a remote.
		mistaken bool
		// merge has git make the commit of a merge, which runs no pre-commit.
		merge   bool
		refused bool
		output  string
	}{
		{name: "valid", message: "feat(forecast): show five days"},
		{name: "without a scope", message: "fix: added a time limit"},
		{name: "a breaking change", message: "feat(api)!: drop the first version"},
		{name: "72 characters", message: long[:72]},
		{name: "too long", message: long, refused: true, output: "the subject has 73 characters, at most 72 fit"},
		{name: "the wrong form", message: "Added the forecast", refused: true, output: `the subject "Added the forecast" isn't type(scope): text`},
		{name: "a second space", message: "feat:  five days", refused: true, output: "isn't type(scope): text"},
		{name: "a merge", message: "Merge branch 'forecast-view' into dev"},
		{name: "a revert", message: "Revert \"feat: show five days\""},
		{name: "a reapply", message: "Reapply \"feat: show five days\""},
		{name: "fixup!", message: "fixup! feat: show five days"},
		{name: "squash!", message: "squash! feat: show five days"},
		{name: "amend!", message: "amend! feat: show five days"},
		{name: "leading blank lines and comments", message: "\n\n# a comment\nfeat: show five days\n\n# another"},
		{name: "without commit.form", anyForm: true, message: "Added the forecast"},
		{
			name: "a name that isn't a setting", settings: "plain = true\nstyle = true\n",
			message: "feat: show five days", refused: true, output: "config.toml:3: commit.style is not a setting",
		},
		{
			name: "a merge with a name that isn't a setting", settings: "style = true\n",
			message: "Merge branch 'forecast-view'", merge: true, refused: true, output: "config.toml:2: commit.style is not a setting",
		},
		{
			name: "an em dash with commit.plain", settings: "plain = true\n",
			message: "feat: sunny \u2014 warm", refused: true, output: "the message, line 1: U+2014",
		},
		{
			name: "an em dash with commit.plain, beside a mistake in the project's file", settings: "plain = true\n",
			message: "feat: sunny \u2014 warm", mistaken: true, refused: true, output: strings.Replace(warned, "origin/main", "HEAD", 1) + "error: the message, line 1: U+2014",
		},
		{
			name: "letters, combining marks and digits of any script and keyboard signs with commit.plain", settings: "plain = true\n",
			message: "feat: über Nacht, 20 °C, € 5, § 3\n\n\te\u0301 \u0939\u093f \u0969",
		},
		{
			name: "with -v, an em dash only in the diff", settings: "plain = true\n",
			message: "feat: plain", verbose: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			commit := "[commit]\n" + c.settings
			if !c.anyForm {
				commit += "form = true\n"
			}
			repo := setup(t, commit)
			if c.mistaken {
				repo.Commit("chore: a setting", mistaken)
			}
			repo.Write(map[string]string{"a.txt": "sunny \u2014 warm\n"})
			repo.Git("add", "a.txt")
			before := repo.Git("rev-parse", "HEAD")
			arguments := []string{"commit", "--cleanup=strip", "-F", write(t, c.message)}
			if c.verbose {
				t.Setenv("GIT_EDITOR", editor(t, c.message))
				arguments = []string{"commit", "-v"}
			}
			if c.merge {
				repo.Git("switch", "--quiet", "-c", "work")
				repo.Git("commit", "--quiet", "-m", "feat: work")
				repo.Git("switch", "--quiet", "main")
				arguments = []string{"merge", "--no-ff", "-m", c.message, "work"}
			}
			text, ok := hooked(t, repo.Top, arguments...)
			if ok == c.refused || c.refused && repo.Git("rev-parse", "HEAD") != before {
				t.Fatalf("refused %v, want %v:\n%s", !ok, c.refused, text)
			}
			gittest.Contains(t, text, c.output)
		})
	}
}

func write(t *testing.T, message string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "message")
	if err := os.WriteFile(file, []byte(message+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

// editor is a script that puts message above what git wrote into the file.
func editor(t *testing.T, message string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "editor")
	content := "#!/bin/sh\n{ cat " + write(t, message) + "; cat \"$1\"; } > \"$1.new\" && mv \"$1.new\" \"$1\"\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}
