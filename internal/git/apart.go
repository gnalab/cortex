// Git in a git dir of its own, where no setting or attribute hides a part of what git shows, or runs a program on it.
// https://git-scm.com/docs/gitrepository-layout#Documentation/gitrepository-layout.txt-objectsinfoalternates
package git

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"cortex/internal/process"
)

// core.bigFileThreshold: no file is too large to be shown as text
const largestSize = "9223372036854775807"

type Apart struct {
	*Repo
	Close func()
}

func (r *Repo) Apart() (*Apart, error) {
	objects, err := r.Git("rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return nil, err
	}
	format, err := r.Git("rev-parse", "--show-object-format")
	if err != nil {
		return nil, err
	}
	folder, err := os.MkdirTemp("", "cortex-apart-")
	if err != nil {
		return nil, err
	}
	a := &Apart{Close: process.Temporary(func() { os.RemoveAll(folder) })}
	env := append(withoutGitVariables(os.Environ()), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_ATTR_NOSYSTEM=1")
	// without templates, there is no info/attributes
	if _, err := (&Repo{Top: folder, env: env}).Git("init", "--quiet", "--bare", "--template=",
		"--object-format="+format, folder); err != nil {
		a.Close()
		return nil, err
	}
	a.Repo = &Repo{Top: folder, env: append(env, DirVariable+"="+folder)}
	steps := []func() error{
		func() error {
			return os.WriteFile(filepath.Join(folder, "objects", "info", "alternates"), []byte(objects+"\n"), 0o644)
		},
		func() error {
			// the parents that a shallow clone lacks
			path, err := r.GitPath("shallow")
			if err != nil {
				return err
			}
			shallow, err := os.ReadFile(path)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(folder, "shallow"), shallow, 0o644)
		},
		func() error {
			// the attributes of a tree, the index or a work tree count for nothing
			empty, err := a.emptyTree()
			a.Repo = a.WithVariable("GIT_ATTR_SOURCE", empty)
			return err
		},
		func() error {
			_, err := a.Git("config", "core.attributesFile", os.DevNull)
			return err
		},
		func() error {
			_, err := a.Git("config", "core.bigFileThreshold", largestSize)
			return err
		},
	}
	for _, step := range steps {
		if err := step(); err != nil {
			a.Close()
			return nil, err
		}
	}
	return a, nil
}

// in the repo itself, refs/replace and info/grafts can change what belongs to a range of commits
func (r *Repo) ApartWithRefs() (*Apart, error) {
	head, err := r.Git("rev-parse", "--verify", "HEAD")
	if err != nil {
		return nil, err
	}
	remotes, err := r.Git("for-each-ref", "--format=%(objectname) %(refname)", "refs/remotes")
	if err != nil {
		return nil, err
	}
	a, err := r.Apart()
	if err != nil {
		return nil, err
	}
	for name, content := range map[string]string{"HEAD": head, "packed-refs": remotes} {
		if err := os.WriteFile(filepath.Join(a.Top, name), []byte(strings.TrimPrefix(content+"\n", "\n")), 0o644); err != nil {
			a.Close()
			return nil, err
		}
	}
	return a, nil
}

func withoutGitVariables(env []string) []string {
	var kept []string
	for _, entry := range env {
		if !strings.HasPrefix(entry, "GIT_") {
			kept = append(kept, entry)
		}
	}
	return kept
}

// each of them is what a setting or an attribute could change otherwise
var ownDiff = []string{"--no-color", "--no-ext-diff", "--no-textconv", "--find-renames", "--src-prefix=a/",
	"--dst-prefix=b/", "--ignore-submodules=none", "--submodule=short"}

func (a *Apart) Diff(from, to string) (string, error) {
	return a.Git(append(append([]string{"diff"}, ownDiff...), "--patch", from, to)...)
}

func (a *Apart) Stat(from, to string) (string, error) {
	return a.Repo.Stat(from, to, ownDiff...)
}

func (a *Apart) ModeAndSize(tree, path string) (mode string, size int64, found bool, err error) {
	entry, err := a.Git("--literal-pathspecs", "ls-tree", "-l", "-z", tree, "--", path)
	fields := strings.Fields(strings.TrimSuffix(entry, "\x00"))
	if err != nil || len(fields) < 4 {
		return "", 0, false, err
	}
	size, err = strconv.ParseInt(fields[3], 10, 64)
	return fields[0], size, err == nil, err
}

// newest first
func (a *Apart) Commits(revisions string) ([]string, error) {
	list, err := a.Git("rev-list", revisions)
	return strings.Fields(list), err
}

func (a *Apart) Commit(hash string) (author, message string, err error) {
	// the commit itself, since git log re-encodes a message and cuts it at a NUL
	raw, err := a.Git("cat-file", "commit", hash)
	if err != nil {
		return "", "", err
	}
	headers, message, _ := strings.Cut(raw, "\n\n")
	for line := range strings.Lines(headers) {
		if found, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "author "); ok {
			// the time and the zone follow the mail
			if end := strings.LastIndex(found, ">"); end >= 0 {
				found = found[:end+1]
			}
			author = found
		}
	}
	return author, message, nil
}

// what git writes there gets no filter or conversion that a setting or an attribute would apply
func (a *Apart) WorkTree(folder, index string) *Repo {
	return a.WithVariable(WorkTreeVariable, folder).WithVariable(IndexVariable, index)
}

func (a *Apart) CheckOut(commit, folder, index string) error {
	_, err := a.WorkTree(folder, index).Git("read-tree", "--reset", "-u", commit)
	return err
}
