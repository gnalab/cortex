// Package review is cortex review: Claude reviews the current branch, or everything on the remote's default branch since
// a tag or commit.
package review

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"cortex/internal/git"
	"cortex/internal/output"
	"cortex/internal/settings"
	"cortex/internal/way"
)

// Name is the command's name, which its step has too.
const Name = "review"

const usage = "cortex review [<since>] [<options>]"

var help = "usage: " + usage + `

Has Claude review the current branch, or everything on the default branch since a tag or commit.
Ends with 1 if there are issues.

  <since>           a tag or commit
  --depth <depth>   ` + output.List(settings.Depths, "or") + `; default: review.depth
  --dry-run         shows the command, reviews nothing`

// Run is cortex review in the current repo.
func Run(p *output.Printer, arguments []string) int {
	options := flag.NewFlagSet(Name, flag.ContinueOnError)
	options.SetOutput(io.Discard)
	depth := options.String("depth", "", "")
	dryRun := options.Bool("dry-run", false, "")
	since, err := way.Parse(options, arguments)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(p.Out, help)
		return 0
	}
	if err != nil || len(since) > 1 {
		p.Error(output.UsageError("review takes a tag or commit, --depth and --dry-run", usage))
		return p.Code()
	}
	given, known := settings.ParseDepth(*depth)
	if *depth != "" && !known {
		p.Error(output.WrongCall(settings.DepthProblem(*depth, "--depth")))
		return p.Code()
	}
	w, err := way.Open(p)
	if err != nil {
		p.Error(err)
		return p.Code()
	}
	r := &reviewing{Way: w, depth: given}
	if err := r.run(since, *dryRun); err != nil {
		p.Error(err)
	}
	return p.Code()
}

type reviewing struct {
	*way.Way
	// depth is that of --depth, or else the settings'.
	depth settings.Depth
	// repo is the repo's name, and about what is reviewed, as the first line names it.
	repo, about string
	// from is the last commit before what is reviewed, and to the last one of it.
	from, to string
}

func (r *reviewing) run(since []string, dryRun bool) error {
	if way.InSession() {
		return way.NotInSession("cortex review")
	}
	if r.Settings.Review.Command == "" {
		return errors.New("review.command is not set")
	}
	if err := r.find(since); err != nil {
		return err
	}
	if r.depth.String() == "" {
		r.depth = r.Settings.Review.Depth
	}
	var err error
	if r.repo, err = r.Repo.Name(); err != nil {
		return err
	}
	commits, err := r.Repo.CountCommits(r.from, r.to)
	if err != nil {
		return err
	}
	r.P.Head(r.repo, r.about+", "+output.Count(commits, "commit"))
	switch {
	case commits == 0:
		r.P.Skipped(Name, "no commits")
		return nil
	case dryRun:
		r.P.Skipped(Name, "dry run")
		r.P.Command(r.shown())
		return nil
	}
	return r.review()
}

// find finds what is reviewed: the target branch since the tag or commit given, or the current branch since it left the
// target branch.
func (r *reviewing) find(since []string) error {
	current := ""
	if len(since) == 0 {
		var err error
		if current, err = r.Current(usage); err != nil {
			return err
		}
	}
	if _, err := r.Origin(); err != nil {
		return err
	}
	target, newest, err := r.Target(r.Repo, git.Remote)
	if err != nil {
		return err
	}
	if err := r.ReadProject(target); err != nil {
		return err
	}
	if len(since) == 0 {
		if current == target {
			return output.UsageError(target+" needs a tag or commit to start from", usage)
		}
		r.about = target + " .. " + current
		if r.to, err = r.Repo.Git("rev-parse", "HEAD"); err != nil {
			return err
		}
		r.from, err = r.Repo.Git("merge-base", newest, r.to)
		return err
	}
	name, found := since[0], false
	if r.from, found = r.Repo.Resolved(name); !found {
		return output.UsageError("'"+name+"' is not a commit", usage)
	}
	if strings.HasPrefix(r.from, name) {
		name = git.Short(r.from)
	}
	if !r.Repo.Includes(newest, r.from) {
		return errors.New(name + " is not part of " + target)
	}
	r.about, r.to = name+" .. "+target, newest
	return nil
}
