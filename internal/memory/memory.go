// Package memory finds a project's memory, the repo it lies in, and the state of it that counts.
package memory

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"cortex/internal/git"
)

// Memory is the folder of a project's memory and the repo it lies in; Repo is nil for a plain folder.
type Memory struct {
	Folder string
	Repo   *git.Repo
	// Inside tells whether the folder lies in the work tree of the project's repo.
	Inside bool
}

// Find locates the memory at folder for the project's repo.
func Find(folder string, project *git.Repo) (Memory, error) {
	folder = resolve(folder)
	top := resolve(project.Top)
	memory := Memory{
		Folder: folder,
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

// In tells whether the memory is saved in repo, not in another one.
func (m Memory) In(repo *git.Repo) bool {
	return m.Repo != nil && m.Repo.Top == repo.Top
}

// saved is the revision whose state counts: origin's default branch as pushed; without any remote, the last commit.
// It is empty if that branch isn't there: a commit that nobody pushed counts only where nothing can be pushed.
func (m Memory) saved(branch string) string {
	if m.Repo == nil {
		return ""
	}
	if pushed := git.Tracking(branch); m.Repo.Exists(pushed) {
		return pushed
	}
	if remotes, err := m.Repo.Git("remote"); err != nil || remotes != "" {
		return ""
	}
	return "HEAD"
}

// File returns the content of a file in the memory as saved, and the revision it came from; nil if it isn't there.
// The branch is the default branch of the remote of the memory's repo.
func (m Memory) File(name, branch string) ([]byte, string, error) {
	revision := m.saved(branch)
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
