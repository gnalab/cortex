// Package memory finds a project's memory and the state of it that counts.
package memory

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"cortex/internal/git"
)

type Memory struct {
	Folder string
	// nil for a plain folder
	Repo      *git.Repo
	InProject bool
}

func Find(folder string, project *git.Repo) (Memory, error) {
	folder = resolve(folder)
	top := resolve(project.Top)
	memory := Memory{
		Folder:    folder,
		InProject: git.Within(folder, top),
	}
	repo, err := git.Open(nearestExisting(folder))
	if errors.Is(err, git.ErrNotARepo) {
		return memory, nil
	}
	if err != nil {
		return memory, err
	}
	memory.Repo = repo
	return memory, nil
}

func (m Memory) SavedIn(repo *git.Repo) bool {
	return m.Repo != nil && m.Repo.Top == repo.Top
}

func (m Memory) savedRevision(branch string) string {
	if m.Repo == nil {
		return ""
	}
	if pushed := git.TrackingRef(branch); m.Repo.Exists(pushed) {
		return pushed
	}
	// a commit that nobody pushed counts only where nothing can be pushed
	if remotes, err := m.Repo.Git("remote"); err != nil || remotes != "" {
		return ""
	}
	return "HEAD"
}

// nil if the file isn't there; branch is the default branch of the memory's own remote
func (m Memory) File(name, branch string) ([]byte, string, error) {
	revision := m.savedRevision(branch)
	if revision == "" {
		return nil, "", nil
	}
	path, err := m.PathInRepo(name)
	if err != nil {
		return nil, "", err
	}
	content, found, err := m.Repo.File(revision, path)
	if !found {
		return nil, revision, err
	}
	return content, revision, err
}

func (m Memory) PathInRepo(name string) (string, error) {
	return filepath.Rel(resolve(m.Repo.Top), filepath.Join(m.Folder, name))
}

// absolute and with its links resolved, as git reports a repo's top folder
func resolve(path string) string {
	path, _ = filepath.Abs(path)
	start := nearestExisting(path)
	resolved, err := filepath.EvalSymlinks(start)
	if err != nil {
		return path
	}
	return filepath.Join(resolved, strings.TrimPrefix(path, start))
}

func nearestExisting(path string) string {
	for {
		if _, err := os.Stat(path); err == nil || path == filepath.Dir(path) {
			return path
		}
		path = filepath.Dir(path)
	}
}
