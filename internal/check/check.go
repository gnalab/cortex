// Package check runs a repo's checks and scans the unpushed commits for leaked keys.
package check

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/process"
	"cortex/internal/settings"
)

const (
	Name     = "check"
	Step     = "checks"
	keysStep = "keys"
)

const usage = "cortex check"

const help = "usage: " + usage + `

Runs the repo's checks and searches the unpushed commits for keys.
Ends with 1 if a check fails or a key is found.`

func Run(p *output.Printer, arguments []string) int {
	rest, helped, err := p.Parse(flag.NewFlagSet(Name, flag.ContinueOnError), arguments, help)
	if helped {
		return 0
	}
	if err != nil || len(rest) > 0 {
		p.Error(output.UsageError("check takes no arguments", usage))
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
		p.Warning(p.HomeAsTilde(memory.Folder) + " is not a git repository, so its " + settings.FileName + " isn't read")
	}
	RunCommand(p, repo, found.Repo.Check)
	if keys := scan(p, repo); len(keys) > 0 {
		if command := rewriteCommand(repo, keys); command != "" {
			p.Hint(command)
		}
	}
	return p.Code()
}

func head(p *output.Printer, repo *git.Repo) error {
	name, err := repo.Name()
	if err != nil {
		return err
	}
	branch, err := repo.BranchOrCommit()
	if err != nil {
		return err
	}
	p.Head(name, branch)
	return nil
}

func RunCommand(p *output.Printer, repo *git.Repo, command string) bool {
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
		step.Failed(fmt.Sprintf("%s exited with %d", p.HomeAsTilde(command), code))
		p.Raw(text)
		return false
	// also shown when it passes, so that a check can name what is due
	case !isNix:
		step.Ok(p.HomeAsTilde(command))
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

type key struct {
	Commit    string
	File      string
	StartLine int
	RuleID    string
}

var unpushed = []string{"HEAD", "--not", "--remotes", "--"}

func scan(p *output.Printer, repo *git.Repo) []key {
	if !repo.Exists("HEAD") {
		p.Skipped(keysStep, "no commits yet")
		return nil
	}
	keys, err := leakedKeys(repo)
	if len(keys) == 0 && err != nil {
		p.Failed(keysStep, "scan failed", output.Lines(err.Error())...)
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

// with an error, the keys found until then come along
func leakedKeys(repo *git.Repo) ([]key, error) {
	if repo.IsPartialClone() {
		// a git dir apart knows no remote, so the repo fetches what the search needs
		logs, err := logOptions(repo)
		if err != nil {
			return nil, err
		}
		for _, options := range logs {
			if _, err := repo.Git(append([]string{"log", "--patch", "--text", "--no-ext-diff", "--no-textconv",
				"--find-renames", "--output=" + os.DevNull}, options...)...); err != nil {
				return nil, err
			}
		}
	}
	// settings and attributes of the user and the repo can hide a part
	apart, err := repo.ApartWithRefs()
	if err != nil {
		return nil, err
	}
	defer apart.Close()
	logs, err := logOptions(apart.Repo)
	if err != nil {
		return nil, err
	}
	var keys []key
	named := map[key]bool{}
	for i, options := range logs {
		found, err := runGitleaks(apart, repo.Top, options)
		for _, key := range found {
			// the diff of a merge against another parent gives the same row again
			if i == 0 || !named[key] {
				keys = append(keys, key)
			}
			named[key] = true
		}
		if err != nil {
			return keys, err
		}
	}
	return keys, nil
}

func logOptions(repo *git.Repo) ([][]string, error) {
	list, err := repo.Git(append([]string{"log", "--min-parents=2", "--remerge-diff", "--raw", "--format=%x00%H %P"},
		unpushed...)...)
	var merges []string
	for _, merge := range git.SplitAtNUL(list) {
		commits, _, _ := strings.Cut(merge, "\n")
		// changed by hand, or with more than two parents, which git can't compare with a merge of its own
		if hashes := strings.Fields(commits); len(hashes) > 3 || strings.Contains(merge, "\n:") {
			merges = append(merges, hashes[0])
		}
	}
	logs := [][]string{append([]string{"--no-merges"}, unpushed...)}
	// in parts, since a command line has a limit
	for part := range slices.Chunk(merges, 1000) {
		logs = append(logs, append([]string{"--no-walk", "--diff-merges=separate"}, part...))
	}
	return logs, err
}

// After an error of git's, gitleaks stops reading and exits with 0 all the same. That git log failed, it only says at
// the level debug.
// https://github.com/gitleaks/gitleaks/blob/v8.30.1/sources/git.go
var unread = regexp.MustCompile(`(?m)^\S+ (?:(?:ERR|FTL) (.+)|DBG command aborted error="?([^"\n]*).*)$`)

func runGitleaks(apart *git.Apart, folder string, options []string) ([]key, error) {
	report := filepath.Join(apart.Top, "keys.json")
	command := []string{"gitleaks", "git", "--no-banner", "--redact", "--log-level", "debug",
		"--log-opts", strings.Join(options, " "),
		"--report-format", "json", "--report-path", report, "."}
	for i, word := range command {
		command[i] = process.Quote(word)
	}
	// gitleaks knows git's warnings that end nothing only in English
	env := process.Set(process.Set(apart.Env(), "NO_COLOR", "1"), "LC_ALL", "C")
	// gitleaks takes its own settings from the folder it runs in
	log, code, err := process.Command{Dir: folder, Env: env}.Shell(strings.Join(command, " "))
	if err != nil {
		return nil, err
	}
	// the next run may write none
	defer os.Remove(report)
	var keys []key
	content, err := os.ReadFile(report)
	if err == nil {
		err = json.Unmarshal(content, &keys)
	}
	if found := unread.FindStringSubmatch(log); found != nil {
		// the first one names the cause
		err = errors.New(found[1])
		if found[2] != "" {
			err = errors.New("git log: " + found[2])
		}
	} else if err != nil || code != 0 && len(keys) == 0 {
		err = fmt.Errorf("gitleaks exited with %d\n%s", code, log)
	}
	return keys, err
}

func rewriteCommand(repo *git.Repo, keys []key) string {
	apart, err := repo.ApartWithRefs()
	if err != nil {
		return ""
	}
	defer apart.Close()
	list, _ := apart.Git(append([]string{"rev-list", "--reverse"}, unpushed...)...)
	for commit := range strings.Lines(list) {
		commit = strings.TrimSuffix(commit, "\n")
		if !slices.ContainsFunc(keys, func(found key) bool { return found.Commit == commit }) {
			continue
		}
		from := commit + "~1"
		if !apart.Exists(from) {
			from = "--root"
		}
		return "git rebase -i " + from
	}
	// no unpushed commit holds one any more, as after a push during the search
	return ""
}
