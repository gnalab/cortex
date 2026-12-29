// Package check runs a repo's checks and scans the unpushed commits for leaked keys.
package check

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/process"
	"cortex/internal/settings"
)

// The command's name, and those of its steps, as its rows name them.
const (
	Name     = "check"
	Step     = "checks"
	KeysStep = "keys"
)

// Run is cortex check in the current repo.
func Run(p *output.Printer, arguments []string) int {
	if len(arguments) > 0 {
		p.Error(output.UsageError("check takes no arguments", "cortex check"))
		return p.Code()
	}
	repo, err := git.Here()
	if err != nil {
		p.Error(err)
		return p.Code()
	}
	if err := Head(p, repo, ""); err != nil {
		p.Error(err)
		return p.Code()
	}
	found, memory, err := settings.ForRepo(repo)
	if err != nil {
		p.Error(err)
		return p.Code()
	}
	if memory.Repo == nil {
		p.Warning(p.Paths(memory.Folder) + " is not a git repository, so its " + settings.FileName + " isn't read")
	}
	Command(p, repo, found.Repo.Check)
	if keys, _ := Keys(p, repo); len(keys) > 0 {
		if rewrite := Rewrite(repo, keys); rewrite != "" {
			p.Hint(rewrite)
		}
	}
	return p.Code()
}

// Head is the first line of a command in a repo: the repo, its branch, and where it goes, if anywhere.
func Head(p *output.Printer, repo *git.Repo, to string) error {
	name, err := repo.Name()
	if err != nil {
		return err
	}
	branch, err := repo.Branch()
	if err != nil {
		return err
	}
	if to != "" {
		branch += " -> " + to
	}
	p.Head(name, branch)
	return nil
}

// Command runs the repo's check and shows the result: the checks that pass are counted where the output is Nix's,
// and each failed one is named below the row with its reasons; another command's output follows its row as it is,
// also when it passes, so a check can name what is due. It returns whether a check ran, and whether nothing failed.
func Command(p *output.Printer, repo *git.Repo, command string) (ran, passed bool) {
	if settings.WithoutFlake(command, repo.Top) {
		p.Skipped(Step, "no "+settings.FlakeFile)
		return false, true
	}
	step := p.Start(Step, "")
	text, code, err := process.Command{Dir: repo.Top, Env: repo.Env()}.Shell(command)
	if err != nil {
		step.End()
		p.Error(err)
		return true, false
	}
	results, isNix := parseNix(text)
	passing := 0
	var failing []*result
	for _, result := range results {
		if result.failed {
			failing = append(failing, result)
		} else {
			passing++
		}
	}
	switch {
	case code != 0 && len(failing) == 0:
		step.Failed(fmt.Sprintf("%s exited with %d", p.Paths(command), code))
		p.Raw(text)
		return true, false
	case !isNix:
		step.Ok(p.Paths(command))
		p.Raw(text)
		return true, true
	case len(failing) == 0:
		step.Ok(fmt.Sprintf("%d passed", passing))
		return true, true
	}
	step.Failed(fmt.Sprintf("%d failed, %d passed", len(failing), passing))
	for _, result := range failing {
		p.Line(result.name)
		for _, detail := range result.details {
			p.Detail(detail)
		}
	}
	return true, false
}

// Key is a key gitleaks found, with the commit and the file it is in.
type Key struct {
	Commit    string
	File      string
	StartLine int
	RuleID    string
}

// Keys looks for keys in the commits that aren't on a remote yet, also in files a later commit deleted. It returns the
// keys, and whether there were none and the scan worked.
func Keys(p *output.Printer, repo *git.Repo) ([]Key, bool) {
	if !repo.Exists("HEAD") {
		p.Skipped(KeysStep, "no commits yet")
		return nil, true
	}
	report, err := os.CreateTemp("", "cortex-keys-*.json")
	if err != nil {
		p.Error(err)
		return nil, false
	}
	report.Close()
	defer process.Temporary(func() { os.Remove(report.Name()) })()
	// the range comes first: "--not --remotes HEAD" would scan nothing
	_, scanErr := process.Command{Dir: repo.Top, Env: repo.Env()}.Output("gitleaks", "git",
		"--no-banner", "--no-color", "--redact", "--log-opts=HEAD --not --remotes",
		"--report-format", "json", "--report-path", report.Name(), ".")
	content, err := os.ReadFile(report.Name())
	var keys []Key
	if err == nil {
		err = json.Unmarshal(content, &keys)
	}
	if len(keys) == 0 && scanErr != nil {
		err = scanErr
	}
	if err != nil {
		p.Failed(KeysStep, "scan failed", err.Error())
		return nil, false
	}
	if len(keys) == 0 {
		p.Ok(KeysStep, "no leaks found")
		return nil, true
	}
	var details []string
	for _, key := range keys {
		details = append(details, fmt.Sprintf("%.7s %s:%d  %s", key.Commit, key.File, key.StartLine, key.RuleID))
	}
	p.Failed(KeysStep, output.Count(len(keys), "leak")+" found", details...)
	return keys, false
}

// Rewrite is the command that takes keys out of the unpushed commits, from the earliest that holds one; empty if none
// of them holds one. The rows of the keys name their commits.
func Rewrite(repo *git.Repo, keys []Key) string {
	list, _ := repo.Git("rev-list", "--reverse", "HEAD", "--not", "--remotes")
	for commit := range strings.Lines(list) {
		commit = strings.TrimSuffix(commit, "\n")
		if !slices.ContainsFunc(keys, func(key Key) bool { return key.Commit == commit }) {
			continue
		}
		from := commit + "~1"
		if !repo.Exists(from) {
			from = "--root"
		}
		return "git rebase -i " + from
	}
	return ""
}
