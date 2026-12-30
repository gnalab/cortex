// A pull request of someone else: shown as it is, with what in it runs or hides, then merged and checked after the yes.
package pr

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"cortex/internal/forge"
	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/settings"
	"cortex/internal/way"
)

// commits shows each commit of the hashes with its author and whole message as the commit holds them, since a line
// below the subject, such as Fixes #n, acts on GitHub once the target branch has it, and git would re-encode or cut
// what it shows.
func (m *proposing) commits(apart *git.Apart, hashes []string) error {
	for _, hash := range hashes {
		author, message, err := apart.Commit(hash)
		if err != nil {
			return err
		}
		lines := strings.Split(strings.TrimRight(message, "\n"), "\n")
		m.P.Line(git.Short(hash) + " " + lines[0])
		m.P.Detail("Author: " + author)
		body := lines[1:]
		for len(body) > 0 && body[0] == "" {
			body = body[1:]
		}
		for _, line := range body {
			m.P.Detail(line)
		}
	}
	return nil
}

// warnings names what in the change runs with the owner's rights, or hides: lines with hidden characters, files
// that become executable, the flake and its lock, which the checks run and use, and what runs on the owner's runners.
func (m *proposing) warnings(changed []output.Changed) {
	for _, file := range changed {
		for _, line := range file.Hidden {
			m.P.Warning(fmt.Sprintf("%s:%d has hidden characters, shown as escapes", file.Path, line))
		}
	}
	for _, file := range changed {
		if file.Executable {
			m.P.Warning(file.Path + " becomes executable")
		}
	}
	for _, file := range changed {
		switch {
		case file.Path == settings.FlakeFile:
			m.P.Warning(file.Path + " changes, which the checks run")
		case file.Path == settings.FlakeLockFile:
			m.P.Warning(file.Path + " changes, which the checks use")
		case slices.ContainsFunc(forge.WorkflowFolders, func(folder string) bool {
			return strings.HasPrefix(file.Path, folder)
		}):
			m.P.Warning(file.Path + " changes, which runs on your runner")
		}
	}
}

// theirs is a pull request of someone else, merged on top of the target branch but not committed yet.
type theirs struct {
	forge.PullRequest
	// tree is what the merge holds, and apart shows it and writes its files.
	tree  string
	apart *git.Apart
}

// stranger brings in a pull request of someone else: its commits stay as they are, below a merge that goes out like a
// branch. Nothing of it runs before the owner has seen it and said yes.
func (m *proposing) stranger(name string, number int) error {
	switch {
	case m.session:
		return way.NotInSession("cortex pr " + name)
	case m.Repo.Exists("refs/heads/" + name):
		return errors.New(name + " is both a branch and a pull request number")
	case m.Settings.PR.Others == "":
		return errors.New("a number needs pr.others, the forge where others open pull requests")
	case !m.P.Asks && !m.dryRun:
		return fmt.Errorf("#%d needs a terminal, for the question and the editor", number)
	}
	others, err := forge.NewGitHub(m.Settings.PR.Others)
	if err != nil {
		return err
	}
	if err := m.connect(); err != nil {
		return err
	}
	pull, err := m.merged(others, number)
	if err != nil {
		return err
	}
	// what it shows comes from git apart from the owner's settings and the repo's attributes, which could hide a part
	if pull.apart, err = m.Repo.Apart(); err != nil {
		return err
	}
	defer pull.apart.Close()
	s := &sending{branch: "pr-" + name, theirs: pull.Head.SHA}
	if err := m.find(s); err != nil {
		return err
	}
	if err := m.show(pull); err != nil {
		return err
	}
	if err := m.replaceable(s, number); err != nil {
		return err
	}
	var commands []string
	if m.dryRun {
		m.noRequest()
		commands = append(m.mergeShown(pull), m.pushShown(s))
		commands = append(commands, m.request(s)...)
	}
	if !m.Confirm("Run checks and "+m.action(s), commands, false, m.dryRun) {
		return nil
	}
	s.words = message{title: titled(pull.Title, number)}
	if s.open != nil {
		s.words = openMessage(s.open)
	}
	written := false
	if s.words, written, err = m.edited(s.words); err != nil || !written {
		return err
	}
	if s.commit, err = m.mergeCommit(s, pull); err != nil {
		return err
	}
	at, remove, err := m.WorktreeApart(s.commit, pull.apart)
	if err != nil {
		return err
	}
	defer remove()
	if !m.Check(at, m.onto) {
		return nil
	}
	return m.send(s)
}

// titled is the title of someone else's pull request with its number on GitHub, as the merge starts out.
func titled(title string, number int) string {
	return fmt.Sprintf("%s (%s)", title, forge.Reference(number))
}

// merged reads and fetches a pull request, and merges it on top of the target branch.
func (m *proposing) merged(others forge.GitHub, number int) (theirs, error) {
	var none theirs
	pull, err := others.Pull(number)
	if err != nil {
		return none, err
	}
	if _, err := m.Repo.Git("fetch", "--quiet", others.Address(), forge.PullRef(number)); err != nil {
		return none, err
	}
	if fetched, _ := m.Repo.Resolved("FETCH_HEAD"); fetched != pull.Head.SHA {
		return none, fmt.Errorf("#%d changed while it was fetched", number)
	}
	if _, err := m.Repo.Git("merge-base", m.onto, pull.Head.SHA); err != nil {
		return none, fmt.Errorf("#%d and %s have unrelated histories", number, m.Name(m.target))
	}
	if _, err := m.count(fmt.Sprintf("#%d", number), pull.Head.SHA); err != nil {
		return none, err
	}
	merged, err := m.Repo.Git("merge-tree", "--write-tree", "--name-only", m.onto, pull.Head.SHA)
	if err != nil {
		// the tree, the files in conflict, then after an empty line git's messages
		files, _, _ := strings.Cut(merged, "\n\n")
		lines := strings.Split(files, "\n")
		if len(lines) < 2 {
			return none, err
		}
		return none, fmt.Errorf("#%d conflicts with %s in %s", number, m.target, strings.Join(lines[1:], ", "))
	}
	return theirs{PullRequest: pull, tree: strings.SplitN(merged, "\n", 2)[0]}, nil
}

// show shows the whole change before anything of it runs: its commits, its files, and warnings of what runs or hides.
func (m *proposing) show(pull theirs) error {
	repo, err := m.Repo.Name()
	if err != nil {
		return err
	}
	hashes, err := pull.apart.Commits(m.onto + ".." + pull.Head.SHA)
	if err != nil {
		return err
	}
	link := m.P.Link(fmt.Sprintf("#%d", pull.Number), pull.URL)
	m.P.Head(repo, fmt.Sprintf("%s by @%s -> %s, %s", link, pull.User.Login, m.target,
		output.Count(len(hashes), "commit")), pull.Title)
	if err := m.commits(pull.apart, hashes); err != nil {
		return err
	}
	stat, err := pull.apart.Stat(m.onto, pull.tree)
	if err != nil {
		return err
	}
	m.P.Line(stat)
	changed, binaries, err := m.files(pull)
	if err != nil {
		return err
	}
	if pull.State != "open" {
		m.P.Warning(fmt.Sprintf("pull request #%d is %s", pull.Number, pull.State))
	}
	m.warnings(changed)
	if err := m.project(pull.apart.Repo, pull.tree, fmt.Sprintf("#%d", pull.Number)); err != nil {
		return err
	}
	if err := m.widening(pull.apart.Repo, m.onto, pull.tree); err != nil {
		return err
	}
	if binaries > 0 {
		// someone else wrote it, and the checks run it with the owner's rights
		it := "it"
		if binaries > 1 {
			it = "them"
		}
		m.P.Warning(fmt.Sprintf("%s not shown; the checks may run %s", output.Count(binaries, "binary file"), it))
	}
	return nil
}

// files shows the change file by file, a binary one with the command that shows its content, and counts those.
func (m *proposing) files(pull theirs) ([]output.Changed, int, error) {
	change, err := pull.apart.Diff(m.onto, pull.tree)
	if err != nil {
		return nil, 0, err
	}
	binaries := 0
	var failed error
	changed := m.P.Diff(change, func(path string, created bool) (string, string) {
		mode, size, found, err := pull.apart.File(pull.tree, path)
		if err != nil || !found {
			failed = errors.Join(failed, err)
			return "", ""
		}
		binaries++
		state, executable := "changed", "not executable"
		if created {
			state = "new"
		}
		if mode == git.ExecutableMode {
			executable = "executable"
		}
		return fmt.Sprintf("binary, %s, %s, %s", output.Size(size), state, executable),
			git.Shown("show", pull.Head.SHA+":"+path) + " | cat -v"
	})
	return changed, binaries, failed
}

// mergeShown are the commands that make the merge and check it, as one would type them.
func (m *proposing) mergeShown(pull theirs) []string {
	merge := []string{"merge", "--no-ff"}
	if m.signs {
		merge = append(merge, "-S")
	}
	return []string{git.Shown("switch", "--detach", m.Name(m.target)),
		git.Shown(append(merge, "-m", titled("<title>", pull.Number), pull.Head.SHA)...), m.Settings.Repo.Check}
}

// mergeCommit makes the merge, with the owner's words and signature. The one of an earlier run stands if it is the
// same.
func (m *proposing) mergeCommit(s *sending, pull theirs) (string, error) {
	arguments := func(signs bool) []string {
		return m.CommitTree(pull.tree, []string{m.onto, pull.Head.SHA}, s.words.String(), signs)
	}
	commit, err := m.Repo.Git(arguments(m.signs)...)
	signed := err == nil && m.signs
	if err != nil && m.signs {
		m.signingFailed(err)
		commit, err = m.Repo.Git(arguments(false)...)
	}
	if err != nil {
		return "", err
	}
	same, err := m.Same(s.there, commit)
	if err != nil || !same {
		return commit, err
	}
	if already, err := m.Repo.Signed(s.there); err != nil || signed && !already {
		return commit, err
	}
	return s.there, nil
}
