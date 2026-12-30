// Test of cortex pr with a number, for a pull request of someone else on GitHub.
package pr_test

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cortex/internal/forgetest"
	"cortex/internal/gittest"
	"cortex/internal/hooks"
	"cortex/internal/output"
	"cortex/internal/pr"
	"cortex/internal/settings"
)

func (s *scene) others(files map[string]string) {
	s.t.Helper()
	s.github = forgetest.NewGitHub(s.t, "owner", "weather")
	s.repo.Git("push", "--quiet", s.github.BareRepo, "main")
	s.setTable("pr", fmt.Sprintf("others = %q", s.github.Address))
	if files != nil {
		s.pull("feat: four lines", files)
	}
}

func (s *scene) pull(message string, files map[string]string) {
	s.t.Helper()
	head := s.repo.CommitOn("main", message, files, gittest.Contributor)
	s.github.SetPull(5, "Four lines", "contributor", "four-lines", head, s.repo.Top)
}

func (s *scene) addCommit(message string, files map[string]string) {
	s.t.Helper()
	head := gittest.Run(s.t, s.github.BareRepo, "git", "rev-parse", "refs/pull/5/head")
	s.github.SetPull(5, "Four lines", "contributor", "four-lines", s.repo.CommitOn(head, message, files, gittest.Contributor), s.repo.Top)
}

func (s *scene) typeHint(text string) {
	s.t.Helper()
	_, hint, _ := strings.Cut(text, "\nhint:  ")
	gittest.Run(s.t, s.repo.Top, "sh", "-e", "-c", hint)
}

// one text each time the editor opens; it returns the file that keeps what the editor was given
func (s *scene) editor(texts ...string) string {
	s.t.Helper()
	folder := s.t.TempDir()
	for i, text := range texts {
		gittest.Write(s.t, filepath.Join(folder, fmt.Sprint(i)), text)
	}
	program, given := filepath.Join(folder, "editor"), filepath.Join(folder, "given")
	gittest.Write(s.t, program, fmt.Sprintf("#!/bin/sh\ncd %q\ncat \"$1\" >> given\n"+
		"for text in 0 1 2; do if test -e $text; then mv $text \"$1\"; exit; fi; done\nexit 1\n", folder))
	if err := os.Chmod(program, 0o755); err != nil {
		s.t.Fatal(err)
	}
	s.t.Setenv("GIT_EDITOR", program)
	return given
}

func (s *scene) brought() {
	s.t.Helper()
	parents := gittest.Run(s.t, s.remote, "git", "log", "-1", "--no-show-signature", "--format=%P", "pr-5")
	want := gittest.Run(s.t, s.remote, "git", "rev-parse", "main") + " " + gittest.Run(s.t, s.github.BareRepo, "git", "rev-parse", "refs/pull/5/head")
	if parents != want {
		s.t.Errorf("pr-5 has the parents %s, want %s", parents, want)
	}
}

func (s *scene) takes(answer string, parts ...string) {
	s.t.Helper()
	before := s.repo.State("")
	s.succeeds(answer, []string{"5"}, parts...)
	s.brought()
	if after := s.repo.State(""); after != before {
		s.t.Errorf("changed from\n%s\nto\n%s", before, after)
	}
}

func TestPrNumber(t *testing.T) {
	four := map[string]string{"forecast.txt": "one\ntwo\nthree\nfour\n"}
	const asked = "Run checks and open a pull request into main? [y/N] "
	const help = "\n# ------------------------ >8 ------------------------\n" +
		"# The title of the merge and of its pull request, then an empty line and the text.\n" +
		"# The line with >8 and everything below it is left out, and an empty title stops cortex.\n"
	const given = "Four lines (GH-5)\n" + help
	const words = "- Four lines.\n\n## Why\n\nBecause.\n#12 asks for it" + help + "is the editor's help"
	cases := []struct {
		name string
		run  func(s *scene)
	}{
		{
			name: "behind main, then run again, after main moved on, and after its author went on",
			run: func(s *scene) {
				// the checks run on the files the change shows, without a filter of the owner's that the pull request names
				s.repo.Git("config", "--global", "filter.hide.smudge", "sed s/four/hidden/")
				s.setTable("repo", `check = 'grep -qx four forecast.txt && touch "$RAN"'`)
				s.setTable("commit", "form = true")
				s.others(map[string]string{"forecast.txt": four["forecast.txt"], ".gitattributes": "forecast.txt filter=hide\n"})
				s.commitOnRemote("docs: by the hour", map[string]string{"README.md": "weather, by the hour\n"})
				s.signing()
				opened := s.editor("Four lines (GH-5)\n", "feat: four lines (GH-5)\n\n"+words+"\n"+help)
				s.takes("y\ny\n",
					// the number is a link, which a log shows with its address
					"weather  #5, http://127.0.0.1:", "/owner/weather/pull/5 by @contributor -> main, 1 commit\n  Four lines\n\n  ",
					" feat: four lines\n    Author: Contributor <contributor@example.org>\n  2 files changed, 2 insertions\n",
					"\nforecast.txt  +1 -0\n@@ -1,3 +1,4 @@\n one\n two\n three\n+four\n\n"+asked,
					"\nerror: the subject \"Four lines (GH-5)\" isn't type(scope): text\n\nEdit it again? [y/N] ",
					"ok      push     pr-5, signed\nok      pr       "+s.forgejo.URL+"/pulls/1\n")
				if text, _ := os.ReadFile(opened); string(text) != given+given {
					s.t.Errorf("the editor got\n%s", text)
				}
				s.opened(1, "pr-5", "feat: four lines (GH-5)", words)
				if file := s.repo.Git("show", "origin/pr-5:README.md"); file != "weather, by the hour" {
					s.t.Errorf("the merge lacks main's change: %s", file)
				}

				const again = "Run checks and update pull request #1? [y/N] "
				s.t.Setenv("GIT_EDITOR", "true")
				s.repo.Git("config", "--global", "log.showSignature", "true")
				s.t.Setenv("GIT_COMMITTER_DATE", "2026-12-27T14:05:00+01:00")
				s.changesNothing(0, "y\n", []string{"5"}, again, "skipped push     already up to date\n", "/pulls/1, unchanged\n")

				s.commitOnRemote("docs: by the minute", map[string]string{"README.md": "weather, by the minute\n"})
				opened = s.editor("feat: four more lines (GH-5)\n")
				s.takes("y\n", again, "/pulls/1, updated\n")
				if text, _ := os.ReadFile(opened); !strings.HasPrefix(string(text), "feat: four lines (GH-5)\n\n"+words+"\n"+help) {
					s.t.Errorf("the editor got\n%s", text)
				}
				s.opened(1, "pr-5", "feat: four more lines (GH-5)", "")

				// the contributor replaced the commit; the merge of the old one was pushed from here
				s.pull("feat: five lines", map[string]string{"forecast.txt": "one\ntwo\nthree\nfour\nfive\n"})
				s.editor("feat: five lines (GH-5)\n")
				s.takes("y\n", "\n+five\n", again)

				// checked out, it is a branch like any other
				s.repo.Git("switch", "--quiet", "pr-5")
				s.commitOnRemote("docs: by the second", map[string]string{"README.md": "weather, by the second\n"})
				s.changesNothing(1, "", nil, "error: pr-5 has a merge commit and isn't on top of main\nhint:  git merge origin/main\n")
				s.repo.Git("merge", "--quiet", "origin/main")
				s.repo.Commit("fix: mine", map[string]string{"mine.txt": "mine\n"})
				s.succeeds("y\n", nil, "/pulls/1, updated\n")

				// cortex pr 5 would remove that, and its hint leads to a branch that cortex pr takes
				const removes, way = "error: pr-5 has commits that cortex pr 5 would remove\n", "hint:  git switch pr-5 && git pull --ff-only"
				s.repo.Git("switch", "--quiet", "main")
				text := s.changesNothing(1, "", []string{"5"}, "\n+five\n", "\n"+removes+way+"\n")
				s.lacks(text, "[y/N]")
				s.addCommit("feat: snow", map[string]string{"snow.txt": "white\n"})
				head := gittest.Run(s.t, s.github.BareRepo, "git", "rev-parse", "refs/pull/5/head")
				text = s.changesNothing(1, "", []string{"5", "--dry-run"}, "\n+white\n", "\n"+removes+way+" && git merge "+head[:7]+"\n")
				s.lacks(text, "git push")
				s.typeHint(text)
				s.succeeds("y\n", nil, "/pulls/1, updated\n")
				gittest.Run(s.t, s.remote, "git", "merge-base", "--is-ancestor", head, "pr-5")
				gittest.Run(s.t, s.remote, "git", "cat-file", "-e", "pr-5:mine.txt")
			},
		},
		{
			name: "an old local pr-5 doesn't replace the merge that a later cortex pr 5 pushed",
			run: func(s *scene) {
				s.others(four)
				s.editor("feat: four lines (GH-5)\n")
				s.takes("y\n", "/pulls/1\n")
				s.repo.Git("switch", "--quiet", "pr-5")
				old := s.repo.Git("rev-parse", "pr-5")
				s.addCommit("fix: snow", map[string]string{"snow.txt": "white\n"})
				theirs := gittest.Run(s.t, s.github.BareRepo, "git", "rev-parse", "refs/pull/5/head")
				s.t.Setenv("GIT_EDITOR", "true")
				s.takes("y\n", "/pulls/1, updated\n")
				merge := gittest.Run(s.t, s.remote, "git", "rev-parse", "pr-5")

				const lost = "error: pr-5 on origin has commits that aren't here\nhint:  git pull "
				asItIs := s.changesNothing(1, "", []string{"--yes"}, lost+"--no-rebase origin pr-5\n")
				s.lacks(asItIs, "checks")
				s.repo.Commit("fix: mine", map[string]string{"mine.txt": "mine\n"})
				fixed := s.changesNothing(1, "", []string{"--yes"}, lost+"--no-rebase origin pr-5\n")
				s.repo.Git("reset", "--quiet", "--soft", "origin/main")
				s.repo.Commit("feat: one commit", nil)
				s.changesNothing(1, "", []string{"--yes"}, lost+"--rebase origin pr-5\n")
				s.repo.Git("reset", "--quiet", "--hard", "HEAD@{2}")

				for _, hint := range []string{fixed, asItIs} {
					s.typeHint(hint)
					s.succeeds("", []string{"--yes"}, "/pulls/1, updated\n")
					s.proposed(1, s.remote, "pr-5", "feat: four lines (GH-5)", "")
					gittest.Run(s.t, s.remote, "git", "merge-base", "--is-ancestor", theirs, "pr-5")
					// the same again without the fix
					s.repo.Git("reset", "--quiet", "--hard", old)
					s.repo.Git("push", "--quiet", "--force", s.remote, merge+":refs/heads/pr-5")
				}
			},
		},
		{
			name: "no, no title, a red check and a dry run leave everything as it was; before the yes nothing of it runs",
			run: func(s *scene) {
				s.setTable("repo", checkRuns)
				s.commitOnRemote("chore: a flake", map[string]string{settings.FlakeFile: "{ outputs = _: { }; }\n"})
				s.repo.Git("pull", "--quiet", s.remote, "main")
				s.others(map[string]string{settings.FlakeFile: gittest.Removed})
				s.changesNothing(1, "n\n", []string{"5"}, asked+"Aborted.\n")
				s.changesNothing(0, "", []string{"5", "--dry-run"}, "  git switch --detach origin/main\n  git merge --no-ff -m '<title> (GH-5)' ",
					"\n  touch \"$RAN\"\n", "\n  git push origin HEAD:refs/heads/pr-5\n  then a pull request into main\n")
				s.editor("\n\n- Four lines.\n" + help)
				s.changesNothing(1, "y\n", []string{"5"}, "error: aborting due to empty title\n")
				s.t.Setenv("GIT_EDITOR", "exit 3; vi")
				s.changesNothing(1, "y\n", []string{"5"}, "error: exit 3; vi exited with 3\n")
				s.editor("Four lines\n")
				s.setTable("commit", "form = true")
				s.changesNothing(1, "y\nn\n", []string{"5"}, "Edit it again? [y/N] Aborted.\n")
				if _, err := os.Stat(s.ran); err == nil {
					s.t.Errorf("the checks ran")
				}
				s.setTable("repo", fmt.Sprintf("check = %q", settings.DefaultCheck))
				s.editor("chore: no flake\n")
				s.changesNothing(1, "y\n", []string{"5"}, "failed  checks   flake.nix removed\n")
			},
		},
		{
			name: "a stranger's pull request hides nothing: invisible characters, what files and settings of the repo and the owner hide, quoted names, and warns of what runs",
			run: func(s *scene) {
				// other tests leave their folders in the shared one while they run
				s.t.Setenv("TMPDIR", s.t.TempDir())
				s.others(nil)
				weather, github := s.repo, s.github
				weather.Commit("chore: attributes and a submodule", map[string]string{".gitattributes": "*.sh -diff\n",
					".gitmodules": "[submodule \"sub\"]\n\tpath = sub\n\turl = ./sub\n\tignore = all\n"})
				// each setting of the repo and the owner that would hide a part of the change, or change its form
				attributes := filepath.Join(os.Getenv("HOME"), "attributes")
				os.WriteFile(attributes, []byte("*.lock binary\n"), 0o644)
				info := filepath.Join(weather.Top, weather.Git("rev-parse", "--git-path", "info/attributes"))
				os.WriteFile(info, []byte("*.md -diff\n"), 0o644)
				for name, value := range map[string]string{"diff.noprefix": "true", "diff.ignoreSubmodules": "all",
					"diff.submodule": "log", "core.quotePath": "false", "color.diff": "always"} {
					weather.Git("config", name, value)
				}
				for name, value := range map[string]string{"core.attributesFile": attributes, "core.bigFileThreshold": "10",
					"diff.renames": "false"} {
					weather.Git("config", "--global", name, value)
				}
				weather.Git("push", "--quiet", s.remote, "main")
				weather.Git("push", "--quiet", github.BareRepo, "main")
				head := weather.CommitOn("main", "feat: run it\u200b\n\nFixes #9\u200b\nand more", map[string]string{
					"run.sh": "echo hi\u200b there\n", "logo.png": "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR", "h\u00e4.txt": "one\n",
					"say \"hi\"\n.txt": "two\n", "sub": gittest.Gitlink(weather.Git("rev-parse", "main")), "package.lock": "lock = 1\n",
					"notes.md": "a note\n", "forecast.txt": gittest.Removed, "forecast-days.txt": forecast,
					".github/workflows/ci.yml": "on: push\n", ".forgejo/workflows/ci.yml": "on: push\n", settings.FlakeFile: "{ outputs = _: { }; }\n",
					settings.FlakeLockFile:         "{}\n",
					".claude/" + settings.FileName: "[container]\nextra_mounts = [\"~/.ssh\"]\n[repo]\ncheck = \"sh run.sh; true\"\n",
					// a NUL makes git call a script binary, which the check could still run
					"check.sh": gittest.Executable("echo checking\n# \x00\n")}, gittest.Contributor)
				// two commits as someone could write them: one that names another encoding, one with a NUL in its body
				tree := weather.Git("rev-parse", head+"^{tree}")
				written := func(parent, headers, message string) string {
					path := filepath.Join(os.Getenv("HOME"), "commit")
					identity := gittest.Contributor + " 1798376700 +0100\n"
					os.WriteFile(path, []byte("tree "+tree+"\nparent "+parent+"\nauthor "+identity+"committer "+identity+
						headers+"\n"+message), 0o644)
					return weather.Git("hash-object", "-t", "commit", "-w", "--literally", path)
				}
				encoded := written(head, "encoding UTF-16LE\n", "feat: a!\n\nFixes #12\n")
				head = written(encoded, "", "feat: nul\n\nfirst\x00\nFixes #13 after nul\n")
				github.SetPull(5, "Run\u200b it", "contributor", "run\u200d-it", head, weather.Top)
				github.Close(5)
				text := s.changesNothing(0, "", []string{"5", "--dry-run"}, "/owner/weather/pull/5 by @contributor -> main, 3 commits\n  Run\\u200b it\n\n  ",
					" feat: nul\n    Author: Contributor <contributor@example.org>\n    first\\x00\n    Fixes #13 after nul\n  ",
					" feat: a!\n    Author: Contributor <contributor@example.org>\n    Fixes #12\n  ",
					" feat: run it\\u200b\n    Author: Contributor <contributor@example.org>\n    Fixes #9\\u200b\n    and more\n"+
						"  14 files changed, 14 insertions\n\n",
					"\nlogo.png  binary, 16 bytes, new, not executable\n  git show ", ":logo.png | cat -v\n",
					"\ncheck.sh  binary, 18 bytes, new, executable\n  git show ", ":check.sh | cat -v\n",
					"\nrun.sh  +1 -0, new, mode 100644\n@@ -0,0 +1 @@\n+echo hi\\u200b there\n", "\nh\u00e4.txt  +1 -0, new, mode 100644\n",
					"\nsay \"hi\"\\x0a.txt  +1 -0, new, mode 100644\n", "\nsub  +1 -0, new, mode 160000\n",
					"+Subproject commit ", "\npackage.lock  +1 -0, new, mode 100644\n", "+lock = 1\n",
					"\nnotes.md  +1 -0, new, mode 100644\n", "+a note\n", "\nforecast-days.txt  +0 -0, renamed from forecast.txt\n",
					"\nwarning: pull request #5 is closed\nwarning: run.sh:1 has hidden characters, shown as escapes\n"+
						"warning: check.sh becomes executable\n"+
						"warning: .forgejo/workflows/ci.yml changes, which runs on your runner\n"+
						"warning: .github/workflows/ci.yml changes, which runs on your runner\n"+
						"warning: flake.lock changes, which the checks use\n"+
						"warning: flake.nix changes, which the checks run\n"+
						"warning: .claude/cortex.toml changes what a session gets\n  extra_mounts: nothing -> ~/.ssh\n"+
						"warning: .claude/cortex.toml changes what runs with your rights\n  check: not set -> sh run.sh; true\n"+
						"warning: 2 binary files not shown; the checks may run them\n",
					"  git merge --no-ff -m '<title> (GH-5)' ", "\n  git push origin HEAD:refs/heads/pr-5\n")
				if strings.ContainsAny(text, "\u200b\u200d") {
					s.t.Errorf("an invisible character passed as it is:\n%q", text)
				}
				if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "cortex-apart-*")); len(left) > 0 {
					s.t.Errorf("the git dir apart is still there: %q", left)
				}
			},
		},
		{
			name: "a mistake in the project's file stops it after the change was shown, unless it corrects the one on main",
			run: func(s *scene) {
				const file, right = ".claude/" + settings.FileName, "[repo]\ncheck = \"true\"\n"
				s.others(map[string]string{file: right + "[forge]\nurl = \"\"\n"})
				s.lacks(s.changesNothing(1, "", []string{"5"}, "\n+url = \"\"\n", "\nerror: "+file+":3 on #5: forge can't be set by a project\n"), "[y/N]")

				s.commitOnRemote("chore: a setting", map[string]string{file: right + "formats = \"true\"\n"})
				s.repo.Git("pull", "--quiet", s.remote, "main")
				s.others(map[string]string{"note.txt": "a note\n"})
				s.lacks(s.changesNothing(1, "", []string{"5"}, "\n+a note\n", "\nerror: "+file+":3 on origin/main: repo.formats is not a setting\n"), "[y/N]")
				s.others(map[string]string{file: right})
				s.changesNothing(1, "n\n", []string{"5"}, "\n-formats = \"true\"\n", "  check: not set -> true\n", asked,
					"\nwarning: "+file+":3 on origin/main: repo.formats is not a setting\n  the project's settings don't count\n")
			},
		},
		{
			name: "it conflicts, is in main already, or changed while it was fetched",
			run: func(s *scene) {
				s.others(map[string]string{"forecast.txt": "one\nzwei\nthree\n"})
				number := []string{"5"}
				s.github.Meanwhile = func() { s.pull("feat: more lines", four) }
				s.changesNothing(1, "", number, "error: #5 changed while it was fetched\n")
				s.others(map[string]string{"forecast.txt": "one\nzwei\nthree\n"})
				s.commitOnRemote("feat: more", map[string]string{"forecast.txt": "one\n2\nthree\n"})
				text := s.changesNothing(1, "", number, "error: #5 conflicts with main in forecast.txt\n")
				s.lacks(text, "hint:")
				head := s.repo.Git("rev-parse", "main")
				s.github.SetPull(5, "Nothing", "contributor", "nothing", head, s.repo.Top)
				s.changesNothing(1, "", number, "error: #5 has no commits that main doesn't have\n")
				s.changesNothing(1, "", []string{"6"}, "error: #6 not found in owner/weather on github.com\n")
			},
		},
		{
			name: "it replaces pr-5 on the forge only if that is cortex's own merge, and touches none here",
			run: func(s *scene) {
				s.others(four)
				number := []string{"5"}
				s.repo.Git("branch", "pr-5", s.repo.CommitOn("main", "fix: mine", map[string]string{"mine.txt": "mine\n"}))
				listed := s.changesNothing(0, "", []string{"5", "--dry-run"})
				s.editor("feat: four lines (GH-5)\n")
				s.takes("y\n", "ok      push     pr-5, not signed\n", "/pulls/1\n")
				merge, theirs := gittest.Run(s.t, s.remote, "git", "rev-parse", "pr-5"), s.repo.Git("rev-parse", "origin/pr-5^2")

				// typed, the commands of the dry run give the same
				typed := filepath.Join(s.t.TempDir(), "typed")
				gittest.Run(s.t, s.repo.Top, "git", "clone", "--quiet", s.repo.Top, typed)
				gittest.Run(s.t, typed, "git", "remote", "set-url", "origin", s.remote)
				gittest.Run(s.t, typed, "git", "fetch", "--quiet", s.github.BareRepo, "refs/pull/5/head")
				gittest.Run(s.t, typed, "git", "fetch", "--quiet", "origin")
				s.repo.Git("push", "--quiet", s.remote, ":refs/heads/pr-5")
				commands := listed[strings.Index(listed, "  git switch "):strings.Index(listed, "  then ")]
				gittest.Run(s.t, typed, "sh", "-e", "-c", commands)
				s.brought()
				if branches := gittest.Run(s.t, typed, "git", "for-each-ref", "--format=%(refname:short)", "refs/heads"); branches != "main" {
					s.t.Errorf("the commands leave the branches %s", branches)
				}

				// each comes from another clone, so the reflog doesn't know it; the last three git would merge just so
				onMerge := s.repo.CommitOn(merge, "fix: on top", map[string]string{"mine.txt": "mine\n"})
				fixed := s.repo.Git("commit-tree", onMerge+"^{tree}", "-p", "main", "-p", theirs, "-m", "feat: four lines")
				above := s.repo.Git("commit-tree", onMerge+"^{tree}", "-p", onMerge, "-p", theirs, "-m", "feat: four lines")
				other := s.repo.Git("commit-tree", "pr-5^{tree}", "-p", "main", "-p", "pr-5", "-m", "feat: mine")
				onTheirs := s.repo.CommitOn(theirs, "fix: theirs", map[string]string{"mine.txt": "mine\n"})
				withFix := s.repo.Git("commit-tree", onTheirs+"^{tree}", "-p", "main", "-p", onTheirs, "-m", "feat: four lines")
				const lost = "+four\n\nerror: pr-5 has commits that cortex pr 5 would remove\nhint:  git switch pr-5 && git pull --ff-only"
				for _, there := range []string{onMerge, fixed, theirs, above, withFix} {
					s.repo.Git("push", "--quiet", "--force", s.remote, there+":refs/heads/pr-5")
					s.changesNothing(1, "", number, lost+"\n")
				}
				s.repo.Git("push", "--quiet", "--force", s.remote, other+":refs/heads/pr-5")
				s.changesNothing(1, "", number, lost+" && git merge "+theirs[:7]+"\n")
				// a fix in the merge stays also if it was pushed from here
				s.repo.Git("push", "--quiet", "--force", "origin", fixed+":refs/heads/pr-5")
				s.changesNothing(1, "", number, lost+"\n")

				// a merge from another clone goes if it brought only commits that the pull request still has
				s.repo.Git("push", "--quiet", "--force", s.remote, merge+":refs/heads/pr-5")
				s.repo.Git("update-ref", "-d", "refs/remotes/origin/pr-5")
				s.signing()
				s.t.Setenv("GIT_EDITOR", "true")
				s.takes("y\n", "ok      push     pr-5, signed\n")
				s.repo.Git("update-ref", "-d", "refs/remotes/origin/pr-5")
				s.pull("feat: four other lines", four)
				s.changesNothing(1, "", number, lost+" && git merge ")

				// and one that main has by now, whoever pushed it
				s.commitOnRemote("feat: all of it", nil)
				gittest.Run(s.t, s.remote, "git", "update-ref", "refs/heads/pr-5", "main~1")
				s.takes("y\n", "ok      push     pr-5, signed\n")
			},
		},
		{
			name: "a repo that was renamed stops it before the change is shown",
			run: func(s *scene) {
				s.others(four)
				s.editor("feat: four lines (GH-5)\n")
				s.forgejo.Rename("owner/climate")
				for _, arguments := range [][]string{{"5", "--dry-run"}, {"5"}} {
					s.lacks(s.changesNothing(1, "y\n", arguments, moved), "+four", "push")
				}
			},
		},
		{
			name: "without a forge, where it can't run, and a number that is also a branch",
			run: func(s *scene) {
				number := []string{"5"}
				s.changesNothing(1, "", number, "error: a number needs pr.others, the forge where others open pull requests\n")
				s.others(four)
				forge := s.config["forge"]
				s.setTable("forge", "")
				s.changesNothing(1, "n\n", number, "Run checks and push to origin/pr-5? [y/N] Aborted.\n")
				s.setTable("forge", forge)
				s.setTable("pr", `others = "https://git.example.org/owner/{repo}"`)
				gittest.ContainsWrapped(s.t, s.changesNothing(1, "", number), "error: invalid value 'https://git.example.org/owner/weather' for pr.others\n"+
					"hint:  "+strings.TrimSuffix(s.github.Address, "owner/weather")+"<account>/{repo}\n")
				s.setTable("pr", fmt.Sprintf("others = %q", strings.TrimSuffix(s.github.Address, "weather")+"{repo}"))
				s.changesNothing(1, "n\n", number, asked+"Aborted.\n")
				p := output.Printer{Out: io.Discard, Err: &strings.Builder{}}
				if code := pr.Run(&p, number); code != 1 || fmt.Sprint(p.Err) != "error: #5 needs a terminal, for the question and the editor\n" {
					s.t.Errorf("without a terminal: exit %d\n%s", code, p.Err)
				}
				s.repo.Git("branch", "5")
				s.changesNothing(1, "", number, "error: 5 is both a branch and a pull request number\n")
				s.t.Setenv(hooks.ProjectVariable, s.repo.Top)
				s.changesNothing(1, "", number, "error: cortex pr 5 runs on your machine, not in a session\n")
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(newScene(t)) })
	}
}
