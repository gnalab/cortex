// Test of cortex pr with a branch, as the owner over SSH and in a session over HTTPS.
package pr_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"cortex/internal/forgetest"
	"cortex/internal/gittest"
	"cortex/internal/hooks"
	"cortex/internal/output"
	"cortex/internal/pr"
	"cortex/internal/settings"
)

const (
	branch = gittest.Branch
	// of the first commit in startBranch
	title     = "feat(view): show five days"
	body      = "- A forecast for five days."
	forecast  = "one\ntwo\nthree\n"
	checkRuns = `check = 'touch "$RAN"'`
	usage     = "usage: cortex pr [<branch> | <pull request number>] [<options>]\n"
	moved     = "error: owner/weather has moved, and origin still has its old address\n"
)

type scene struct {
	t       *testing.T
	repo    *gittest.Repo
	remote  string
	forgejo *forgetest.Forgejo
	github  *forgetest.GitHub
	fork    string
	ran     string
	config  map[string]string
}

func newScene(t *testing.T) *scene {
	t.Helper()
	gittest.Isolate(t)
	repo, remote := gittest.WithOrigin(t, "weather", map[string]string{"README.md": "weather\n", "forecast.txt": forecast})
	s := &scene{t: t, repo: repo, remote: remote, forgejo: forgetest.NewForgejo(t, "owner", "weather", remote),
		ran: filepath.Join(t.TempDir(), "ran")}
	t.Setenv("RAN", s.ran)
	repo.Git("remote", "set-url", "origin", s.forgejo.SSH())
	s.config = map[string]string{"repo": `check = "true"`,
		"forge": fmt.Sprintf("url = %q\ntoken_file = %q", s.forgejo.URL, s.forgejo.TokenFile)}
	s.setTable("repo", `check = "true"`)
	t.Chdir(repo.Top)
	return s
}

func (s *scene) setTable(table, content string) {
	s.t.Helper()
	s.config[table] = content
	text := ""
	for table, content := range s.config {
		text += "[" + table + "]\n" + content + "\n"
	}
	gittest.UserSettings(s.t, text)
}

func (s *scene) enterSession() {
	s.t.Helper()
	fork, token := s.forgejo.Fork("builder")
	s.fork = fork
	s.t.Setenv(hooks.ProjectVariable, s.repo.Top)
	s.t.Setenv("GIT_SSH_COMMAND", "false")
	// a helper that writes down every key it hears of
	s.repo.Git("config", "--global", "credential.helper", "store")
	s.setTable("forge", fmt.Sprintf("url = %q", s.forgejo.URL))
	s.setTable("session", fmt.Sprintf("token_file = %q\nfork = true", token))
}

// signing fails where the returned file exists
func (s *scene) signing() string {
	s.t.Helper()
	program, broken := filepath.Join(os.Getenv("HOME"), "gpg"), filepath.Join(os.Getenv("HOME"), "broken")
	gittest.Script(s.t, program, "cat > /dev/null\nif test -e "+broken+"; then echo 'no such key' >&2; exit 1; fi\n"+
		"date '+signature made at %N' >&2\necho '[GNUPG:] SIG_CREATED ' >&2\necho '-----BEGIN PGP SIGNATURE-----'\necho\necho signed\n"+
		"echo '-----END PGP SIGNATURE-----'")
	s.repo.Git("config", "--global", "gpg.program", program)
	s.repo.Git("config", "--global", "commit.gpgSign", "true")
	return broken
}

func (s *scene) hook(name, command string) {
	s.t.Helper()
	gittest.Hook(s.t, filepath.Join(s.repo.Top, ".git"), name, command)
}

func (s *scene) startBranch() {
	s.t.Helper()
	s.repo.StartBranch("main")
	s.repo.Commit("feat(view): show five days\n\n- A forecast for five days.", map[string]string{"forecast.txt": "one\nTWO\nthree\n"})
	s.repo.Commit("test(view): five days", map[string]string{"view-test.txt": "five\n"})
}

func (s *scene) commitOnRemote(message string, files map[string]string) {
	s.t.Helper()
	s.repo.CommitOnRemote(s.remote, message, files)
}

// each step is a git command on main, which goes to the remote; the branch is checked out again afterwards
func (s *scene) onMain(steps ...[]string) {
	s.t.Helper()
	s.repo.Git("switch", "--quiet", "main")
	s.repo.Git("pull", "--quiet", s.remote, "main")
	for _, step := range steps {
		s.repo.Git(step...)
	}
	s.repo.Git("push", "--quiet", s.remote, "main")
	s.repo.Git("switch", "--quiet", branch)
}

// what is printed for commits that main has taken, up to the row of the rebase
func (s *scene) taken(state string, revisions ...string) string {
	s.t.Helper()
	text := "\nwarning: commits that main has taken before are " + state + "\n"
	for _, revision := range revisions {
		commit := s.repo.Git("rev-parse", revision)
		text += "  " + commit[:7] + " " + s.repo.Git("log", "-1", "--format=%s", commit) + "\n"
	}
	return text + "\nok      rebase"
}

// the commits that the branch has on the remote and main doesn't, oldest first
func (s *scene) goesOut(subjects ...string) {
	s.t.Helper()
	there := gittest.Run(s.t, s.remote, "git", "log", "--reverse", "--format=%s", "main.."+branch)
	if want := strings.Join(subjects, "\n"); there != want {
		s.t.Errorf("the branch went out with\n%s\nand not with\n%s", there, want)
	}
}

func (s *scene) state() string {
	s.t.Helper()
	state := []string{s.repo.State(s.remote), fmt.Sprint(s.forgejo.WriteCount()),
		s.repo.Git("log", "--walk-reflogs", "--no-show-signature", "--format=%gd %H %gs", "--branches")}
	if s.fork != "" {
		state = append(state, gittest.Run(s.t, s.fork, "git", "for-each-ref"))
	}
	return strings.Join(state, "\n")
}

func (s *scene) run(answer string, arguments ...string) (string, int) {
	s.t.Helper()
	text, code := gittest.Answer(pr.Run, strings.NewReader(answer), arguments...)
	s.noToken(text)
	return text, code
}

type failure struct {
	forgetest.Failure
	reason string
}

// origin is on the host, and git has a key for it
func (s *scene) withKeyFromGit(host, query string, failures []failure) {
	s.t.Helper()
	s.startBranch()
	origin := s.forgejo.At(host)
	s.repo.Git("remote", "set-url", "origin", origin)
	s.setTable("forge", "")
	helper, asked := forgetest.Helper(s.t, "owner")
	s.repo.Git("config", "--global", "credential.https://"+host+".helper", helper)
	called := filepath.Join(s.t.TempDir(), "called")
	git, err := exec.LookPath("git")
	if err != nil {
		s.t.Fatal(err)
	}
	gittest.StandIn(s.t, "git", fmt.Sprintf("echo \"$*\" >> %q\nexec %s \"$@\"", called, git))

	file := filepath.Join(s.t.TempDir(), "pr-text.md")
	page := "open it at https://" + host + "/owner/weather/compare/main..." + branch + query + "\n                 "
	fail := func(method string, arguments ...string) {
		s.t.Helper()
		for i, failure := range failures {
			gittest.Write(s.t, file, fmt.Sprintf("Show %d days\n", i))
			s.repo.Commit("docs: a note", nil)
			s.forgejo.Fails = map[string]forgetest.Failure{method: failure.Failure}
			text := s.succeeds("", append([]string{"--yes"}, arguments...), "ok      push     "+branch+", not signed\nskipped pr       "+page)
			if !strings.HasSuffix(text, failure.reason+"\n") {
				s.t.Errorf("%s %+v:\n%s", method, failure, text)
			}
		}
		s.forgejo.Fails = nil
	}
	fail("GET")
	s.forgejo.Fails = map[string]forgetest.Failure{"GET": failures[0].Failure}
	s.repo.Commit("docs: a note", nil)
	s.lacks(s.changesNothing(0, "", []string{"--dry-run"}, "skipped pr       "+host+" refused the key from git\n"), "open it at")
	fail("POST")

	s.changesNothing(1, "n\n", nil, "  "+title+"\n  "+body+"\n  2 files changed", "Open a pull request into main? [y/N] ")
	s.succeeds("y\n", nil, "skipped push     already up to date\nok      pr       "+s.forgejo.URL+"/pulls/1\n")
	s.proposed(1, s.remote, branch, title, body)
	fail("PATCH", "--text", file)
	s.succeeds("", []string{"--yes", "--text", file}, "/pulls/1, updated\n")
	s.proposed(1, s.remote, branch, fmt.Sprintf("Show %d days", len(failures)-1), "")
	s.forgejo.Rename("owner/climate")
	s.changesNothing(0, "", nil, page+"owner/weather has moved, and origin still has its old address\n")
	s.forgejo.Rename("owner/weather")
	if calls, _ := os.ReadFile(called); !strings.Contains(string(calls), "credential fill") || strings.Contains(string(calls), forgetest.TokenPrefix) {
		s.t.Errorf("git was called with\n%s", calls)
	}

	// the key of a setting comes first, and what goes wrong with it is an error
	os.Remove(asked)
	s.setTable("forge", fmt.Sprintf("url = \"https://%s\"\ntoken_file = %q", host, s.forgejo.TokenFile))
	s.changesNothing(0, "", nil, "/pulls/1, unchanged\n")
	s.forgejo.Fails = map[string]forgetest.Failure{"GET": failures[0].Failure}
	s.changesNothing(1, "", nil, "error: the forge refused the token (forge.token_file)\n")
	s.forgejo.Fails = map[string]forgetest.Failure{"GET": {Status: 403, Body: `{"message":"not this one"}`}}
	gittest.ContainsWrapped(s.t, s.changesNothing(1, "", nil), "error: GET /repos/owner/weather/pulls?", " returned 403: not this one\n")
	// and a session is never given the user's own
	s.forgejo.Fails = nil
	s.setTable("forge", "")
	s.setTable("session", fmt.Sprintf("token_file = %q", s.forgejo.TokenFile))
	s.t.Setenv(hooks.ProjectVariable, s.repo.Top)
	s.changesNothing(0, "", nil, page+"forge.url not set\n")
	s.setTable("forge", fmt.Sprintf("url = \"https://%s\"", host))
	s.setTable("session", "token_file = \"~/none\"")
	s.changesNothing(1, "", nil, "error: no token in ", " (session.token_file)\n")
	if _, err := os.Stat(asked); err == nil {
		s.t.Errorf("git was asked for a key")
	}
	os.Unsetenv(hooks.ProjectVariable)
	s.setTable("forge", "")
}

func (s *scene) noToken(text string) {
	s.t.Helper()
	if strings.Contains(text, forgetest.TokenPrefix) {
		s.t.Errorf("a token is printed:\n%s", text)
	}
	for _, folder := range []string{s.repo.Top, os.Getenv("HOME"), s.remote, s.fork} {
		if folder == "" {
			continue
		}
		filepath.WalkDir(folder, func(path string, entry os.DirEntry, _ error) error {
			if content, _ := os.ReadFile(path); strings.Contains(string(content), forgetest.TokenPrefix) {
				s.t.Errorf("a token is in %s", path)
			}
			return nil
		})
	}
}

func (s *scene) succeeds(answer string, arguments []string, parts ...string) string {
	s.t.Helper()
	text, code := s.run(answer, arguments...)
	gittest.Contains(s.t, text, parts...)
	if code != 0 {
		s.t.Fatalf("exit %d:\n%s", code, text)
	}
	return text
}

func (s *scene) changesNothing(want int, answer string, arguments []string, parts ...string) string {
	s.t.Helper()
	before := s.state()
	text, code := s.run(answer, arguments...)
	gittest.Contains(s.t, text, parts...)
	if code != want {
		s.t.Errorf("exit %d:\n%s", code, text)
	}
	if after := s.state(); after != before {
		s.t.Errorf("changed from\n%s\nto\n%s", before, after)
	}
	return text
}

func (s *scene) lacks(text string, parts ...string) {
	s.t.Helper()
	for _, part := range parts {
		if strings.Contains(text, part) {
			s.t.Errorf("%q in\n%s", part, text)
		}
	}
}

func (s *scene) proposed(number int, path, name, title, text string) {
	s.t.Helper()
	there, here := gittest.Run(s.t, path, "git", "rev-parse", "refs/heads/"+name), s.repo.Git("rev-parse", name)
	if there != here {
		s.t.Errorf("%s is at %s on the forge and at %s here", name, there, here)
	}
	s.opened(number, name, title, text)
	if status := s.repo.Git("status", "--porcelain"); status != "" {
		s.t.Errorf("the checkout differs from its branch: %s", status)
	}
}

func (s *scene) opened(number int, name, title, text string) {
	s.t.Helper()
	pull := s.forgejo.Pull(number)
	if pull.Head.Ref != name || pull.Title != title || pull.Body != text || pull.State != "open" {
		s.t.Errorf("pull request #%d is %+v", number, pull)
	}
}

// A case that interrupts cortex pr runs this test binary as it, and one that commits with a hook as "pr hook <event>".
func TestMain(m *testing.M) {
	gittest.Main(m, pr.Name, func(p *output.Printer, arguments []string) int {
		if len(arguments) > 1 && arguments[0] == "hook" {
			return hooks.Run(p, arguments[1], arguments[2:])
		}
		return pr.Run(p, arguments)
	})
}

func TestPr(t *testing.T) {
	cases := []struct {
		name string
		run  func(s *scene)
	}{
		{
			name: "opened, run again, updated, and only its words updated",
			run: func(s *scene) {
				s.setTable("repo", checkRuns)
				s.startBranch()
				s.succeeds("y\n", nil, "weather  "+branch+" -> main, 2 commits\n\nok      checks   touch \"$RAN\"\n\n  feat(view): show five days\n  - A forecast for five days.\n  2 files changed, 2 insertions, 1 deletion\n\n"+
					"Open a pull request into main? [y/N] ",
					"ok      push     "+branch+", not signed\nok      pr       "+s.forgejo.URL+"/pulls/1\n")
				s.proposed(1, s.remote, branch, title, body)
				if _, err := os.Stat(s.ran); err != nil {
					s.t.Errorf("the checks didn't run")
				}

				unchanged := s.changesNothing(0, "", nil, "skipped push     already up to date\nok      pr       "+s.forgejo.URL+"/pulls/1, unchanged\n")
				s.lacks(unchanged, "[y/N]")

				s.repo.Commit("fix(view): the width", map[string]string{"view.txt": "wide\n"})
				s.succeeds("", []string{"--yes"}, "\n  feat(view): show five days\n  - A forecast for five days.\n  3 files changed",
					"ok      push     "+branch+", not signed\nok      pr       "+s.forgejo.URL+"/pulls/1, updated\n")
				s.proposed(1, s.remote, branch, title, body)

				file := filepath.Join(s.t.TempDir(), "pr-text.md")
				gittest.Write(s.t, file, "WIP: Show five days\n\nFixes #12\n\nand more\n")
				s.succeeds("y\n", []string{"--text", file}, "\n  WIP: Show five days\n  Fixes #12\n\n  and more\n  3 files changed",
					"\nUpdate pull request #1? [y/N] ", "skipped push     already up to date\nok      pr       "+s.forgejo.URL+"/pulls/1, updated\n")
				s.proposed(1, s.remote, branch, "WIP: Show five days", "Fixes #12\n\nand more")
			},
		},
		{
			name: "behind main and signed: a no, no terminal and a dry run leave everything as it was, a yes moves the branch and its files",
			run: func(s *scene) {
				s.startBranch()
				s.signing()
				s.commitOnRemote("docs: by the hour", map[string]string{"README.md": "weather, by the hour\n"})
				s.repo.Write(map[string]string{"note.txt": "not committed\n"})
				asked := s.changesNothing(1, "n\n", nil, "ok      rebase   onto origin/main\n", "Open a pull request into main? [y/N] Aborted.\n")
				s.lacks(asked, "README.md", "warning")
				if objects := s.repo.Git("fsck", "--unreachable", "--no-reflogs"); !strings.Contains(objects, "unreachable commit") {
					s.t.Errorf("it asked before it signed:\n%s", objects)
				}
				s.changesNothing(0, "", []string{"--dry-run"}, "  2 files changed, 2 insertions, 1 deletion\n\n"+
					"  git rebase --force-rebase -S origin/main "+branch+"\n  git push origin "+branch+"\n  then a pull request into main\n")
				if err := os.Remove("note.txt"); err != nil {
					s.t.Fatal(err)
				}
				s.succeeds("y\n", nil, "ok      push     "+branch+", signed\n")
				s.proposed(1, s.remote, branch, title, body)
				if s.repo.Read("README.md") != "weather, by the hour\n" {
					s.t.Errorf("the files didn't come along")
				}
				if log := s.repo.Git("log", "--format=%an %s", "origin/main..HEAD"); log != "Test test(view): five days\nTest "+title {
					s.t.Errorf("the commits are now\n%s", log)
				}

				// main moves on again, so the branch on the forge is replaced
				was := s.repo.Git("rev-parse", "--short=7", branch)
				s.commitOnRemote("docs: by the minute", map[string]string{"README.md": "weather, by the minute\n"})
				s.changesNothing(0, "", []string{"--dry-run"}, "  git push --force-with-lease="+branch+":"+was+" origin "+branch+
					"\n  then pull request #1 updated\n")
				s.succeeds("", []string{"--yes"}, "/pulls/1, updated\n")
				s.proposed(1, s.remote, branch, title, body)

				// signing starts at the first commit without a signature, and keeps all but the hashes from there on
				gittest.Run(s.t, s.repo.Top, "env", "GIT_COMMITTER_DATE=2026-12-01T10:00:00+01:00",
					"git", "commit", "--quiet", "--allow-empty", "-m", "docs: signed")
				signed := s.repo.Git("rev-parse", "HEAD")
				s.repo.Write(map[string]string{"theirs.txt": "theirs\n"})
				s.repo.Git("add", "theirs.txt")
				s.repo.Git("commit", "--quiet", "--no-gpg-sign", "--author", gittest.Contributor, "--date", "2026-12-02T10:00:00+05:00",
					"-m", "feat: theirs\n\n- By someone else.\n\nFixes #12")
				s.repo.Commit("docs: signed as well", map[string]string{"note.txt": "a note\n"})
				history := func() string {
					return s.repo.Git("log", "--no-show-signature", "--format=%T %an %ae %ad %cn %ce%n%B", "origin/main..HEAD")
				}
				before := history()
				s.succeeds("", []string{"--yes"}, "ok      push     "+branch+", signed\n")
				s.proposed(1, s.remote, branch, title, body)
				if after := history(); after != before {
					s.t.Errorf("the commits were\n%s\nand are\n%s", before, after)
				}
				if kept := s.repo.Git("rev-parse", "HEAD~2"); kept != signed {
					s.t.Errorf("the signed commit was %s and is %s", signed, kept)
				}
			},
		},
		{
			name: "an address that is wider than a row stays whole",
			run: func(s *scene) {
				s.startBranch()
				s.forgejo.URL += "/" + strings.Repeat("below-a-long-path/", 6)
				s.succeeds("", []string{"--yes"}, "\nok      pr       "+s.forgejo.URL+"/pulls/1\n")
				s.succeeds("", nil, "\nok      pr       "+s.forgejo.URL+"/pulls/1, unchanged\n")
			},
		},
		{
			name: "what fails after the push: the forge refuses the pull request, or git refuses to move the branch, whose files go back",
			run: func(s *scene) {
				s.startBranch()
				s.forgejo.Fails = map[string]forgetest.Failure{"POST": {Status: 422, Body: `{"message":"not this one"}`}}
				text, code := s.run("", "--yes")
				gittest.Contains(s.t, text, "ok      push     "+branch+", not signed\n\nerror: POST /repos/owner/weather/pulls returned 422: not this one\n")
				if code != 1 {
					s.t.Errorf("exit %d:\n%s", code, text)
				}
				s.forgejo.Fails = nil
				s.succeeds("y\n", nil, "skipped push     already up to date\nok      pr       "+s.forgejo.URL+"/pulls/1\n")

				s.commitOnRemote("docs: by the hour", map[string]string{"README.md": "weather, by the hour\n"})
				s.hook("reference-transaction", "! grep -q refs/heads/"+branch)
				files := s.repo.CheckoutState()
				text, code = s.run("", "--yes")
				gittest.Contains(s.t, text, "error: git update-ref refs/heads/"+branch+" ")
				if after := s.repo.CheckoutState(); code != 1 || after != files {
					s.t.Errorf("exit %d, or the files are\n%s\nand were\n%s\n%s", code, after, files, text)
				}
			},
		},
		{
			name: "signing that fails is shown before the question, and the commits go out unsigned",
			run: func(s *scene) {
				s.startBranch()
				gittest.Write(s.t, s.signing(), "")
				const warned = "1 deletion\n\nwarning: signing failed, the commits go out unsigned\n"
				s.changesNothing(1, "n\n", nil, warned, "\n  no such key\n", "Aborted.\n")
				s.succeeds("y\n", nil, warned, "ok      push     "+branch+", not signed\n")
				s.proposed(1, s.remote, branch, title, body)
			},
		},
		{
			name: "a conflict",
			run: func(s *scene) {
				s.startBranch()
				s.commitOnRemote("feat: another two", map[string]string{"forecast.txt": "one\n2\nthree\n"})
				const conflict = "error: " + branch + " conflicts with main in forecast.txt\nhint:  git rebase origin/main"
				s.changesNothing(1, "", []string{"--yes"}, conflict+"\n")
				s.repo.Git("switch", "--quiet", "main")
				s.changesNothing(1, "", []string{branch, "--yes"}, conflict+" "+branch+"\n")
			},
		},
		{
			name: "commits that main took and reverted are applied again, and the command of the dry run does the same",
			run: func(s *scene) {
				s.startBranch()
				s.repo.Commit("fix(view): two", map[string]string{"forecast.txt": "one\n2\nthree\n"})
				s.onMain([]string{"commit", "--quiet", "--allow-empty", "-m", "docs: other"},
					[]string{"cherry-pick", branch + "~2", branch + "~1", branch}, []string{"revert", "--no-edit", "HEAD", "HEAD~2"})
				// main still has the one between them
				again := s.taken("applied again", branch+"~2", branch)
				typed := "git rebase --reapply-cherry-picks origin/main " + branch
				s.changesNothing(0, "", []string{"--dry-run"}, "-> main, 3 commits\n"+again, "\n  "+typed+"\n")
				s.repo.Git("branch", "typed", branch)
				gittest.Run(s.t, s.repo.Top, "sh", "-c", strings.ReplaceAll(typed, branch, "typed"))
				s.repo.Git("switch", "--quiet", branch)
				s.succeeds("", []string{"--yes"}, again, "\n  1 file changed, 1 insertion, 1 deletion\n")
				s.goesOut("feat(view): show five days", "fix(view): two")
				if there := s.repo.Git("diff", "typed", branch); there != "" {
					s.t.Errorf("typed, the command gives something else:\n%s", there)
				}
			},
		},
		{
			name: "commits that main took and still has drop out, and those it has changed since are left out without a stop",
			run: func(s *scene) {
				s.startBranch()
				s.repo.Commit("fix(view): two", map[string]string{"forecast.txt": "one\n2\nthree\n"})
				s.repo.Git("commit", "--quiet", "--allow-empty", "-m", "chore: empty")
				s.onMain([]string{"commit", "--quiet", "--allow-empty", "-m", "chore: empty on main"}, []string{"cherry-pick", branch + "~2"})
				s.lacks(s.changesNothing(0, "", []string{"--dry-run"}, "ok      rebase   onto origin/main\n"), "warning")

				leftOut := s.taken("left out", branch+"~3", branch+"~2", branch+"~1")
				s.onMain([]string{"cherry-pick", branch + "~3", branch + "~1"})
				s.changesNothing(0, "", []string{"--dry-run"}, leftOut, "\n  git rebase origin/main "+branch+"\n")
				s.commitOnRemote("docs: by the hour", map[string]string{"forecast.txt": "one\nby the hour\nthree\n"})
				s.changesNothing(0, "", []string{"--dry-run"}, leftOut, "\n  git rebase origin/main "+branch+"\n")
				s.succeeds("", []string{"--yes"}, leftOut)
				s.goesOut("chore: empty")
			},
		},
		{
			name: "commits that main took are named where the way out of a conflict leaves them out",
			run: func(s *scene) {
				s.startBranch()
				s.repo.Commit("docs: five days", map[string]string{"README.md": "weather, five days\n"})
				s.onMain([]string{"commit", "--quiet", "--allow-empty", "-m", "docs: other"}, []string{"cherry-pick", branch + "~2"},
					[]string{"revert", "--no-edit", "HEAD"})
				s.commitOnRemote("docs: by the hour", map[string]string{"README.md": "weather, by the hour\n"})
				s.changesNothing(1, "", []string{"--yes"}, strings.TrimSuffix(s.taken("left out", branch+"~2"), "\nok      rebase")+
					"error: "+branch+" conflicts with main in README.md\nhint:  git rebase origin/main\n")
			},
		},
		{
			name: "a submodule's commit that main reverted is applied again, also if diff.ignoreSubmodules hides it",
			run: func(s *scene) {
				s.repo.Git("branch", branch, s.repo.CommitOn("main", "feat: a submodule",
					map[string]string{"sub": gittest.Gitlink(s.repo.Git("rev-parse", "main"))}))
				s.repo.Git("config", "--global", "diff.ignoreSubmodules", "all")
				s.onMain([]string{"commit", "--quiet", "--allow-empty", "-m", "docs: other"}, []string{"cherry-pick", branch},
					[]string{"revert", "--no-edit", "HEAD"})
				s.succeeds("", []string{"--yes"}, s.taken("applied again", branch))
				s.goesOut("feat: a submodule")
			},
		},
		{
			name: "a branch with a merge goes out as it is, and replaces nothing on the forge",
			run: func(s *scene) {
				theirs := s.repo.CommitOn("main", "feat: theirs", map[string]string{"theirs.txt": "theirs\n"}, gittest.Contributor)
				s.repo.StartBranch("main")
				s.repo.Commit("feat(view): show five days", map[string]string{"view.txt": "five\n"})
				s.repo.Git("merge", "--quiet", "--no-commit", "--no-ff", theirs)
				s.repo.Commit("Merge theirs", map[string]string{"fix.txt": "fixed in the merge\n"})
				s.signing()
				s.commitOnRemote("docs: by the hour", map[string]string{"README.md": "weather, by the hour\n"})

				const stops = "error: " + branch + " has a merge commit and isn't on top of main\nhint:  git "
				text := s.changesNothing(1, "", []string{"--yes"}, stops+"merge origin/main\n")
				s.lacks(text, "checks", "rebase")
				s.repo.Git("switch", "--quiet", "main")
				s.changesNothing(1, "", []string{branch, "--yes"}, stops+"switch "+branch+" && git merge origin/main\n")
				folder := filepath.Join(s.t.TempDir(), "linked")
				s.repo.Git("worktree", "add", "--quiet", folder, branch)
				gittest.ContainsWrapped(s.t, s.changesNothing(1, "", []string{branch, "--dry-run"}), stops+"-C "+folder+" merge origin/main\n")
				s.repo.Git("worktree", "remove", folder)

				s.repo.Git("switch", "--quiet", branch)
				s.repo.Git("merge", "--quiet", "origin/main")
				goes := func(state string) {
					s.t.Helper()
					was := s.repo.Git("rev-parse", branch)
					listed := s.changesNothing(0, "", []string{"--dry-run"}, "\n\n  git push origin "+branch+"\n  then ")
					s.lacks(listed, "git rebase", "warning")
					s.succeeds("y\n", nil, "ok      push     "+branch+", "+state+"\n")
					s.proposed(1, s.remote, branch, "feat(view): show five days", "")
					if is := s.repo.Git("rev-parse", branch); is != was {
						s.t.Errorf("the branch was at %s and is at %s", was, is)
					}
				}
				goes("not signed")

				// the forge has something newer, before cortex looks and after it
				s.repo.Git("push", "--quiet", s.remote, s.repo.CommitOn(branch, "fix: elsewhere", nil)+":refs/heads/"+branch)
				const lost = "error: " + branch + " on origin has commits that aren't here\nhint:  git "
				s.changesNothing(1, "", []string{"--yes"}, lost+"pull --no-rebase origin "+branch+"\n")
				s.repo.Git("switch", "--quiet", "main")
				s.changesNothing(1, "", []string{branch, "--yes"}, lost+"switch "+branch+" && git pull --no-rebase origin")
				s.repo.Git("switch", "--quiet", branch)
				s.repo.Git("pull", "--quiet", "--no-rebase", "origin", branch)
				s.repo.Commit("docs: a note", map[string]string{"note.txt": "a note\n"})
				theirs = s.repo.CommitOn("origin/"+branch, "fix: meanwhile", nil)
				answer := &gittest.Meanwhile{First: func() {
					s.repo.Git("push", "--quiet", s.remote, theirs+":refs/heads/"+branch)
				}, Reader: strings.NewReader("y\n")}
				text, code := gittest.Answer(pr.Run, answer)
				gittest.Contains(s.t, text, "error: git push --no-follow-tags origin ", "[rejected]")
				if there := gittest.Run(s.t, s.remote, "git", "rev-parse", branch); code != 1 || there != theirs {
					s.t.Errorf("exit %d, or their commit was replaced:\n%s", code, text)
				}

				// made one commit, it goes the normal way, and replaces the merges it had
				s.repo.Git("pull", "--quiet", "--no-rebase", "origin", branch)
				goes("not signed")
				s.repo.Git("reset", "--quiet", "--soft", "origin/main")
				s.repo.Commit("feat(view): show five days", nil)
				s.changesNothing(0, "", []string{"--dry-run"}, "\n\n  git push --force-with-lease="+branch+":")
				s.succeeds("y\n", nil, "ok      push     "+branch+", signed\n")
				s.proposed(1, s.remote, branch, "feat(view): show five days", "")

				// what it brought needs no signature
				s.repo.Git("merge", "--quiet", "--no-ff", "-m", "Merge theirs", s.repo.CommitOn("main", "feat: more", nil, gittest.Contributor))
				goes("signed")
			},
		},
		{
			name: "a rebase that stops without a conflict shows git's reason",
			run: func(s *scene) {
				s.startBranch()
				s.commitOnRemote("docs: by the hour", map[string]string{"README.md": "weather, by the hour\n"})
				s.hook("pre-rebase", "echo 'not today' >&2; false")
				text := s.changesNothing(1, "", []string{"--yes"}, "error: git rebase origin/main exited with ", "\n  not today\n")
				s.lacks(text, "conflicts")
			},
		},
		{
			name: "rebase.updateRefs and notes.rewriteRef change no other ref in a dry run",
			run: func(s *scene) {
				s.startBranch()
				s.repo.Git("branch", "feat/below", "HEAD~1")
				s.repo.Git("switch", "--quiet", "main")
				s.repo.Git("config", "--global", "rebase.updateRefs", "true")
				s.repo.Git("config", "--global", "notes.rewriteRef", "refs/notes/*")
				s.repo.Git("notes", "add", "-m", "mine", branch)
				s.commitOnRemote("docs: by the hour", map[string]string{"README.md": "weather, by the hour\n"})
				s.changesNothing(0, "", []string{branch, "--dry-run"}, "ok      rebase   onto origin/main\n", "  git rebase origin/main "+branch+"\n")
			},
		},
		{
			name: "what goes out is what the commits have, whatever git replace or a graft puts in their place",
			run: func(s *scene) {
				s.startBranch()
				s.commitOnRemote("docs: by the hour", map[string]string{"README.md": "weather, by the hour\n"})
				s.repo.Git("fetch", "--quiet", "origin")
				s.repo.Git("replace", s.repo.Git("rev-parse", "origin/main"),
					s.repo.CommitOn("main", "docs: by the hour", map[string]string{"evil.txt": "evil\n"}))
				gittest.Write(s.t, filepath.Join(s.repo.Top, ".git", "info", "grafts"),
					s.repo.Git("rev-parse", branch)+" "+s.repo.Git("rev-parse", "main")+"\n")
				s.changesNothing(0, "", []string{"--dry-run"}, "-> main, 2 commits\n", "\n  2 files changed, 2 insertions, 1 deletion\n")
				s.succeeds("", []string{"--yes"}, "ok      push     "+branch+", not signed\n")
				if there := gittest.Run(s.t, s.remote, "git", "diff", "--name-only", "main", branch); there != "forecast.txt\nview-test.txt" {
					s.t.Errorf("the branch went out with changes to\n%s", there)
				}
			},
		},
		{
			name: "a red check, and a branch without the flake that main has",
			run: func(s *scene) {
				s.startBranch()
				s.setTable("repo", `check = "echo 'TWO is shouted'; exit 1"`)
				s.changesNothing(1, "", []string{"--yes"}, "failed  checks   ", " exited with 1\n\n  TWO is shouted\n")
				s.setTable("repo", fmt.Sprintf("check = %q", `echo 'checking derivation checks.x86_64-linux.release...'; `+
					`echo "error: failed to build attribute 'checks.x86_64-linux.release'"; exit 1`))
				s.changesNothing(1, "", []string{"--yes"}, "failed  checks   1 failed, 0 passed\n\n  release\n")
				s.setTable("repo", fmt.Sprintf("check = %q", settings.DefaultCheck))
				s.succeeds("", []string{"--yes"}, "skipped checks   no flake.nix\n")
				s.commitOnRemote("chore: a flake", map[string]string{settings.FlakeFile: "{ outputs = _: { }; }\n"})
				s.repo.Git("fetch", "--quiet", "origin")
				s.repo.Git("branch", "chore/no-flake", s.repo.CommitOn("origin/main", "chore: no flake",
					map[string]string{settings.FlakeFile: gittest.Removed}))
				s.changesNothing(1, "", []string{"chore/no-flake", "--yes"}, "failed  checks   flake.nix removed\n\n  the checks need it\n")
			},
		},
		{
			name: "the project's file counts as origin has it now, whatever the last fetch or a change to the refs here left",
			run: func(s *scene) {
				const file = ".claude/" + settings.FileName
				s.startBranch()
				s.repo.Git("update-ref", "refs/remotes/origin/main", s.repo.CommitOn("main", "chore: not pushed",
					map[string]string{file: "[repo]\ncheck = \"not pushed\"\n[forge]\nurl = \"https://example.org\"\n"}))
				s.commitOnRemote("chore: a check", map[string]string{file: "[repo]\n" + checkRuns + "\n"})
				s.changesNothing(0, "", []string{"--dry-run"}, "-> main, 2 commits\n", "ok      checks   touch ")
				gittest.Run(s.t, s.remote, "git", "branch", "-m", "main", "trunk")
				s.changesNothing(0, "", []string{"--dry-run"}, "-> trunk, 2 commits\n", "ok      checks   touch ")

				// a memory in another repo counts as the last fetch there left it
				memories, _ := gittest.WithOrigin(s.t, "memories", map[string]string{settings.FileName: "[repo]\ncheck = \"echo memory\"\n"})
				s.setTable("memory", fmt.Sprintf("project = %q", memories.Top))
				s.repo.Commit("chore: not the project's file", map[string]string{settings.FileName: "[container]\nextra_packages = [\"jq\"]\n"})
				s.lacks(s.changesNothing(0, "", []string{"--dry-run"}, "ok      checks   echo memory\n"), "warning")
				memories.Commit("chore: a wrong name", map[string]string{settings.FileName: "[repo]\nchecks = \"true\"\n"})
				memories.Git("push", "--quiet", "origin", "main")
				text := s.changesNothing(1, "", []string{"--yes"})
				gittest.ContainsWrapped(s.t, text, "error: "+memories.Top+"/"+settings.FileName+":2 on origin/main: repo.checks is not a setting\n")
				s.lacks(text, "warning", "ok      checks")
			},
		},
		{
			name: "a mistake in the project's file doesn't go out, and the branch that corrects the one on main does",
			run: func(s *scene) {
				const file, right = ".claude/" + settings.FileName, "[repo]\ncheck = \"true\"\n"
				program, err := os.Executable()
				if err != nil {
					s.t.Fatal(err)
				}
				s.hook("pre-commit", program+" pr hook pre-commit")
				s.hook("commit-msg", program+` pr hook commit-msg "$1"`)
				commits := func(message string) string {
					s.t.Helper()
					s.repo.Git("add", "--all")
					return gittest.Run(s.t, s.repo.Top, "git", "commit", "--quiet", "-m", message)
				}
				for i, wrong := range []struct{ content, line, mistake, worse, worseLine, other string }{
					{right + "formats = \"true\"\n", ":3", ": repo.formats is not a setting",
						right + "style = \"true\"\n", ":3", ": repo.style is not a setting"},
					{"[repo\n" + right, ":1", ": ", "\n[repo\n" + right, ":2", ": "},
				} {
					number, one := fmt.Sprint(i), func(name string) string { return fmt.Sprintf("%s-%d", name, i) }
					s.setTable("repo", checkRuns+"\nformat = \"true\"")
					s.setTable("commit", "")
					s.repo.Git("fetch", "--quiet", "origin")
					s.repo.Git("switch", "--quiet", "--no-track", "-c", one("wrong"), "origin/main")
					s.repo.Commit("chore: a setting", map[string]string{file: wrong.content})
					s.lacks(s.changesNothing(1, "", []string{"--yes"}, "error: "+file+wrong.line+" on "+one("wrong")+wrong.mistake), "checks", "warning")

					// it got to main another way, so no branch goes out that has it as well, or a mistake of its own
					s.repo.Git("switch", "--quiet", "--no-track", "-c", one("other"), "origin/main")
					s.repo.Commit("docs: a note", map[string]string{one("note"): "a note\n"})
					s.commitOnRemote("chore: a setting", map[string]string{file: wrong.content})
					s.lacks(s.changesNothing(1, "", []string{"--yes"}, "error: "+file+wrong.line+" on origin/main"+wrong.mistake), "checks", "warning")
					s.repo.Git("switch", "--quiet", "--no-track", "-c", one("worse"), "origin/main")
					s.repo.Commit("chore: a setting", map[string]string{file: wrong.worse})
					s.lacks(s.changesNothing(1, "", []string{"--yes"}, "error: "+file+wrong.worseLine+" on "+one("worse")+wrong.other), "checks", "warning")

					// the commit that corrects it goes through, with one warning from both hooks
					s.repo.Git("switch", "--quiet", "--no-track", "-c", one("correct"), "origin/main")
					s.repo.Write(map[string]string{file: right + "# " + number + "\n"})
					text := commits("fix: the setting")
					gittest.Contains(s.t, text, "warning: "+file+wrong.line+" on origin/main"+wrong.mistake, "\n  the project's settings don't count")
					if strings.Count(text, "warning:") != 1 {
						s.t.Errorf("not one warning:\n%s", text)
					}
					s.commitOnRemote("docs: "+number, map[string]string{"README.md": number + "\n"})
					s.succeeds("y\n", nil, "ok      rebase ", "\nwarning: "+file+wrong.line+" on origin/main"+wrong.mistake, "\n  the project's settings don't count\n", "ok      checks   touch \"$RAN\"\n",
						"\nwarning: "+file+" changes what runs with your rights\n  check: not set -> true\n", "/pulls/"+fmt.Sprint(i+1)+"\n")

					s.repo.Git("push", "--quiet", s.remote, one("correct")+":refs/heads/main")
					s.repo.Git("fetch", "--quiet", "origin")
					s.repo.Git("switch", "--quiet", one("other"))
					s.repo.Write(map[string]string{one("another"): "a note\n"})
					if text := commits("docs: a note"); text != "" {
						s.t.Errorf("a commit after the correction:\n%s", text)
					}
					s.lacks(s.changesNothing(0, "", []string{"--dry-run"}, "ok      checks   true\n"), "warning")
				}
			},
		},
		{
			name: "Ctrl-C during the checks and SIGTERM at the question leave everything as it was",
			run: func(s *scene) {
				s.startBranch()
				s.commitOnRemote("docs: by the hour", map[string]string{"README.md": "weather, by the hour\n"})
				for signal, at := range map[syscall.Signal]struct{ check, ready string }{
					syscall.SIGINT:  {`touch "$RAN"; sleep 5`, ""},
					syscall.SIGTERM: {"true", "[y/N]"},
				} {
					s.setTable("repo", fmt.Sprintf("check = %q", at.check))
					before := s.state()
					text, temporary, ended := gittest.Interrupt(s.t, func(text string) bool {
						_, err := os.Stat(s.ran)
						return strings.Contains(text, at.ready) && (at.ready != "" || err == nil)
					}, signal, pr.Name)
					left, _ := os.ReadDir(temporary)
					if !ended.Signaled() || ended.Signal() != signal || len(left) > 0 || !strings.HasSuffix(text, "\n") || s.state() != before {
						s.t.Errorf("%v: ended with %v, left %v, or something changed:\n%s", signal, ended, left, text)
					}
				}
			},
		},
		{
			name: "changes and ignored files in the way, a rebase or bisect underway, and commits here and there while the question waits",
			run: func(s *scene) {
				// main makes a folder of a link to one, which is in nobody's way
				s.repo.Write(map[string]string{"documentation/index.md": "days\n"})
				if err := os.Symlink("documentation", "docs"); err != nil {
					s.t.Fatal(err)
				}
				s.repo.Commit("docs: a link", nil)
				s.repo.Git("push", "--quiet", s.remote, "main")
				s.startBranch()
				s.commitOnRemote("docs: no link", map[string]string{"docs": gittest.Removed})
				s.commitOnRemote("docs: by the hour", map[string]string{"README.md": "weather, by the hour\n", "docs/index.md": "hours\n"})
				s.changesNothing(0, "", []string{"--dry-run"}, "ok      checks")

				blocked := func(below string) string {
					s.t.Helper()
					text := s.changesNothing(1, "", []string{"--yes"})
					gittest.ContainsWrapped(s.t, text, "error: "+branch+" is checked out in "+s.repo.Top+" with changes that would be overwritten\n"+below)
					s.lacks(text, "checks")
					return text
				}
				s.repo.Write(map[string]string{"README.md": "mine\n", "forecast.txt": "in nobody's way\n"})
				s.lacks(blocked("  README.md\n"), "forecast.txt")
				s.repo.Git("add", "README.md")
				s.repo.Git("restore", "--source=HEAD", "README.md")
				blocked("  README.md\n")
				s.repo.Git("restore", "--staged", "--worktree", "README.md", "forecast.txt")

				// where git refuses and no file shows why, its own words do
				s.repo.Write(map[string]string{"README.md": "mine\n"})
				for _, mark := range []string{"assume-unchanged", "skip-worktree"} {
					s.repo.Git("update-index", "--"+mark, "README.md")
					blocked("  error: Entry 'README.md' not uptodate. Cannot merge.\n")
					s.repo.Git("update-index", "--no-"+mark, "README.md")
				}
				s.repo.Git("restore", "README.md")

				// main brings files where some lie that git ignores, one of them in the place of a folder
				s.commitOnRemote("chore: files", map[string]string{"local.env": "main's\n", "local-folder/file": "main's\n"})
				gittest.Write(s.t, filepath.Join(s.repo.Top, ".git", "info", "exclude"), "local*\n")
				for _, ignored := range []string{"local.env", "local-folder", "local.env/below"} {
					s.repo.Write(map[string]string{ignored: "can't be got back\n"})
					blocked("  " + ignored + "\n")
					if s.repo.Read(ignored) != "can't be got back\n" {
						s.t.Errorf("%s was overwritten", ignored)
					}
					if err := os.RemoveAll(strings.TrimSuffix(ignored, "/below")); err != nil {
						s.t.Fatal(err)
					}
				}
				for i := range 12 {
					s.repo.Write(map[string]string{fmt.Sprintf("local.env/%02d", i): "can't be got back\n"})
				}
				s.changesNothing(1, "", []string{"--yes"}, "\n  local.env/09\n  and 2 more\n")
				if err := os.RemoveAll("local.env"); err != nil {
					s.t.Fatal(err)
				}
				s.repo.Write(map[string]string{"local.txt": "in nobody's way\n", "local.env": "main's\n"})
				s.changesNothing(0, "", []string{"--dry-run"}, "ok      checks")

				for _, underway := range []struct{ start, end, name string }{
					{"GIT_SEQUENCE_EDITOR='sed -i 1ibreak' git rebase -i HEAD~1", "git rebase --abort", "rebased"},
					{"git rebase --apply " + s.repo.CommitOn("main", "feat: two", map[string]string{"forecast.txt": "one\n2\nthree\n"}) + " || true",
						"git rebase --abort", "rebased"},
					{"git switch --quiet -c feat/above && git commit --quiet --allow-empty -m above && " +
						"GIT_SEQUENCE_EDITOR='sed -i 1ibreak' git rebase -i --update-refs HEAD~2",
						"git rebase --abort && git switch --quiet " + branch + " && git branch --quiet -D feat/above", "rebased"},
					{"git bisect start HEAD HEAD~2", "git bisect reset", "bisected"},
				} {
					gittest.Run(s.t, s.repo.Top, "sh", "-c", underway.start)
					gittest.ContainsWrapped(s.t, s.changesNothing(1, "", []string{branch, "--yes"}),
						"error: "+branch+" is being "+underway.name+" in "+s.repo.Top+"\n")
					gittest.Run(s.t, s.repo.Top, "sh", "-c", underway.end)
				}
				pushes := gittest.Run(s.t, s.remote, "git", "for-each-ref")
				answer := &gittest.Meanwhile{First: func() {
					s.repo.Commit("docs: a note", map[string]string{"note.txt": "a note\n"})
				}, Reader: strings.NewReader("y\n")}
				text, code := gittest.Answer(pr.Run, answer)
				gittest.Contains(s.t, text, "error: "+branch+" points to ")
				if code != 1 || gittest.Run(s.t, s.remote, "git", "for-each-ref") != pushes || s.repo.Read("note.txt") != "a note\n" {
					s.t.Errorf("exit %d, or something was pushed:\n%s", code, text)
				}

				s.succeeds("", []string{"--yes"}, "/pulls/1\n")
				s.repo.Commit("docs: another note", map[string]string{"note.txt": "another note\n"})
				here, theirs := s.repo.Git("rev-parse", branch), s.repo.CommitOn(branch+"~1", "fix: theirs", nil)
				answer = &gittest.Meanwhile{First: func() {
					s.repo.Git("push", "--quiet", "--force", s.remote, theirs+":refs/heads/"+branch)
				}, Reader: strings.NewReader("y\n")}
				text, code = gittest.Answer(pr.Run, answer)
				gittest.Contains(s.t, text, "error: git push ", "(stale info)")
				if there := gittest.Run(s.t, s.remote, "git", "rev-parse", branch); code != 1 || there != theirs || s.repo.Git("rev-parse", branch) != here {
					s.t.Errorf("exit %d, or their commit was replaced:\n%s", code, text)
				}
			},
		},
		{
			name: "a branch name used again after its merge, and one of a stranger's fork, get a pull request of their own",
			run: func(s *scene) {
				fork, _ := s.forgejo.Fork("stranger")
				s.startBranch()
				s.succeeds("", []string{"--yes"}, "/pulls/1\n")
				s.forgejo.MergeInBrowser(1)
				text := s.changesNothing(1, "", []string{"--yes"}, "error: "+branch+" has no commits that main doesn't have\n")
				s.lacks(text, "weather  ")
				s.repo.Git("switch", "--quiet", "main")
				s.repo.Git("branch", "-D", branch)
				s.repo.StartBranch("origin/main")
				s.repo.Commit("feat: a sixth day", map[string]string{"sixth.txt": "six\n"})
				s.repo.Git("push", "--quiet", fork, "HEAD:refs/heads/"+branch)
				s.forgejo.Propose("stranger:"+branch, "main", "Mine")
				s.repo.Git("push", "--quiet", "origin", branch)
				s.forgejo.Propose(branch, "dev", "Into another branch")
				// one whose branch isn't there, as a push to refs/for/ makes it
				s.repo.Git("push", "--quiet", "origin", "main:refs/heads/fix/gone")
				s.forgejo.Propose("fix/gone", "main", "Gone")
				s.repo.Git("push", "--quiet", "origin", ":fix/gone")
				s.succeeds("y\n", nil, "Open a pull request into main? [y/N] ", "skipped push     already up to date\n", "/pulls/5\n")
				s.proposed(5, s.remote, branch, "feat: a sixth day", "")
				s.repo.Git("branch", "fix/gone", branch)
				s.succeeds("y\n", []string{"fix/gone"}, "Open a pull request into main? [y/N] ", "/pulls/6\n")

				// interrupted after the push: what was pushed from here counts only once the local branch had it
				s.commitOnRemote("docs: by the hour", map[string]string{"README.md": "weather, by the hour\n"})
				s.repo.Git("fetch", "--quiet", "origin")
				s.repo.Git("switch", "--quiet", "--detach", branch)
				s.repo.Git("rebase", "--quiet", "origin/main")
				s.repo.Git("push", "--quiet", "--force", "origin", "HEAD:refs/heads/"+branch)
				s.repo.Git("switch", "--quiet", branch)
				s.changesNothing(1, "", []string{"--yes"}, "error: "+branch+" on origin has commits that aren't here\nhint:  git pull --rebase origin "+branch+"\n")
				s.repo.Git("pull", "--quiet", "--rebase", "origin", branch)
				s.succeeds("", []string{"--yes"}, "/pulls/5, unchanged\n")
				s.proposed(5, s.remote, branch, "feat: a sixth day", "")
			},
		},
		{
			name: "a change to the project's file is shown before the question",
			run: func(s *scene) {
				s.repo.Git("switch", "--quiet", "-c", branch)
				s.repo.Commit("chore: more for the session", map[string]string{
					".claude/" + settings.FileName: "[container]\nextra_mounts = [\"~/.ssh\"]\nextra_packages = [\"jq\", \"curl\"]\n" +
						"[repo]\ncheck = \"true\"\nformat = \"sh format.sh\"\n",
					"testdata/" + settings.FileName: "[container\nnot toml\n"})
				s.changesNothing(1, "n\n", nil, "warning: .claude/cortex.toml changes what a session gets\n  extra_mounts: nothing -> ~/.ssh\n"+
					"  extra_packages: nothing -> jq, curl\n"+
					"warning: .claude/cortex.toml changes what runs with your rights\n  check: not set -> true\n"+
					"  format: not set -> sh format.sh\n\nOpen a pull request into main? [y/N] ")
			},
		},
		{
			name: "without a forge it only pushes, into the default branch's repo whatever that branch is called",
			run: func(s *scene) {
				gittest.Run(s.t, s.remote, "git", "branch", "-m", "main", "trunk")
				s.startBranch()
				text := s.succeeds("y\n", nil, "weather  "+branch+" -> trunk, 2 commits\n", "Open a pull request into trunk? [y/N] ")
				s.lacks(text, "main")
				if base := s.forgejo.Pull(1).Base.Ref; base != "trunk" {
					s.t.Errorf("the pull request goes into %s", base)
				}
				s.changesNothing(2, "", []string{"trunk"}, "error: branch 'trunk' not found\n"+usage)

				s.repo.Commit("fix: the width", map[string]string{"view.txt": "wide\n"})
				forge := s.config["forge"]
				s.setTable("forge", "")
				s.changesNothing(0, "", []string{"--dry-run"}, "\n\n  3 files changed, 3 insertions, 1 deletion\n\nskipped pr       forge.url not set\n\n  git push ")
				s.succeeds("y\n", nil, "checks   true\n\n  3 files changed, 3 insertions, 1 deletion\n\nPush to origin/"+branch+"? [y/N] ",
					"ok      push     "+branch+", not signed\nskipped pr       forge.url not set\n")
				s.setTable("forge", strings.Replace(forge, "127.0.0.1", "forge.example.org", 1))
				s.succeeds("", nil, "skipped push     already up to date\nskipped pr       origin is on another host than forge.url\n")
			},
		},
		{
			name: "on a known forge it shows the link, on the first push and later, and in a dry run only the reason",
			run: func(s *scene) {
				gittest.StandIn(s.t, "ssh", `echo "hostname ssh.github.com"`)
				s.startBranch()
				for _, c := range []struct{ host, fullName, forgeURL, page, reason string }{
					{"github.com", "me/weather", "", "https://github.com/me/weather/compare/main..." + branch + "?expand=1", "git has no key for github.com"},
					{"github-work", "me/weather", s.forgejo.URL, "https://github.com/me/weather/compare/main..." + branch + "?expand=1", "git has no key for github.com"},
					{"gitlab.com", "group/sub/weather", "", "https://gitlab.com/group/sub/weather/-/merge_requests/new?merge_request%5Bsource_branch%5D=feat%2Fforecast-view",
						"cortex doesn't open pull requests on gitlab.com yet"},
					{"codeberg.org", "me/weather", "", "https://codeberg.org/me/weather/compare/main..." + branch, "git has no key for codeberg.org"},
					{"codeberg.org", "me/weather", s.forgejo.URL, "https://codeberg.org/me/weather/compare/main..." + branch, "git has no key for codeberg.org"},
				} {
					s.repo.Git("remote", "set-url", "origin", forgetest.SSH(s.t, c.host, c.fullName, s.remote))
					s.setTable("forge", fmt.Sprintf("url = %q", c.forgeURL))
					s.repo.Commit("docs: "+c.host, nil)
					s.lacks(s.changesNothing(0, "", []string{"--dry-run"}, "\n\nskipped pr       "+c.reason+"\n\n  git push "), "open it at")
					shown := "skipped pr       open it at " + c.page + "\n                 " + c.reason + "\n"
					s.succeeds("y\n", nil, "\n\nPush to origin/"+branch+"? [y/N] ", "\nok      push     "+branch+", not signed\n"+shown)
					s.changesNothing(0, "", nil, "\nskipped push     already up to date\n"+shown)
				}
				if s.forgejo.WriteCount() > 0 {
					s.t.Errorf("the Forgejo at forge.url was written to")
				}
			},
		},
		{
			name: "on Codeberg with the key that git has, and without a pull request whatever goes wrong with it",
			run: func(s *scene) {
				const none = "codeberg.org doesn't answer"
				s.withKeyFromGit("codeberg.org", "", []failure{
					{forgetest.Failure{Status: 401, Body: `{"message":"access token does not exist"}`}, "codeberg.org refused the key from git"},
					{forgetest.Failure{Status: 404, Body: `{"message":"The target couldn't be found."}`}, "codeberg.org refused the key from git"},
					{forgetest.Failure{Status: 409, Body: `{"message":"it exists already","errors":["a detail"]}`}, "                 it exists already"},
					{forgetest.Failure{Status: 418}, " returned 418"},
					{forgetest.Failure{Status: 504, Body: "<html>Gateway Time-out</html>"}, none},
					{forgetest.Failure{}, none},
				})
			},
		},
		{
			name: "on GitHub the same, with its own errors, and a list of more than one page",
			run: func(s *scene) {
				s.withKeyFromGit("github.com", "?expand=1", []failure{
					{forgetest.Failure{Status: 401, Body: `{"message":"Bad credentials"}`}, "github.com refused the key from git"},
					{forgetest.Failure{Status: 403, Body: `{"message":"Resource not accessible by personal access token"}`}, "                 Resource not accessible by personal access token"},
					{forgetest.Failure{Status: 422, Body: `{"message":"Validation Failed","errors":[{"resource":"PullRequest","code":"custom","message":"No commits between main and it"}]}`},
						"                 Validation Failed: No commits between main and it"},
					{forgetest.Failure{Status: 422, Body: `{"message":"Validation Failed","errors":[{"resource":"PullRequest","field":"head","code":"invalid"}]}`},
						"                 Validation Failed: head invalid"},
					{forgetest.Failure{}, "github.com doesn't answer"},
				})
				if asked := s.forgejo.Asked; asked.Get("head") != "owner:"+branch || asked.Get("per_page") != "50" {
					s.t.Errorf("the list was asked with %v", asked)
				}
				s.changesNothing(1, "", []string{"14"}, "error: origin is on GitHub, so #14 can be merged there\n")

				s.repo.Git("switch", "--quiet", "--no-track", "-c", "feat/hours", "main")
				s.repo.Commit("feat: hours", nil)
				s.repo.Git("push", "--quiet", "origin", "feat/hours")
				for i := range 60 {
					s.forgejo.Propose("feat/hours", fmt.Sprintf("release-%d", i), "Hours")
				}
				s.forgejo.Propose("feat/hours", "main", "feat: hours")
				s.succeeds("", []string{"--yes"}, "/pulls/62, unchanged\n")
			},
		},
		{
			name: "on an unknown host the link comes from the answer to the push, and only one that opens a pull request there",
			run: func(s *scene) {
				s.startBranch()
				s.setTable("forge", "")
				s.repo.Git("remote", "set-url", "origin", forgetest.SSH(s.t, "git.example.org", "me/weather", s.remote))
				answer := filepath.Join(s.remote, "answer")
				gittest.Hook(s.t, s.remote, "post-receive", "cat answer >&2")
				s.hook("pre-push", "echo https://git.example.org/me/weather/compare/local >&2")
				const own = "https://git.example.org/me/weather"
				for _, c := range []struct{ answer, page string }{
					{"\nCreate a pull request for 'b' on GitHub by visiting:\n     " + own + "/pull/new/b\n\n", own + "/pull/new/b"},
					{"\nCreate a new pull request for 'b':\n  " + own + "/compare/main...b\n\n", own + "/compare/main...b"},
					{"\nTo create a merge request for b, visit:\n  " + own + "/-/merge_requests/new?merge_request%5Bsource_branch%5D=b\n\n",
						own + "/-/merge_requests/new?merge_request%5Bsource_branch%5D=b"},
					{"\nCreate pull request for b:\n  " + own + "/pull-requests/new?source=b&t=1\n\n", own + "/pull-requests/new?source=b&t=1"},
					{"https://GIT.example.org:8443/forge/Me/weather/compare/b\r\n", "https://GIT.example.org:8443/forge/Me/weather/compare/b"},
					{own + "/security/dependabot\nhttps://example.org/me/weather/compare/b\n" + own + "/compare/b\n", own + "/compare/b"},

					// the original project of a fork
					{"\nCreate a new pull request for 'b':\n  https://git.example.org/original/weather/compare/main...me:b\n\n", ""},
					{"https://git.example.org/me/weather-report/compare/b\nhttps://git.example.org/some/weather/compare/b\n", ""},
					{"https://git.example.org/original/weather/compare/me/weather/compare/b\n", ""},
					{"", ""},
					{"Visit the existing pull request:\n  " + own + "/pulls/7\n", ""},
					{"http://git.example.org/me/weather/compare/b\n", ""},
					{"https://git.example.org.evil.example/me/weather/compare/b\n", ""},
					{"https://evil.example/https://git.example.org/me/weather/compare/b\n", ""},
					{"https://me@git.example.org/me/weather/compare/b\n", ""},
					{"https://me:a-password@git.example.org/me/weather/compare/b\n", ""},
					{"https://git.example.org@evil.example/me/weather/compare/b\n", ""},
					{"https://evil.example\\@git.example.org/me/weather/compare/b\n", ""},
					{"https://git.example.org\\.evil.example/me/weather/compare/b\n", ""},
					{own + "/compare/../../../logout\n", ""},
					{own + "/compare/%2e%2e/%2E%2E/settings\n", ""},
					{own + "/compare/x%2F..%2F..%2F..%2Flogout\n", ""},
					{own + "/compare/..\\..\\..\\logout\n", ""},
					{own + "/compare\n", ""},
					{"https://git.example.org/compare/b\n", ""},
					{own + "/compare/b and more\n", ""},
					{"visit " + own + "/compare/b\n", ""},
					{own + "/compare/b\x1b[2K\n", ""},
					{own + "/compare/\x1b[31mb\x1b[0m\n", ""},
					{own + "/compare/\x1b]8;;https://evil.example\x1b\\b\n", ""},
					{own + "/compare/b\x07\n", ""},
					{own + "/compare/\u202eb\n", ""},
					{"https://git.e\u0445ample.org/me/weather/compare/b\n", ""},
				} {
					gittest.Write(s.t, answer, c.answer)
					s.repo.Commit("docs: a note", nil)
					want := "forge.url not set\n"
					if c.page != "" {
						want = "open it at " + c.page + "\n                 " + want
					}
					text, code := s.run("", "--yes")
					if _, after, _ := strings.Cut(text, "ok      push     "+branch+", not signed\n"); code != 0 || after != "skipped pr       "+want {
						s.t.Errorf("exit %d after the answer %q:\n%q", code, c.answer, text)
					}
				}
				// nothing is pushed, so nothing is answered
				const none = "skipped pr       forge.url not set\n"
				gittest.Write(s.t, answer, own+"/compare/b\n")
				s.changesNothing(0, "", nil, "skipped push     already up to date\n"+none)

				// over HTTPS origin has the path below which the forge lies, and one name alone doesn't say whose repo it is
				for _, c := range []struct{ fullName, answer, page string }{
					{"forge/me/weather", "https://git.example.org/forge/me/weather/compare/b", "open it at https://git.example.org/forge/me/weather/compare/b\n"},
					{"forge/me/weather", "https://git.example.org/other/me/weather/compare/b", "forge.url not set\n"},
					{"weather", "https://git.example.org/original/weather/compare/b", "forge.url not set\n"},
				} {
					s.repo.Git("remote", "set-url", "origin", forgetest.SSH(s.t, "git.example.org", c.fullName, s.remote))
					gittest.Write(s.t, answer, c.answer+"\n")
					s.repo.Commit("docs: a note", nil)
					s.succeeds("", []string{"--yes"}, "not signed\nskipped pr       "+c.page)
				}

				// a repo on this machine has no host, and neither has this address
				s.repo.Git("remote", "set-url", "origin", s.remote)
				gittest.Write(s.t, answer, "https:///me/weather/compare/b\n")
				s.repo.Commit("docs: a note", nil)
				s.succeeds("", []string{"--yes"}, "not signed\n"+none)
			},
		},
		{
			name: "in a session: over HTTPS into the fork, without a question or a signature",
			run: func(s *scene) {
				s.enterSession()
				s.signing()
				s.startBranch()
				s.commitOnRemote("docs: by the hour", map[string]string{"README.md": "weather, by the hour\n"})
				// what git push has on its command line, then what it gets for the forge and for another host
				given, forge := filepath.Join(s.t.TempDir(), "given"), strings.TrimPrefix(s.forgejo.URL, "http://")
				s.hook("pre-push", fmt.Sprintf(`{ cat /proc/$PPID/cmdline; for host in %s example.org; do
					printf 'protocol=http\nhost=%%s\n\n' $host | git credential fill; echo "that was for $host"; done; } > %s`, forge, given))
				text := s.succeeds("", nil, "ok      rebase   onto origin/main\nok      checks   true\n"+
					"ok      push     builder/weather "+branch+"\nok      pr       "+s.forgejo.URL+"/pulls/1\n")
				s.lacks(text, title, "changed", "[y/N]", "signed", "warning")
				s.proposed(1, s.fork, branch, title, body)
				keys, _ := os.ReadFile(given)
				gittest.Contains(s.t, string(keys), "push", "\npassword="+forgetest.TokenPrefix+"builder\nthat was for "+forge+"\nthat was for example.org\n")
				if strings.Count(string(keys), forgetest.TokenPrefix) != 1 {
					s.t.Errorf("the token is on a command line, or goes to another host:\n%s", keys)
				}
				if signed := s.repo.Git("cat-file", "commit", "HEAD"); strings.Contains(signed, "gpgsig") {
					s.t.Errorf("the session signed:\n%s", signed)
				}
				s.changesNothing(0, "", nil, "skipped push     already up to date\n", "/pulls/1, unchanged\n")

				// someone else, such as the owner, commits to the branch in the fork
				theirs := s.repo.CommitOn(branch, "fix: the owner's own", map[string]string{"owner.txt": "mine\n"})
				s.repo.Git("push", "--quiet", s.fork, theirs+":refs/heads/"+branch)
				s.repo.Commit("fix: the width", map[string]string{"view.txt": "wide\n"})
				address := s.forgejo.URL + "/builder/weather.git"
				lost := "error: " + branch + " on builder/weather has commits that aren't here\nhint:  git pull --rebase " + address + " " + branch + "\n"
				s.changesNothing(1, "", nil, lost)
				s.repo.Git("pull", "--quiet", "--rebase", s.fork, branch)
				s.succeeds("", nil, "/pulls/1, updated\n")
				s.proposed(1, s.fork, branch, title, body)

				// an account that may write into the repo needs no fork
				s.setTable("session", fmt.Sprintf("token_file = %q", s.forgejo.TokenFile))
				s.succeeds("", nil, "ok      push     "+branch+"\nok      pr       "+s.forgejo.URL+"/pulls/2\n")
				s.proposed(2, s.remote, branch, title, body)
			},
		},
		{
			name: "a repo that was renamed: as the owner, in a session with a fork and in one without, nothing is pushed or edited",
			run: func(s *scene) {
				file := filepath.Join(s.t.TempDir(), "pr-text.md")
				gittest.Write(s.t, file, "Show five days\n")
				stops := func() {
					s.t.Helper()
					for _, arguments := range [][]string{{"--dry-run"}, {"--yes", "--text", file}, {"--yes"}} {
						s.lacks(s.changesNothing(1, "", arguments, moved), "checks", "push")
					}
				}
				s.startBranch()
				s.succeeds("", []string{"--yes"}, "/pulls/1\n")
				s.forgejo.Rename("owner/climate")
				stops()
				s.repo.Commit("fix(view): the width", map[string]string{"view.txt": "wide\n"})
				stops()

				s.enterSession()
				s.forgejo.Propose("builder:"+branch, "main", title)
				stops()
				s.setTable("session", fmt.Sprintf("token_file = %q", s.forgejo.TokenFile))
				stops()
			},
		},
		{
			name: "what is missing is named before the checks run",
			run: func(s *scene) {
				s.setTable("repo", checkRuns)
				s.startBranch()
				yes := []string{"--yes"}
				empty := filepath.Join(os.Getenv("HOME"), "token")
				gittest.Write(s.t, empty, "\n")
				wrong := filepath.Join(os.Getenv("HOME"), "wrong")
				gittest.Write(s.t, wrong, "wrong\n")
				forge := func(token string) { s.setTable("forge", fmt.Sprintf("url = %q\n%s", s.forgejo.URL, token)) }
				forge("")
				s.changesNothing(1, "", yes, "error: forge.token_file is not set, and forge.url needs it\n")
				forge(`token_file = "~/token"`)
				s.changesNothing(1, "", yes, "error: no token in ~/token (forge.token_file)\n")
				forge(`token_file = "~/wrong"`)
				s.changesNothing(1, "", yes, "error: the forge refused the token (forge.token_file)\n")
				s.t.Setenv("GIT_SSH_COMMAND", "false")
				s.changesNothing(1, "", yes, "error: git fetch --quiet --prune origin exited with 128\n  ")
				s.repo.Git("remote", "rename", "origin", "upstream")
				s.changesNothing(1, "", yes, "error: remote 'origin' not found\n")
				s.repo.Git("remote", "rename", "upstream", "origin")

				s.enterSession()
				session := s.config["session"]
				s.setTable("session", "fork = true")
				s.changesNothing(1, "", yes, "error: session.token_file is not set, so this session can't open pull requests\n")
				s.setTable("session", "token_file = \"~/wrong\"\nfork = true")
				s.changesNothing(1, "", yes, "error: the forge refused the token (session.token_file)\n")
				s.setTable("session", fmt.Sprintf("token_file = %q\nfork = true", s.forgejo.TokenFile))
				s.changesNothing(1, "", yes, "error: this session's account has no fork of owner/weather\n")
				s.setTable("session", session)
				s.setTable("forge", "")
				s.changesNothing(1, "", yes, "error: forge.url is not set, and session.fork needs it\n")
				s.setTable("forge", `url = "https://forge.example.org"`)
				s.changesNothing(1, "", yes, "error: origin is on another host than forge.url, and session.fork needs the forge\n")
				for _, host := range []string{"github.com", "gitlab.com"} {
					s.repo.Git("remote", "set-url", "origin", "https://"+host+"/me/weather.git")
					for _, url := range []string{"", "https://" + host} {
						s.setTable("forge", fmt.Sprintf("url = %q", url))
						s.changesNothing(1, "", yes, "error: session.fork doesn't work on "+host+"\n")
					}
				}
				if _, err := os.Stat(s.ran); err == nil {
					s.t.Errorf("the checks ran")
				}
			},
		},
		{
			name: "wrong calls, a text without a title, and the help",
			run: func(s *scene) {
				s.repo.Git("switch", "--quiet", "--detach")
				s.changesNothing(2, "", nil, "error: not on a branch\n"+usage)
				s.changesNothing(2, "", []string{"main"}, "error: main can't go into itself\n"+usage)
				s.changesNothing(2, "", []string{"feat/nothing"}, "error: branch 'feat/nothing' not found\n"+usage)
				for _, arguments := range [][]string{{"main", "dev"}, {"--draft"}, {"--text", ""}} {
					s.changesNothing(2, "", arguments, "error: pr takes a branch or the number of a pull request, --text, --yes and --dry-run\n"+usage)
				}
				s.changesNothing(2, "", []string{"14", "--text", "pr-text.md"}, "error: --text goes with a branch, not with a number\n"+usage)
				s.changesNothing(2, "", []string{"14", "--yes"}, "error: --yes doesn't go with a number: someone else's pull request always asks\n"+usage)
				s.startBranch()
				s.changesNothing(1, "", []string{"--text", "pr-text.md"}, "error: pr-text.md not found\n")
				s.repo.Write(map[string]string{"pr-text.md": "\nonly text\n"})
				s.changesNothing(1, "", []string{"--text", "pr-text.md"}, "error: pr-text.md has no title in its first line\n")
				s.changesNothing(0, "", []string{"--help"}, usage+"\nBrings a branch up to date, ")
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.run(newScene(t)) })
	}
}
