// The state of dev onto main as one commit: where the two last had the same files, what main got since, and the tree.
package review

import (
	"errors"
	"fmt"
	"strings"

	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/way"
)

// onto is dev and main as last pushed, with the names of their branches, and what the last review left: last is
// main's newest commit whose files dev once had, exactly like this, and base the commit of dev that had them.
type onto struct {
	repo                  *git.Repo
	dev, main, last, base string
	devName, mainName     string
}

// common finds last and base. Only first parents count: a pull request merged into dev makes main's older commits
// reachable from dev.
func (o *onto) common() error {
	trees := map[string]string{}
	devLog, err := o.repo.Git("log", "--first-parent", "--format=%H %T", o.dev)
	if err != nil {
		return err
	}
	for line := range strings.Lines(devLog) {
		commit, tree, _ := strings.Cut(strings.TrimSpace(line), " ")
		if _, seen := trees[tree]; !seen {
			trees[tree] = commit
		}
	}
	mainLog, err := o.repo.Git("log", "--first-parent", "--format=%H %T", o.main)
	if err != nil {
		return err
	}
	for line := range strings.Lines(mainLog) {
		commit, tree, _ := strings.Cut(strings.TrimSpace(line), " ")
		if base, found := trees[tree]; found {
			o.last, o.base = commit, base
			return nil
		}
	}
	return output.Problem(o.mainName+" and "+o.devName+" have no commit with the same files",
		o.mainName+" needs a commit whose files "+o.devName+" once had")
}

// lacking refuses if main got something since last that dev lacks. A commit of main counts as in dev if merging its
// own change into one of dev's states since base adds nothing: then dev had it, also if it changed the same lines
// again later.
func (o *onto) lacking() error {
	extra, err := o.repo.Git("log", "--first-parent", "--format=%H %s", o.last+".."+o.main)
	if err != nil || extra == "" {
		return err
	}
	states, err := o.repo.Git("log", "--first-parent", "--format=%H %T", o.base+".."+o.dev)
	if err != nil {
		return err
	}
	baseTree, err := o.repo.Git("rev-parse", o.base+"^{tree}")
	if err != nil {
		return err
	}
	states = strings.TrimSpace(states + "\n" + o.base + " " + baseTree)
	var missing, oldestFirst []string
	for line := range strings.Lines(extra) {
		commit, subject, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		if !o.holds(commit, states) {
			missing = append(missing, git.Short(commit)+" "+subject)
			oldestFirst = append([]string{git.Short(commit)}, oldestFirst...)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return output.CommandProblem(fmt.Sprintf("%s has commits that %s lacks: %s", o.mainName, o.devName,
		strings.Join(missing, ", ")), "git cherry-pick "+strings.Join(oldestFirst, " "))
}

// holds tells whether merging a commit's own change into one of the states, each a commit and its tree, adds nothing.
func (o *onto) holds(commit, states string) bool {
	for state := range strings.Lines(states) {
		dev, tree, _ := strings.Cut(strings.TrimSpace(state), " ")
		merged, err := o.repo.Git("merge-tree", "--write-tree", "--merge-base="+commit+"^", dev, commit)
		if err == nil && merged == tree {
			return true
		}
	}
	return false
}

// brought are main's commits since last that review <commit> made, each with its tree, as states for holds: those whose
// message is one that review writes, with an entry or Fixes lines below the title. A commit made on main directly has
// neither, so a change that dev took from it keeps its line.
func (o *onto) brought() (string, error) {
	log, err := o.repo.Git("log", "--first-parent", "--format=%H %T%x00%B%x00", o.last+".."+o.main)
	if err != nil {
		return "", err
	}
	var states []string
	fields := strings.Split(log, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		p, problem := parse(fields[i+1])
		if problem == nil && len(p.entry)+len(p.fixes) > 0 {
			states = append(states, strings.TrimSpace(fields[i]))
		}
	}
	return strings.Join(states, "\n"), nil
}

// only is the tree of main with one commit of dev on top; it refuses a commit that depends on work main lacks.
func (o *onto) only(commit string) (string, error) {
	if _, err := o.repo.Git("merge-base", "--is-ancestor", commit, o.dev); err != nil {
		return "", errors.New(git.Short(commit) + " is not on " + o.devName)
	}
	tree, err := o.repo.Git("merge-tree", "--write-tree", "--merge-base="+commit+"^", o.main, commit)
	if err != nil {
		return "", errors.New(git.Short(commit) + " depends on changes that aren't on " + o.mainName)
	}
	return tree, nil
}

// pull is a pull request of someone else that dev took in with a merge.
type pull struct {
	number int
	head   string
}

// name is how the commit on main names a pull request: by its number, as an issue.
func (p pull) name() string {
	return fmt.Sprintf("(#%d)", p.number)
}

// pulls are the pull requests that the first-parent merge commits of a range took in, oldest first; a single commit
// is given as --no-walk and the commit.
func (o *onto) pulls(revisions ...string) ([]pull, error) {
	log, err := o.repo.Git(append([]string{"log", "--reverse", "--first-parent", "--merges", "--format=%P%x00%s"},
		revisions...)...)
	if err != nil {
		return nil, err
	}
	var found []pull
	for line := range strings.Lines(log) {
		parents, subject, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\x00")
		number, ok := way.PullMerged(subject)
		heads := strings.Fields(parents)
		if !ok || len(heads) != 2 {
			continue
		}
		found = append(found, pull{number: number, head: heads[1]})
	}
	return found, nil
}
