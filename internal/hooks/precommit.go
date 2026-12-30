// pre-commit: formats a copy of what is staged and takes back the files staged whole; refuses special characters in
// markdown with commit.plain, and instruction files where the memory lies elsewhere.
package hooks

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"cortex/internal/claude"
	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/process"
	"cortex/internal/settings"
)

// formatStep names the step of the formatter.
const formatStep = "format"

// What nix fmt says in a flake without a formatter.
const noFormatter = "does not provide attribute 'formatter."

func preCommit(p *output.Printer) int {
	repo, err := git.Here()
	if err != nil {
		p.Error(err)
		return 1
	}
	found, memory, err := settings.ForRepo(repo)
	mistake, err := settings.ProjectMistake(err)
	if err != nil {
		p.Error(err)
		return 1
	}
	// the commit may be the one that corrects it
	if mistake != nil {
		mistake.Warn(p)
	}
	// T is a file that became a link or the other way round
	changed, err := repo.Paths("diff", "--cached", "--name-only", "-z", "--no-renames", "--diff-filter=AMT")
	if err != nil {
		p.Error(err)
		return 1
	}
	if !memory.Inside {
		for _, path := range changed {
			if claude.IsInstructionFile(path) {
				p.Error(output.CommandProblem(path+" belongs in the memory, "+memory.Folder,
					git.Shown("restore", "--staged", path)))
			}
		}
		if p.Code() != 0 {
			return p.Code()
		}
	}
	// a mistake hides which formatter is the project's
	if mistake == nil {
		if err := format(p, repo, found.Repo.Format, changed); err != nil {
			p.Error(err)
			return 1
		}
	}
	if p.Code() == 0 && found.Commit.Plain {
		plainMarkdown(p, repo)
	}
	return p.Code()
}

// format runs the formatter in a copy of the commit's index and takes back what it changed in the paths the commit changes.
func format(p *output.Printer, repo *git.Repo, formatter string, changed []string) error {
	if len(changed) == 0 {
		return nil
	}
	staged, formatted, err := formatIndexCopy(p, repo, formatter, changed)
	if err != nil {
		return err
	}
	defer process.Temporary(func() { os.RemoveAll(staged) })()
	if len(formatted) == 0 {
		return nil
	}
	return takeBack(p, repo, staged, formatted)
}

// formatIndexCopy runs the formatter in a copy of the index that repo uses, and returns the copy and the paths of
// changed that the formatter changed there. Nothing in the copy reaches the repo; the caller removes the copy.
func formatIndexCopy(p *output.Printer, repo *git.Repo, formatter string, changed []string) (string, []string, error) {
	staged, err := os.MkdirTemp("", "cortex-format-")
	if err != nil {
		return "", nil, err
	}
	formatted, err := formatCopy(p, repo, staged, formatter, changed)
	if err != nil {
		os.RemoveAll(staged)
		return "", nil, err
	}
	return staged, formatted, nil
}

func formatCopy(p *output.Printer, repo *git.Repo, staged, formatter string, changed []string) ([]string, error) {
	if _, err := repo.Git("checkout-index", "--all", "--prefix="+staged+"/"); err != nil {
		return nil, err
	}
	// a formatter could write through a link to a file outside the copy
	if err := removeLinksOut(staged); err != nil {
		return nil, err
	}
	if settings.WithoutFlake(formatter, staged) {
		p.Skipped(formatStep, "no "+settings.FlakeFile)
		return nil, nil
	}
	// nothing in the copy may reach the commit's index or repo
	alone := process.Command{Dir: staged, Env: git.WithoutRepo(os.Environ())}
	for _, step := range [][]string{{"init", "--quiet"}, {"add", "--all", "--force"}} {
		if _, err := alone.Output("git", step...); err != nil {
			return nil, err
		}
	}
	before, err := alone.Output("git", "write-tree")
	if err != nil {
		return nil, err
	}
	text, code, err := alone.Shell(formatter)
	if err != nil {
		return nil, err
	}
	if code != 0 && formatter == settings.DefaultFormat && strings.Contains(text, noFormatter) {
		p.Skipped(formatStep, "no formatter in "+settings.FlakeFile)
		return nil, nil
	}
	if code != 0 {
		p.Raw(text)
		return nil, fmt.Errorf("%s exited with %d", formatter, code)
	}
	if _, err := alone.Output("git", "add", "--all", "--force"); err != nil {
		return nil, err
	}
	list, err := alone.Output("git", "diff", "--cached", "--name-only", "-z", "--no-renames", strings.TrimSpace(before))
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(git.Split(list), func(path string) bool { return !slices.Contains(changed, path) }), nil
}

// removeLinksOut removes each link that doesn't end in the folder, followed through every further link.
func removeLinksOut(folder string) error {
	top, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return err
	}
	return filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.Type()&fs.ModeSymlink == 0 {
			return err
		}
		if target, err := filepath.EvalSymlinks(path); err == nil && git.Within(target, top) {
			return nil
		}
		return os.Remove(path)
	})
}

// takeBack writes the formatted regular files into the work tree and the commit's index. A file with changes left out
// of the commit stays as it is. In a commit of named files, git takes them from the work tree, so the commit stops there.
func takeBack(p *output.Printer, repo *git.Repo, staged string, formatted []string) error {
	partial, err := repo.Paths("diff", "--name-only", "-z", "--no-renames")
	if err != nil {
		return err
	}
	named, err := namedFiles(repo)
	if err != nil {
		return err
	}
	var whole []string
	for _, path := range formatted {
		if slices.Contains(partial, path) {
			p.Skipped(formatStep, path+" has unstaged changes")
			continue
		}
		// a link in the work tree would take the text outside the repo
		if info, err := os.Lstat(filepath.Join(repo.Top, path)); err != nil || !info.Mode().IsRegular() {
			continue
		}
		content, err := os.ReadFile(filepath.Join(staged, path))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(repo.Top, path), content, 0o644); err != nil {
			return err
		}
		whole = append(whole, path)
	}
	if len(whole) == 0 {
		return nil
	}
	if named {
		return errors.New("formatted " + strings.Join(whole, ", ") + ", commit again")
	}
	_, err = repo.Git(append([]string{"update-index", "--"}, whole...)...)
	return err
}

// namedFiles tells whether the commit is one of files named on the command line, whose index is neither the repo's own
// nor its lock, which -a and -i use.
func namedFiles(repo *git.Repo) (bool, error) {
	index := os.Getenv(git.IndexVariable)
	if index == "" {
		return false, nil
	}
	if !filepath.IsAbs(index) {
		here, err := os.Getwd()
		if err != nil {
			return false, err
		}
		index = filepath.Join(here, index)
	}
	own, err := repo.Index()
	if err != nil {
		return false, err
	}
	own = resolved(own)
	index = resolved(index)
	return index != own && index != own+".lock", nil
}

// resolved resolves the symbolic links in the folders of a path.
func resolved(path string) string {
	folder, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return path
	}
	return filepath.Join(folder, filepath.Base(path))
}

var hunk = regexp.MustCompile(`^@@ -\S+ \+(\d+)`)

// plainMarkdown refuses special characters in the lines of markdown the commit adds.
func plainMarkdown(p *output.Printer, repo *git.Repo) {
	diff, err := repo.Git("diff", "--cached", "--unified=0", "--no-color", "--no-ext-diff", "--no-renames", "--", "*.md")
	if err != nil {
		p.Error(err)
		return
	}
	file, line, header := "", 0, false
	for text := range strings.Lines(diff) {
		text = strings.TrimSuffix(text, "\n")
		switch {
		case strings.HasPrefix(text, "diff --git "):
			header = true
		case header && strings.HasPrefix(text, "+++ "):
			file = strings.TrimPrefix(strings.TrimPrefix(text, "+++ "), "b/")
		case hunk.MatchString(text):
			line, _ = strconv.Atoi(hunk.FindStringSubmatch(text)[1])
			header = false
		case !header && strings.HasPrefix(text, "+"):
			if problem := special(text[1:]); problem != "" {
				p.Error(fmt.Errorf("%s:%d: %s", file, line, problem))
			}
			line++
		}
	}
}
