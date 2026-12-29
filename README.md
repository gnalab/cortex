# cortex

One command for a repo's sessions, checks and way to main.

## Install

cortex is installed with Nix, from its flake:

```sh
nix profile install github:gnalab/cortex
```

A single command runs without installing it:

```sh
nix run github:gnalab/cortex -- <command>
```

## Use

`cortex check` runs the checks, `repo.check`, and scans for leaked keys in the commits that aren't
pushed yet, also in files a later commit deleted. From `nix flake check` the checks that pass are
counted, and each one that fails is named with its reasons; another command is named in its row,
with its output below, also when it passes. The exit code is 1 if anything failed. Without
`flake.nix` the default check is skipped; in pr and review a change that removes the `flake.nix` of
the branch it goes into fails the checks instead, since nothing would be checked.

```text
~/weather $ cortex check
weather  main

failed  checks   1 failed, 4 passed                   12 s

  release
    VERSION: "0.1" is not a version X.Y.Z

ok      keys     no leaks found
```

Every command prints in this form: the repo and what it is about, then blocks with an empty line
between them for what was checked, what will happen, the question and the result. Each row has a
state, what it is about, a detail and, for a step that took a second or more, its time. In a
terminal the states are colored, a running step shows `...` and its seconds, and its result replaces
it. With `NO_COLOR`, or when the output isn't a terminal, there is no color and only finished rows
are printed. No line is wider than the terminal or 100 characters; a longer one wraps with its
indentation. A command to type, in a hint or a dry run, goes on after a backslash instead, and a
word of it that is wider than a line isn't cut. An error starts with `error:` and names the thing
and the reason; a `hint:` below it gives a command, or what the error can't say. Warnings start with
`warning:`. A question shows its default, `[y/N]`; Enter is no. Any answer but yes prints
`Aborted.`, and the command ends with exit code 1. A question is asked only when standard input is a
terminal; otherwise it is shown, followed by `Aborted.`, and nothing is read, so a script uses
`--yes` where a command has it. A call that a command doesn't take, such as an unknown command or
option, an argument too many or a value an option doesn't know, ends with exit code 2; anything else
that fails ends with 1.

Text from a commit or a change shows as escapes what would act on the terminal or shows nothing:
control characters but the tab, invalid UTF-8, Unicode's format characters (category Cf, such as
the zero width space and those that turn the direction of text), the variation selectors, the
combining grapheme joiner, the Hangul fillers, the braille blank, and the line and paragraph
separators. Interrupted by Ctrl-C or SIGTERM, a command removes the checkout and the files it made
for the time being, ends its line and ends as the signal would.

`cortex save` is for a memory with a repo of its own, set with `memory.project`. It stages every
change but the folders `exchange/`, runs that repo's checks, shows their output, commits, scans
what isn't pushed for leaked keys, and pushes after a question. If the checks fail, nothing is
committed and the changes stay staged. It lists the commits that aren't pushed yet, and a change to
`container.extra_mounts` or `container.extra_packages` in the project's own file, in them or in the
work tree, is shown as a warning, and so is one to `repo.check` or `repo.format`, which run outside
the Nix sandbox with your rights. If it finds a key, it undoes its own commit and leaves the files
as they are; a key in an earlier commit that isn't pushed is named with the way to rewrite it.
`--yes` pushes without asking. `--dry-run` lists the git commands and leaves the index as it is, so
the checks don't see new files; it names them.

```text
~/weather $ cortex save
memories  main -> origin/main

skipped checks   no flake.nix

  2 files changed
    A projects/weather/cortex.toml
    M projects/weather/log.md

warning: projects/weather/cortex.toml changes what a session gets
  extra_mounts: nothing -> ~/hosts

ok      commit   chore: save
ok      keys     no leaks found

Push to origin/main? [y/N] y

ok      push     origin/main
```

`cortex pr` gets a branch into the remote's default branch as a pull request; without a branch it
takes the one checked out. It fetches `origin`, rebases the branch onto the default branch where it
isn't on top of it, and runs `repo.check` on the result in a checkout of its own. It shows the
title, the text and the summary of the change, and a change the branch makes in the project's file
to a setting that `cortex save` shows as a warning is shown the same way. It asks, then pushes the
branch, has the local one follow with the files of its checkout, and opens the pull request or
updates the one that is open. Whether a pull request is finished isn't its business. Run again
without a change, it changes nothing and doesn't ask.

```text
~/weather $ cortex pr
weather  feat/forecast-view -> main, 1 commit

ok      rebase   onto origin/main
ok      checks   7 passed                             12 s

  feat(view): show five days
  - A forecast for five days.
  6 files changed, 184 insertions, 12 deletions

Open a pull request into main? [y/N] y

ok      push     feat/forecast-view, signed
ok      pr       https://git.example.org/owner/weather/pulls/7
```

`--text <file>` gives the title and the text, written like a commit message: the title in the first
line, an empty line, then the text. The title goes to the forge as it is. Without it a new pull
request takes those of the branch's first commit, and an open one keeps its own.

Where git is set to sign commits, with `commit.gpgSign`, the branch's commits since the default
branch are signed before the question, from the first one without a signature, whoever wrote them.
If signing fails, cortex says why, and the commits go out unsigned after a yes.

A branch with a merge commit goes out as it is, since a rebase or a new signature would give the
commits it brought new hashes, or lose what was changed in the merge. It is pushed without force, so
if the forge has a commit that it lacks, cortex stops and names the command that merges it. If the
branch isn't on top of the default branch, cortex stops and names the command that merges that. The
row of the push says `signed` only if all of the branch's own commits are.

A conflict, a failed check, a no, an interrupt and `--dry-run` leave the branch, its files and the
forge as they were; only the remote-tracking branches that the fetch updates change. The push of a
branch without a merge replaces the one on the forge only at the commit it is known to have there,
and only if the local branch once had that commit, or the default branch has it. Otherwise cortex
names the branch and the command that gets its commits. A local branch that would have to move stops
it before the checks if its checkout has changes or files in the way, which cortex names, those that
git ignores included, or if a rebase or a bisect of it is underway. `--yes` doesn't ask, and
`--dry-run` lists the git commands.

The forge is the Forgejo at `forge.url`, with the token in `forge.token_file`; which repo it is
there comes from the address of `origin`. Without `forge.url`, or with `origin` on another host,
cortex only pushes, and says so.

In a session, where the variable `CORTEX_PROJECT` is set, cortex reaches the forge over HTTPS with
the token in `session.token_file`, for fetching too. It asks nothing, signs nothing, and doesn't
show the title, the text and the summary. With `session.fork` it pushes into the fork of the repo
that the token's account has, and opens the pull request from there. The token goes to git through
its environment and only for the host of `forge.url`; no command line, address or output holds it.

`cortex pr <number>` takes a pull request that someone else opened on GitHub, in the repo that
`pr.others` names. It fetches its commits without a key and shows each with its author and whole
message, the summary of the change to the default branch, and the change itself file by file. It
shows them from a git directory of its own, where no setting and no attribute of the repo, the user
or the system counts, so no submodule is left out, and a file is binary only by git's own test of
its content, such as a NUL in it. A binary file is named with its size, whether it is new and
whether it is executable, above the command that shows its content safely, and a warning says that
its content wasn't shown and that the checks may run it. A line with hidden characters, a file that
becomes executable, and a change to `flake.nix`, `flake.lock` or a workflow of the forges are each
named with `warning:`, and so is a pull request that isn't open. A change in the project's file to a
setting that save shows as a warning is shown as for a branch.

Nothing of it runs before the question. It always asks, so it takes no `--yes` and needs a terminal,
and it doesn't run in a session. After a yes git's editor opens for the title and the text, with
their title and its number on GitHub, `(GH-14)`; a title that `commit.form` refuses can be edited
again, and an empty one stops cortex. The text may have lines that start with `#`; only the line
with `>8` and what is below it is left out. Then it merges the pull request with a merge commit
whose parents are the default branch and its last commit, so its commits keep their author and hash,
and runs the checks on the merge, whose files are written without a filter that a setting names. The
merge goes out as the branch `pr-14`, with a pull request on the Forgejo like any other branch. A
local branch isn't made for it, and one of that name isn't touched. A conflict stops it.

Run again, `cortex pr 14` makes the merge anew and updates that pull request, whose title and text
it opens in the editor. It replaces `pr-14` on the forge only if that is a merge as cortex makes it,
which was pushed from this repo or has brought only commits of the pull request, or if the default
branch has all of it. Anything else, such as a commit on top or a change in the merge, stops it once
the pull request is shown. The hint gets `pr-14` and merges the commit that was shown into it; from
then on it is a branch like any other, which `cortex pr` takes. To change something in `pr-14`,
check it out in the same way, commit, and run `cortex pr`.

`cortex review` merges the state of `dev` into `main` as one commit, so `dev` keeps every commit and
`main` gets one per review. It fetches `origin` and finds `main`'s newest commit whose files `dev`
once had. If `main` got a commit since then whose change `dev` lacks, such as a fix made on `main`
directly, it names it and stops, since the state of `dev` would undo it. It runs the checks,
`repo.check`, on what `main` would get, in a checkout of its own, and proposes the title of the
commit, the changelog and the issues it closes from the commits since the last review. The changelog
is a line per change that someone who updates notices, starting with `- `; a fix of files that other
commits since the last review added gets none, since nobody who updates had them, and a change that
`main` got already with `review <commit>` gets none again; one that `dev` took from a commit made on
`main` directly keeps its line and its issue. The proposal opens in git's editor. The commit on
`main` has the files of `dev`, the title as its subject, the changelog as its text and a line
`Fixes #<n>` per issue in a last paragraph; with no changelog, no text. Review changes neither
`CHANGELOG.md` nor `dev`. A merge in `dev` whose subject is
`Merge pull request #14 from <account>/<branch>` brings the pull request in as a further parent of
the commit, and its changelog line names it as `(#14)`, as an issue; the subject names it too when
every change came through it. If that makes the subject longer than 72 characters, the editor opens
again.

After the checks, review runs Claude Code's own code review, `/code-review`, on the commits since
the last review at `review.depth`, or `--depth`: `low`, `medium`, `high`, `xhigh` or `max`. The
paid cloud variant is never started. It reads code that someone else may have written, so it runs
only where `review.command` starts it, isolated: that command gets the line that starts `claude`
as its last argument and runs it through a shell, as `ssh <host> ...` does. It may only read: git
only in the forms Claude Code itself counts as read-only, and anything else is refused. Without
`review.command`, or when the review fails, cortex says so and asks whether to continue without
it. `--yes` continues without `review.command`, with a warning, but stops with an error after a
review that failed, was cut short or couldn't be read, since only the owner can tell why. Each tool
call that was refused the review is named with `warning:`. A review that was refused a call and
found no issue counts as failed, since it may have missed the change; with issues, they count. An
issue blocks the merge unless its severity is exactly `nit` or `pre_existing`, so one with another
severity or none blocks it too. Those two are minor: counted in the row and written to the file,
but not listed. Issues in `vendor/` are dropped.

```text
~/weather $ cortex review
weather  dev -> main, 7 commits

ok      checks   7 passed                             12 s
failed  review   2 issues                       1 min 52 s

  src/client.go:88   the time limit is never applied
  src/view.go:31     crashes when the forecast is empty

Details in .claude/exchange/review-findings.md

Merge into main anyway? [y/N] n
Aborted.
```

The issues are listed, one line each with the file, the line and the issue's title, and written to
`exchange/review-findings.md` in the project's memory, where the session that made the change finds
them, the minor ones under a heading of their own; `Details in` names the file, also after an ok
with minor ones. Then it asks "Merge into main anyway? [y/N]"; no, no answer or no terminal ends
with exit code 1 and changes nothing. After a yes the editor opens for the title and the changelog,
and it merges without asking again. `--yes` never merges while there are issues. Merged anyway, the
pull request lists each issue with its file, line and title.

`cortex review <commit>` merges only that commit of `dev` into `main`, with its changelog line,
while `dev` holds unfinished work. It stops if the commit depends on work that `main` lacks. A merge
commit it refuses, and names its second parent, the last commit it merged. If `main` has the
commit's change already, it prints `already up to date` and ends without a check or a question.

With `forge.url`, `forge.owner` and the token in `forge.token_file`, the commit goes to `main`
through a pull request on the Forgejo. Review pushes the commit to a branch `review/<date>`, opens
the pull request with the changelog, the issues it closes and a line on what was reviewed as its
text, and asks the forge to merge it fast-forward only once the checks pass, and to delete the
branch. It shows what it waits for. If the checks pass and the pull request isn't merged after a few
seconds, it merges it itself; the forge merges a scheduled pull request only on a success that comes
after the schedule. At the time limit of 30 minutes the pull request stays open; started again,
review goes on waiting for it.

Failed checks close the pull request and delete its branch. If a step failed, the failed checks are
written to `exchange/review-findings.md`, as issues are, and review ends with an error; once `dev`
is fixed, review starts anew. The Forgejo reports a runner that was lost as a failing step, so the
file says so: if the run's log ends without a failing step, review can be started again on the same
state. A check that was canceled, or that ended in an error of the forge, goes to nobody: review
says so, and started again on the same state it tries once more.

After failed checks, or a failure after its push, review starts again, since `dev` holds nothing of
it. The title, the `Fixes` lines and the changelog the owner confirmed in the last try are offered
again, with the lines of commits that came since below them; they are kept in the repo's git
directory. A `review/` branch that holds the commit review would make now, the same files, parents
and message, gets the pull request; otherwise review replaces the branch.

Neither HEAD, the index nor the work tree changes. Without a forge, the commit goes onto the local
`main`. `--yes` takes the proposals and doesn't ask, and never merges with issues; `--dry-run`
fetches, runs the checks and lists the git commands and requests, without the review.

### Hooks

cortex has three git hooks, for git 2.54 or newer. Each is a program in `libexec/cortex` of the
package, for git's hooks from the config, which run beside a repo's own hooks:

```ini
[hook "cortex-pre-commit"]
  event = pre-commit
  command = <package>/libexec/cortex/pre-commit
```

- `pre-commit` runs `repo.format` in a copy of what is staged and restages the files the commit
  changes; a commit that adds or changes no file, such as `git commit --amend` for the message,
  isn't formatted. A link stays in the copy if it ends there, followed through every further link,
  and is left out otherwise, so the formatter can't reach a file outside the copy through one. A
  file with unstaged changes stays as it is and is named. In a commit of named files,
  `git commit <file>`, it formats them in the work tree and stops; the same command then commits
  them. With `commit.plain` it refuses special characters in the lines of markdown the
  commit adds. With the memory outside the repo, it refuses a commit that adds or changes
  `AGENTS.md`, `CLAUDE.md`, `.claude` itself, also as a link, or a file in `.claude/`.
- `commit-msg` refuses a message that isn't `type(scope): text` with at most 72 characters, with
  `commit.form`. `type(scope)!: text` marks a breaking change, and git's own messages for a merge,
  a revert, `fixup!`, `squash!` and `amend!` pass. With `commit.plain` it refuses special
  characters in the message.
- `reference-transaction` refuses a change of `branches.dev`, `branches.main` and tags in the repo
  that the variable `CORTEX_PROJECT` names by its folder, also from its linked worktrees.

A special character is anything but printable ASCII, tabs, line breaks, the letters, combining
marks and digits of any script, currency signs, `°` and `§`: an em dash is one, `ü` and `€`
aren't.

## Configuration

Settings come from three places, and the later one wins: the defaults,
`~/.config/cortex/config.toml`, and the project's `cortex.toml` in its memory. A name that isn't a
setting is an error that names the file and the line.

| Setting | Decides | Default |
|---|---|---|
| `memory.project` | the folder of the project's memory | `.claude` in the repo |
| `repo.check` | the command that checks the repo | `nix flake check --keep-going` |
| `repo.format` | the command that formats every file of the repo | `nix fmt` |
| `commit.form` | a message is `type(scope): text`, at most 72 characters | `true` |
| `commit.plain` | special characters are refused in markdown and messages | `false` |
| `branches.dev`, `branches.main` | the two branches of review and the hooks | `dev`, `main` |
| `forge.url` | the Forgejo that takes the pull requests | none, pr only pushes |
| `forge.owner` | the account of the repo on the forge, for review | none |
| `forge.token_file` | the file with your token for the forge | none |
| `session.token_file` | the file with a session's token for the forge | none, only you open them |
| `session.fork` | a session pushes into its account's fork, not into the repo | `false` |
| `pr.others` | where others open pull requests: `https://github.com/<account>/{repo}` | none |
| `review.depth` | how thorough Claude's code review is; a project may set it | `medium` |
| `review.command` | the command that runs Claude's code review isolated | none |

`{repo}` in a value is the repo's name, the same in each of its worktrees. A path may start with
`~`, and a relative one starts at the repo's top folder. A command runs through `sh -c` in the
repo's top folder.

```toml
# ~/.config/cortex/config.toml
[memory]
project = "~/memories/projects/{repo}"
[commit]
plain = true
```

The project's file counts as it is saved in the repo it lies in: on `branches.dev` if that branch
exists, otherwise as pushed from the current branch, or as in the last commit if the repo has no
remote. A memory that is a plain folder has no project settings. A project may set only
`container.extra_mounts`, `container.extra_packages`, `review.depth`, `forge.repo`, `github.repo`,
`repo.*` and `commit.*`.

## License

See [LICENSE](LICENSE).
