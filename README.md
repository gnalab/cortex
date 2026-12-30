# cortex

cortex is a command line tool for working with Claude Code. It runs sessions in a container, on this
machine or another one, and opens pull requests for the changes. It works with any git repo.

> [!NOTE]
> Sessions are still in development. `check`, `pr` and `review` can be used today.

## Requirements

- Linux and [Nix](https://nixos.org/download/) with flakes. The package includes git and gitleaks.
- [Claude Code](https://code.claude.com/docs) 2.1.339 or newer, for `cortex review`. It runs in a
  container, see `review.command`.
- For pull requests: a repo on GitHub, or your own [Forgejo](https://forgejo.org) or
  [Gitea](https://about.gitea.com) and a token for it. On any other host, `cortex pr` pushes the
  branch and shows the link for opening one.

## Installation

```sh
nix profile install github:gnalab/cortex
```

## Usage

| Command | |
|---|---|
| `cortex check` | runs the repo's checks and searches the unpushed commits for keys |
| `cortex pr [branch]` | rebases a branch, runs the checks, pushes it and opens its pull request |
| `cortex pr <number>` | shows a pull request from GitHub, runs the checks and opens it on your forge |
| `cortex review [since]` | reviews the branch with Claude Code, or everything since a tag or commit |

`cortex <command> --help` lists the options.

A branch as a pull request:

```console
$ cortex pr
weather  feat/forecast-view -> main, 1 commit

ok      rebase   onto origin/main
ok      checks   7 passed                             11 s

  feat(view): show five days
  - A forecast for five days.
  6 files changed, 184 insertions, 12 deletions

Open a pull request into main? [y/N] y

ok      push     feat/forecast-view, signed
ok      pr       https://git.example.org/me/weather/pulls/7
```

A pull request from GitHub. The diff is shown before the checks run its code:

```console
$ cortex pr 14
weather  #14 by @name -> main, 1 commit
  Forecast for five days

...

src/view.go  +1 -1
@@ -1,6 +1,6 @@
 package main

-const days = 1
+const days = 5

 // view shows the forecast, a line per day.
 func view(forecast []day) string {

warning: .github/workflows/ci.yml changes, which runs on your runner

Run checks and open a pull request into main? [y/N]
```

A review of everything since the last release:

```console
$ cortex review v0.1.0
weather  v0.1.0 .. main, 6 commits

failed  review   2 issues                       1 min 52 s

  src/client.go:88   the time limit is never applied
  src/view.go:31     crashes when the forecast is empty

Details in .claude/exchange/review-findings.md
```

## Settings

The settings are in `~/.config/cortex/config.toml`:

```toml
[forge]
url = "https://git.example.org"
token_file = "~/.config/cortex/token"

[pr]
others = "https://github.com/me/{repo}"
```

| Setting | | Default |
|---|---|---|
| `repo.check` | command that checks the repo | `nix flake check --keep-going` |
| `repo.format` | command that formats the repo | `nix fmt` |
| `commit.form` | commit messages must have the form `type(scope): text` | `false` |
| `commit.plain` | special characters are refused in markdown and commit messages | `false` |
| `forge.url` | address of the forge that the token files belong to, not needed for your own pull requests on GitHub | none |
| `forge.token_file` | file with your token | none |
| `pr.others` | repo on GitHub where others open pull requests, if origin is elsewhere | none |
| `review.depth` | `low`, `medium`, `high`, `xhigh` or `max` | `medium` |
| `review.command` | command that runs the review in a container | none |
| `session.token_file` | file with the token that sessions use | none |
| `session.fork` | sessions push to a fork | `false` |
| `memory.project` | folder with Claude's files for a project | `.claude` |

`{repo}` stands for the name of the repo's folder. `repo`, `commit` and `review.depth` can also be
set for one project, in a `cortex.toml` in the folder of `memory.project`. cortex reads that file
from the default branch, as pushed.

## Git hooks

cortex has three hooks for git 2.54 or newer. They are not active after the installation.

| Hook | |
|---|---|
| `pre-commit` | formats the staged files, and checks markdown against `commit.plain` |
| `commit-msg` | checks the message against `commit.form` and `commit.plain` |
| `reference-transaction` | keeps sessions from changing the default branch and tags |

Each one is enabled in git's configuration:

```ini
[hook "cortex-pre-commit"]
  event = pre-commit
  command = /home/me/.nix-profile/libexec/cortex/pre-commit
```

## License

[MIT](LICENSE)
