// What a project's file gives a session beyond the project, or runs with the owner's rights, shown as a warning when
// a change to a repo brings it.
package settings

import (
	"fmt"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"cortex/internal/git"
	"cortex/internal/output"
)

// widening is what of a project's file widens what a session gets, or what runs outside the Nix sandbox with the
// owner's rights.
type widening struct {
	Container Container `toml:"container"`
	Repo      Repo      `toml:"repo"`
}

// widened is one setting of widening, under the warning that says what it widens, and the word for no value.
type widened struct {
	heading, name, none string
	before, after       []string
}

// ShowWidening shows whether the project's file, at the path file in repo as ProjectFile has it, gets other
// extra_mounts, extra_packages, check or format between from and to: file empty is none, from empty is nothing yet,
// to empty is the index.
func ShowWidening(p *output.Printer, repo *git.Repo, file, from, to string) error {
	if file == "" {
		return nil
	}
	if from == "" {
		empty, err := repo.EmptyTree()
		if err != nil {
			return err
		}
		from = empty
	}
	revisions := []string{"--cached", from}
	if to != "" {
		revisions = []string{from, to}
	}
	arguments := append([]string{"diff", "--name-only", "-z", "--no-renames"}, revisions...)
	changed, err := repo.Paths(append(arguments, "--", ":(literal)"+file)...)
	if err != nil || len(changed) == 0 {
		return err
	}
	before, err := wideningAt(repo, from, file)
	if err != nil {
		return err
	}
	after, err := wideningAt(repo, to, file)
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

// wideningAt reads the file at path in revision, or in the index for an empty revision.
func wideningAt(repo *git.Repo, revision, path string) (widening, error) {
	var part widening
	content, found, err := repo.File(revision, path)
	if err != nil || !found {
		return part, err
	}
	if err := toml.Unmarshal(content, &part); err != nil {
		return part, fmt.Errorf("%s: %w", path, err)
	}
	return part, nil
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
