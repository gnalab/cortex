// Git apart from the owner's settings, for what someone else wrote and for the search for keys: a git dir of its own
// that reaches the repo's objects, where no config and no attributes of the user, the system or the repo count, so
// nothing hides a part of it or runs a program on it.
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

// largestSize is core.bigFileThreshold apart: no file is too large to be shown as text.
const largestSize = "9223372036854775807"

// Apart is git in a git dir of its own, with the repo's objects; Close removes it, and so does an interrupt.
type Apart struct {
	*Repo
	Close func()
}

// Apart makes the git dir apart for the repo.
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
	env := append(withoutGit(os.Environ()), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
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
			path, err := r.Path("shallow")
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
			a.Repo = a.With("GIT_ATTR_SOURCE", empty)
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

// ApartWithRefs is Apart with the repo's HEAD and remote-tracking branches, for a range of commits as they are: in the
// repo itself, refs/replace and info/grafts can change what belongs to it.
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

// withoutGit is env without any variable of git's, such as GIT_CONFIG_PARAMETERS or GIT_EXTERNAL_DIFF.
func withoutGit(env []string) []string {
	var kept []string
	for _, entry := range env {
		if !strings.HasPrefix(entry, "GIT_") {
			kept = append(kept, entry)
		}
	}
	return kept
}

// ownDiff is git's own form of a diff whatever the settings would make of it: no program of a driver, every
// submodule, renames found, names with the prefixes a/ and b/.
var ownDiff = []string{"--no-color", "--no-ext-diff", "--no-textconv", "--find-renames", "--src-prefix=a/",
	"--dst-prefix=b/", "--ignore-submodules=none", "--submodule=short"}

// Diff is the patch from one tree or commit to another, in git's own form.
func (a *Apart) Diff(from, to string) (string, error) {
	return a.Git(append(append([]string{"diff"}, ownDiff...), "--patch", from, to)...)
}

// Stat is git's summary of the change that Diff shows.
func (a *Apart) Stat(from, to string) (string, error) {
	return a.Repo.Stat(from, to, ownDiff...)
}

// File is the mode and the size of a file in a tree, and whether the tree has it.
func (a *Apart) File(tree, path string) (mode string, size int64, found bool, err error) {
	entry, err := a.Git("--literal-pathspecs", "ls-tree", "-l", "-z", tree, "--", path)
	fields := strings.Fields(strings.TrimSuffix(entry, "\x00"))
	if err != nil || len(fields) < 4 {
		return "", 0, false, err
	}
	size, err = strconv.ParseInt(fields[3], 10, 64)
	return fields[0], size, err == nil, err
}

// Commits are the commits of a range, newest first.
func (a *Apart) Commits(revisions string) ([]string, error) {
	list, err := a.Git("rev-list", revisions)
	return strings.Fields(list), err
}

// Commit is a commit's author, name and mail, and its message, as the commit holds them: neither re-encoded nor cut.
func (a *Apart) Commit(hash string) (author, message string, err error) {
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

// WorkTree is git apart for the work tree in folder and its index: what it writes there gets no filter or conversion
// that a setting or an attribute would apply.
func (a *Apart) WorkTree(folder, index string) *Repo {
	return a.With(WorkTreeVariable, folder).With(IndexVariable, index)
}

// CheckOut writes a commit's files into the work tree of a worktree and its index as the commit holds them.
func (a *Apart) CheckOut(commit, folder, index string) error {
	_, err := a.WorkTree(folder, index).Git("read-tree", "--reset", "-u", commit)
	return err
}
