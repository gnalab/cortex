// The warning when a project's file changes what a session gets, or what runs with the owner's rights.
package settings

import (
	"fmt"
	"slices"
	"strings"

	"cortex/internal/git"
	"cortex/internal/output"
)

type widened struct {
	heading, name, none string
	before, after       []string
}

// file is that of ProjectFile; with a mistake in it, from sets nothing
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
		{session, "extra_mounts", "nothing", pathStrings(before.Container.ExtraMounts), pathStrings(after.Container.ExtraMounts)},
		{session, "extra_packages", "nothing", before.Container.ExtraPackages, after.Container.ExtraPackages},
		{rights, "check", "not set", asList(before.Repo.Check), asList(after.Repo.Check)},
		{rights, "format", "not set", asList(before.Repo.Format), asList(after.Repo.Format)},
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

func asList(value string) []string {
	if value == "" {
		return nil
	}
	return []string{value}
}

func pathStrings(paths []Path) []string {
	written := make([]string, 0, len(paths))
	for _, path := range paths {
		written = append(written, string(path))
	}
	return written
}
