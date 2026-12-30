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
	keysStep = "keys"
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
	if err := head(p, repo); err != nil {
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
	if keys := scan(p, repo); len(keys) > 0 {
		if command := rewrite(repo, keys); command != "" {
			p.Hint(command)
		}
	}
	return p.Code()
}

// head is the first line: the repo and its branch.
func head(p *output.Printer, repo *git.Repo) error {
	name, err := repo.Name()
	if err != nil {
		return err
	}
	branch, err := repo.Branch()
	if err != nil {
		return err
	}
	p.Head(name, branch)
	return nil
}

// Command runs the repo's check and shows the result: the checks that pass are counted where the output is Nix's,
// and each failed one is named below the row with its reasons; another command's output follows its row as it is,
// also when it passes, so a check can name what is due. It returns whether nothing failed.
func Command(p *output.Printer, repo *git.Repo, command string) bool {
	if settings.WithoutFlake(command, repo.Top) {
		p.Skipped(Step, "no "+settings.FlakeFile)
		return true
	}
	step := p.Start(Step, "")
	text, code, err := process.Command{Dir: repo.Top, Env: repo.Env()}.Shell(command)
	if err != nil {
		step.End()
		p.Error(err)
		return false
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
		return false
	case !isNix:
		step.Ok(p.Paths(command))
		p.Raw(text)
		return true
	case len(failing) == 0:
		step.Ok(fmt.Sprintf("%d passed", passing))
		return true
	}
	step.Failed(fmt.Sprintf("%d failed, %d passed", len(failing), passing))
	for _, result := range failing {
		p.Line(result.name)
		for _, detail := range result.details {
			p.Detail(detail)
		}
	}
	return false
}

// key is a key gitleaks found, with the commit and the file it is in.
type key struct {
	Commit    string
	File      string
	StartLine int
	RuleID    string
}

// scan looks for keys in the commits that aren't on a remote yet, also in files a later commit deleted, and returns them.
func scan(p *output.Printer, repo *git.Repo) []key {
	if !repo.Exists("HEAD") {
		p.Skipped(keysStep, "no commits yet")
		return nil
	}
	report, err := os.CreateTemp("", "cortex-keys-*.json")
	if err != nil {
		p.Error(err)
		return nil
	}
	report.Close()
	defer process.Temporary(func() { os.Remove(report.Name()) })()
	// the range comes first: "--not --remotes HEAD" would scan nothing
	_, scanErr := process.Command{Dir: repo.Top, Env: repo.Env()}.Output("gitleaks", "git",
		"--no-banner", "--no-color", "--redact", "--log-opts=HEAD --not --remotes",
		"--report-format", "json", "--report-path", report.Name(), ".")
	content, err := os.ReadFile(report.Name())
	var keys []key
	if err == nil {
		err = json.Unmarshal(content, &keys)
	}
	if len(keys) == 0 && scanErr != nil {
		err = scanErr
	}
	if err != nil {
		p.Failed(keysStep, "scan failed", err.Error())
		return nil
	}
	if len(keys) == 0 {
		p.Ok(keysStep, "no leaks found")
		return nil
	}
	var details []string
	for _, key := range keys {
		details = append(details, fmt.Sprintf("%.7s %s:%d  %s", key.Commit, key.File, key.StartLine, key.RuleID))
	}
	p.Failed(keysStep, output.Count(len(keys), "leak")+" found", details...)
	return keys
}

// rewrite is the command that takes keys out of the unpushed commits, from the earliest that holds one; empty if none
// of them holds one. The rows of the keys name their commits.
func rewrite(repo *git.Repo, keys []key) string {
	list, _ := repo.Git("rev-list", "--reverse", "HEAD", "--not", "--remotes")
	for commit := range strings.Lines(list) {
		commit = strings.TrimSuffix(commit, "\n")
		if !slices.ContainsFunc(keys, func(found key) bool { return found.Commit == commit }) {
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
