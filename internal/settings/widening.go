// What a project's file gives a session beyond the project, or runs with the owner's rights, shown as a warning when
// a change to a repo brings it.
package settings

import (
	"fmt"
	"slices"
	"strings"

	"cortex/internal/git"
	"cortex/internal/output"
)

// widened is one setting that widens what a session gets, or what runs outside the Nix sandbox with the owner's rights,
// under the warning that says what it widens, and the word for no value.
type widened struct {
	heading, name, none string
	before, after       []string
}

// ShowWidening shows whether the project's file, at the path file in repo as ProjectFile has it, gets other
// extra_mounts, extra_packages, check or format between the revisions from and to; file empty is none. With a
// mistake in it, from set nothing.
func ShowWidening(p *output.Printer, repo *git.Repo, file, from, to string) error {
	if file == "" {
		return nil
	}
	changed, err := repo.Paths("diff", "--name-only", "-z", "--no-renames", from, to, "--", ":(literal)"+file)
	if err != nil || len(changed) == 0 {
		return err
	}
	before, err := projectAt(repo, file, from, from)
	if _, err = ProjectMistake(err); err != nil {
		return err
	}
	after, err := projectAt(repo, file, to, to)
	if err != nil {
		return err
	}
	const session, rights = "changes what a session gets", "changes what runs with your rights"
	var changes []widened
	for _, value := range []widened{
		{session, "extra_mounts", "nothing", words(before.Container.ExtraMounts), words(after.Container.ExtraMounts)},
		{session, "extra_packages", "nothing", before.Container.ExtraPackages, after.Container.ExtraPackages},
		{rights, "check", "not set", set(before.Repo.Check), set(after.Repo.Check)},
		{rights, "format", "not set", set(before.Repo.Format), set(after.Repo.Format)},
	} {
		if !slices.Equal(value.before, value.after) {
			changes = append(changes, value)
		}
	}
	for _, heading := range []string{session, rights} {
		var lines []string
		for _, change := range changes {
			if change.heading == heading {
				lines = append(lines, fmt.Sprintf("%s: %s -> %s", change.name, listed(change.before, change.none),
					listed(change.after, change.none)))
			}
		}
		if len(lines) > 0 {
			p.Warning(file+" "+heading, lines...)
		}
	}
	return nil
}

func listed(values []string, none string) string {
	if len(values) == 0 {
		return none
	}
	return strings.Join(values, ", ")
}

// set is a value as a list: none if it is empty.
func set(value string) []string {
	if value == "" {
		return nil
	}
	return []string{value}
}

// words are paths as they are written.
func words(paths []Path) []string {
	written := make([]string, 0, len(paths))
	for _, path := range paths {
		written = append(written, string(path))
	}
	return written
}
