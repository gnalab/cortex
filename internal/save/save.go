// Package save is cortex save: a memory with a repo of its own is checked, committed and pushed after a question.
package save

import (
	"errors"
	"flag"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"cortex/internal/check"
	"cortex/internal/claude"
	"cortex/internal/git"
	"cortex/internal/memory"
	"cortex/internal/output"
	"cortex/internal/process"
	"cortex/internal/settings"
	"cortex/internal/way"
)

const message = "chore: save"

// What save stages: every file but those in an exchange/ folder, which are for one session only.

// The command's name, and that of its commit step as its rows name it.
const (
	Name       = "save"
	commitStep = "commit"
)

var (
	paths = []string{"--", ".", ":(exclude,glob)**/" + claude.Exchange + "/**"}
	stage = append([]string{"add", "--all"}, paths...)
)

// Run is cortex save in the current repo.
func Run(p *output.Printer, arguments []string) int {
	options := flag.NewFlagSet(Name, flag.ContinueOnError)
	options.SetOutput(io.Discard)
	yes := options.Bool("yes", false, "")
	dryRun := options.Bool("dry-run", false, "")
	if rest, err := way.Parse(options, arguments); err != nil || len(rest) > 0 {
		p.Error(output.UsageError("save takes no arguments but --yes and --dry-run", "cortex save [--yes] [--dry-run]"))
		return p.Code()
	}
	repo, err := git.Here()
	if err != nil {
		p.Error(err)
		return p.Code()
	}
	_, found, err := settings.ForRepo(repo)
	if err != nil {
		p.Error(err)
		return p.Code()
	}
	if found.Own {
		if err := check.Head(p, repo, pushedTo(repo)); err != nil {
			p.Error(err)
			return p.Code()
		}
		p.Skipped(commitStep, "the memory is the repo's own .claude")
		return p.Code()
	}
	if found.Repo == nil {
		p.Head(p.Paths(found.Folder), "")
		p.Skipped(commitStep, p.Paths(found.Folder)+" is not a git repository")
		return p.Code()
	}
	(&saving{p: p, repo: found.Repo, project: found, yes: *yes, dryRun: *dryRun}).run()
	return p.Code()
}

type saving struct {
	p    *output.Printer
	repo *git.Repo
	// project is the memory of the project save was run in, which lies in repo.
	project     memory.Memory
	yes, dryRun bool
}

func (s *saving) run() {
	found, _, err := settings.ForRepo(s.repo)
	if err != nil {
		s.p.Error(err)
		return
	}
	upstream := pushedTo(s.repo)
	if err := check.Head(s.p, s.repo, upstream); err != nil {
		s.p.Error(err)
		return
	}
	index := s.repo
	if s.dryRun {
		var scratch string
		if index, scratch, err = s.scratchIndex(); err != nil {
			s.p.Error(err)
			return
		}
		defer process.Temporary(func() { os.Remove(scratch) })()
	}
	// staged first, so that a check of what git tracks sees new files; a failed check leaves them staged
	if _, err := index.Git(stage...); err != nil {
		s.p.Error(err)
		return
	}
	ran, passed := check.Command(s.p, s.repo, found.Repo.Check)
	if !passed {
		return
	}
	if s.dryRun && ran {
		if err := s.unchecked(); err != nil {
			s.p.Error(err)
			return
		}
	}
	files, err := index.Git("diff", "--cached", "--name-status", "--no-renames")
	if err != nil {
		s.p.Error(err)
		return
	}
	pushed := upstream != ""
	unpushed := s.unpushed(pushed)
	if files == "" && unpushed == "" {
		s.p.Skipped(commitStep, "nothing to commit")
		return
	}
	for _, list := range []struct{ noun, after, lines string }{{"unpushed commit", "", unpushed}, {"file", " changed", files}} {
		if list.lines != "" {
			s.p.Line(output.Count(strings.Count(list.lines, "\n")+1, list.noun) + list.after)
			for line := range strings.Lines(list.lines) {
				s.p.Detail(strings.Replace(strings.TrimSuffix(line, "\n"), "\t", " ", 1))
			}
		}
	}
	// what the push would change, also on a dev that has commits not pushed yet
	saved := memory.Memory{Repo: s.repo}.Pushed()
	file, err := settings.ProjectFile(s.project, s.repo)
	if err != nil {
		s.p.Error(err)
		return
	}
	if err := settings.ShowWidening(s.p, index, file, saved, ""); err != nil {
		s.p.Error(err)
		return
	}
	committed := files != ""
	if s.dryRun {
		s.p.Command(git.Shown(stage...))
		if committed {
			s.p.Command(git.Shown("commit", "-m", message))
		}
		if pushed {
			s.p.Command(git.Shown("push"))
		} else {
			s.p.Skipped(way.PushStep, noUpstream)
		}
		return
	}
	if committed {
		if _, err := s.repo.Git("commit", "--quiet", "-m", message); err != nil {
			s.p.Error(err)
			return
		}
		s.p.Ok(commitStep, message)
	}
	if keys, ok := check.Keys(s.p, s.repo); !ok {
		s.keysFound(keys, committed)
		return
	}
	if !pushed {
		s.p.Skipped(way.PushStep, noUpstream)
		return
	}
	if !s.yes && !s.p.Ask("Push to "+upstream) {
		return
	}
	if _, err := s.repo.Git("push", "--quiet"); err != nil {
		s.p.Error(err)
		return
	}
	s.p.Ok(way.PushStep, upstream)
}

// noUpstream is why save doesn't push.
const noUpstream = "no upstream branch"

// pushedTo is where the branch checked out is pushed to, as git names it, such as origin/main; empty if nowhere.
func pushedTo(repo *git.Repo) string {
	name, err := repo.Git("rev-parse", "--abbrev-ref", "@{push}")
	if err != nil {
		return ""
	}
	return name
}

// unchecked names the new files that a dry run would stage, which the check didn't see.
func (s *saving) unchecked() error {
	files, err := s.repo.Paths(append([]string{"ls-files", "-z", "--others", "--exclude-standard"}, paths...)...)
	if err != nil || len(files) == 0 {
		return err
	}
	s.p.Warning("the checks don't see new files in a dry run:", files...)
	return nil
}

// unpushed lists the commits that aren't where the branch is pushed to, if it is pushed anywhere.
func (s *saving) unpushed(pushed bool) string {
	if !pushed {
		return ""
	}
	commits, _ := s.repo.Git("log", "--format=%h %s", "@{push}..HEAD")
	return commits
}

// keysFound undoes save's own commit and leaves the files as they are, so that a key doesn't stay in the history, and
// names the command that takes them out of earlier commits that aren't pushed, if any holds one.
func (s *saving) keysFound(keys []check.Key, committed bool) {
	own := ""
	if committed {
		own, _ = s.repo.Git("rev-parse", "HEAD")
		undo := []string{"reset", "--quiet", "--soft", "HEAD~1"}
		if !s.repo.Exists("HEAD~1") {
			undo = []string{"update-ref", "-d", "HEAD"}
		}
		if _, err := s.repo.Git(undo...); err != nil {
			s.p.Error(err)
			return
		}
		s.p.Warning("commit undone; the files are unchanged")
	}
	earlier := slices.DeleteFunc(slices.Clone(keys), func(key check.Key) bool { return key.Commit == own })
	if rewrite := check.Rewrite(s.repo, earlier); rewrite != "" {
		s.p.Hint(rewrite)
	}
}

// scratchIndex is the repo with a copy of its index, so that --dry-run can stage without changing it, and the copy.
// Without an index of its own the copy doesn't exist either, since git starts from an empty index only where there
// is no file.
func (s *saving) scratchIndex() (*git.Repo, string, error) {
	own, err := s.repo.Index()
	if err != nil {
		return nil, "", err
	}
	scratch, err := os.CreateTemp("", "cortex-index-")
	if err != nil {
		return nil, "", err
	}
	defer scratch.Close()
	if err := copyIndex(own, scratch); err != nil {
		os.Remove(scratch.Name())
		return nil, "", err
	}
	return s.repo.WithIndex(scratch.Name()), scratch.Name(), nil
}

// copyIndex copies the index into scratch, or removes scratch if there is no index.
func copyIndex(own string, scratch *os.File) error {
	content, err := os.ReadFile(own)
	if errors.Is(err, fs.ErrNotExist) {
		return os.Remove(scratch.Name())
	}
	if err != nil {
		return err
	}
	if _, err := scratch.Write(content); err != nil {
		return err
	}
	// git trusts an entry's stat data if the index is newer than the file, so the copy keeps the index's time
	stat, err := os.Stat(own)
	if err != nil {
		return err
	}
	return os.Chtimes(scratch.Name(), stat.ModTime(), stat.ModTime())
}
