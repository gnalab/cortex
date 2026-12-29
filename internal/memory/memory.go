// Package memory finds a project's memory, the repo it lies in, and the state of it that counts.
package memory

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"cortex/internal/claude"
	"cortex/internal/git"
)

// Memory is the folder of a project's memory and the repo it lies in; Repo is nil for a plain folder.
type Memory struct {
	Folder string
	Repo   *git.Repo
	// Own is the repo's own .claude, which needs no saving of its own.
	Own bool
	// Inside tells whether the folder lies in the work tree of the project's repo.
	Inside bool
}

// Find locates the memory at folder for the project's repo.
func Find(folder string, project *git.Repo) (Memory, error) {
	folder = resolve(folder)
	top := resolve(project.Top)
	memory := Memory{
		Folder: folder,
		Own:    folder == filepath.Join(top, claude.ProjectMemory),
		Inside: git.Within(folder, top),
	}
	repo, err := git.Open(existing(folder))
	if errors.Is(err, git.ErrNotARepo) {
		return memory, nil
	}
	if err != nil {
		return memory, err
	}
	memory.Repo = repo
	return memory, nil
}

// Saved is the revision whose state counts: dev if the repo has it, otherwise Pushed. It is empty if nothing is
// saved yet.
func (m Memory) Saved(dev string) string {
	if m.Repo == nil {
		return ""
	}
	if branch := "refs/heads/" + dev; m.Repo.Exists(branch) {
		return branch
	}
	return m.Pushed()
}

// Pushed is the state of the current branch as pushed: where it is pushed to, or else its upstream branch; without a
// remote, the last commit. It is empty if nothing is pushed yet.
func (m Memory) Pushed() string {
	if m.Repo == nil {
		return ""
	}
	if remotes, _ := m.Repo.Git("remote"); remotes != "" {
		for _, target := range []string{"@{push}", "@{upstream}"} {
			if pushed, err := m.Repo.Git("rev-parse", "--symbolic-full-name", target); err == nil && m.Repo.Exists(pushed) {
				return pushed
			}
		}
		return ""
	}
	if m.Repo.Exists("HEAD") {
		return "HEAD"
	}
	return ""
}

// File returns the content of a file in the memory as saved, and the revision it came from; nil if it isn't there.
func (m Memory) File(name, dev string) ([]byte, string, error) {
	revision := m.Saved(dev)
	if revision == "" {
		return nil, "", nil
	}
	path, err := m.Path(name)
	if err != nil {
		return nil, "", err
	}
	content, found, err := m.Repo.File(revision, path)
	if !found {
		return nil, revision, err
	}
	return content, revision, err
}

// Path is where the file of the memory lies in its repo, from the repo's top.
func (m Memory) Path(name string) (string, error) {
	return filepath.Rel(resolve(m.Repo.Top), filepath.Join(m.Folder, name))
}

// resolve makes a path absolute with its symbolic links resolved, as git reports a repo's top folder.
func resolve(path string) string {
	path, _ = filepath.Abs(path)
	start := existing(path)
	resolved, err := filepath.EvalSymlinks(start)
	if err != nil {
		return path
	}
	return filepath.Join(resolved, strings.TrimPrefix(path, start))
}

// existing is the path itself or its nearest folder that exists.
func existing(path string) string {
	for {
		if _, err := os.Stat(path); err == nil || path == filepath.Dir(path) {
			return path
		}
		path = filepath.Dir(path)
	}
}
