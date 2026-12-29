// A change as the owner reads it: per file its name, +n -n and what else changed about the file, then its lines,
// without git's header lines; a file that git calls binary is named, with what the caller says about it and the
// command that shows it. https://git-scm.com/docs/diff-format
package output

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"cortex/internal/git"
)

// changedFile is one file of a change, as read from git diff --patch.
type changedFile struct {
	name             string
	notes, lines     []string
	added, removed   int
	oldMode, newMode string
	// createdMode is the mode of a new file.
	createdMode string
	// created and binary say that the file is new, and that git calls its content binary.
	created, binary bool
}

// Binary says what there is to know of a file git calls binary, new if created, and the command that shows its
// content; about is empty for a file the change deletes.
type Binary func(path string, created bool) (about, command string)

// Changed is what Diff found about a file that the reader should be warned of.
type Changed struct {
	Path string
	// Executable says that the file becomes executable: new with that mode, or changed to it.
	Executable bool
	// Hidden are the lines of the new file, counted from 1, that the change adds with characters shown as escapes.
	Hidden []int
}

// Diff shows a change, the output of git diff --patch, file by file, each in a block of its own; binary describes
// the files git calls binary. It returns each file of the change.
func (p *Printer) Diff(patch string, binary Binary) []Changed {
	var changed []Changed
	for _, file := range readDiff(patch) {
		summary := fmt.Sprintf("%s  +%d -%d", file.name, file.added, file.removed)
		if file.oldMode != "" && file.newMode != "" {
			file.notes = append(file.notes, "mode "+file.oldMode+" -> "+file.newMode)
		}
		about, command := "", ""
		if file.binary {
			about, command = binary(file.name, file.created)
		}
		if about != "" {
			// what the caller says names it new already
			summary = file.name + "  " + about
			file.notes = slices.DeleteFunc(file.notes, func(note string) bool { return strings.HasPrefix(note, "new, ") })
		} else if file.binary {
			file.notes = append(file.notes, "binary")
		}
		if len(file.notes) > 0 {
			summary += ", " + strings.Join(file.notes, ", ")
		}
		found := Changed{Path: file.name, Executable: file.createdMode == git.ExecutableMode ||
			file.newMode == git.ExecutableMode && file.oldMode != git.ExecutableMode}
		p.indentedAfter(diff, true, 0, "", "", p.visible(summary), false)
		if command != "" {
			p.write(diff, false, p.typed(strings.Repeat(" ", lineIndent), command, faint))
		}
		number := 0
		for _, line := range file.lines {
			code, marker, text := "", "", line
			switch {
			case strings.HasPrefix(line, "@@"):
				code, number = faint, newStart(line)
			case strings.HasPrefix(line, `\`):
				code = faint
			case strings.HasPrefix(line, "+"):
				code, marker, text = green, "+", line[1:]
				if p.visible(text) != text {
					found.Hidden = append(found.Hidden, number)
				}
				number++
			case strings.HasPrefix(line, "-"):
				code, marker, text = red, "-", line[1:]
			case strings.HasPrefix(line, " "):
				marker, text = " ", line[1:]
				number++
			}
			p.indentedAfter(diff, false, 0, marker, code, p.visible(text), false)
		}
		changed = append(changed, found)
	}
	return changed
}

// newStart is the first line of the new file that a hunk's header @@ -<a>,<b> +<c>,<d> @@ names, or 0.
func newStart(header string) int {
	fields := strings.Fields(header)
	if len(fields) < 3 {
		return 0
	}
	start, _, _ := strings.Cut(strings.TrimPrefix(fields[2], "+"), ",")
	number, _ := strconv.Atoi(start)
	return number
}

func readDiff(patch string) []*changedFile {
	var files []*changedFile
	var file *changedFile
	inHunk := false
	for line := range strings.Lines(patch) {
		line = strings.TrimSuffix(line, "\n")
		if rest, isFile := strings.CutPrefix(line, "diff --git "); isFile {
			file = &changedFile{name: headerName(rest)}
			files = append(files, file)
			inHunk = false
			continue
		}
		if file == nil {
			continue
		}
		if inHunk {
			switch {
			case strings.HasPrefix(line, "+"):
				file.added++
			case strings.HasPrefix(line, "-"):
				file.removed++
			}
			file.lines = append(file.lines, line)
			continue
		}
		switch {
		case strings.HasPrefix(line, "@@"):
			inHunk = true
			file.lines = append(file.lines, line)
		case strings.HasPrefix(line, "new file mode "):
			file.created, file.createdMode = true, strings.TrimPrefix(line, "new file mode ")
			file.notes = append(file.notes, "new, mode "+file.createdMode)
		case strings.HasPrefix(line, "deleted file mode "):
			file.notes = append(file.notes, "deleted, mode "+strings.TrimPrefix(line, "deleted file mode "))
		case strings.HasPrefix(line, "old mode "):
			file.oldMode = strings.TrimPrefix(line, "old mode ")
		case strings.HasPrefix(line, "new mode "):
			file.newMode = strings.TrimPrefix(line, "new mode ")
		case strings.HasPrefix(line, "rename from "), strings.HasPrefix(line, "copy from "):
			verb, from, _ := strings.Cut(line, " from ")
			file.notes = append(file.notes, map[string]string{"rename": "renamed", "copy": "copied"}[verb]+" from "+
				pathName(from))
		case strings.HasPrefix(line, "rename to "), strings.HasPrefix(line, "copy to "):
			_, to, _ := strings.Cut(line, " to ")
			file.name = pathName(to)
		case strings.HasPrefix(line, "Binary files "):
			file.binary = true
		}
	}
	return files
}

// headerName is the file's name from the rest of the line diff --git a/<name> b/<name>, where both names are the same,
// each quoted if it has to be; a renamed or copied file's names come from their own lines.
func headerName(rest string) string {
	if name, _, quoted := unquoted(rest); quoted {
		return strings.TrimPrefix(name, "a/")
	}
	if len(rest) >= 5 && (len(rest)-5)%2 == 0 {
		return rest[2 : 2+(len(rest)-5)/2]
	}
	return rest
}

// pathName is a path as git writes it on a line of its own, quoted if it has to be.
func pathName(path string) string {
	if name, rest, quoted := unquoted(path); quoted && rest == "" {
		return name
	}
	return path
}

// cEscapes are the characters after a backslash that git writes for a control character in a quoted name.
var cEscapes = map[byte]byte{'a': '\a', 'b': '\b', 't': '\t', 'n': '\n', 'v': '\v', 'f': '\f', 'r': '\r', '"': '"',
	'\\': '\\'}

// unquoted reads a name that git quoted as C does, with a byte outside ASCII as three octal digits, and returns it,
// what follows its closing quote, and whether text began with one.
// https://git-scm.com/docs/git-config#Documentation/git-config.txt-corequotePath
func unquoted(text string) (string, string, bool) {
	if !strings.HasPrefix(text, `"`) {
		return "", text, false
	}
	var name strings.Builder
	for i := 1; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '"':
			return name.String(), text[i+1:], true
		case c != '\\' || i+1 == len(text):
			name.WriteByte(c)
		case cEscapes[text[i+1]] != 0:
			name.WriteByte(cEscapes[text[i+1]])
			i++
		case i+3 < len(text) && isOctal(text[i+1]) && isOctal(text[i+2]) && isOctal(text[i+3]):
			name.WriteByte((text[i+1]-'0')<<6 | (text[i+2]-'0')<<3 | (text[i+3] - '0'))
			i += 3
		default:
			name.WriteByte(c)
		}
	}
	return "", text, false
}

func isOctal(c byte) bool {
	return c >= '0' && c <= '7'
}
