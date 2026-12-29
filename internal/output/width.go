// The width of a line: the terminal's, measured without the escapes that color text or make a link, and text wrapped
// to it. https://man7.org/linux/man-pages/man2/TIOCGWINSZ.2const.html
package output

import (
	"os"
	"strings"
	"syscall"
	"unicode/utf8"
	"unsafe"
)

// terminalWidth is the number of columns of the terminal file is, or 0 if it is none.
func terminalWidth(file *os.File) int {
	var size struct{ rows, columns, x, y uint16 }
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), uintptr(syscall.TIOCGWINSZ), uintptr(unsafe.Pointer(&size)))
	if errno != 0 {
		return 0
	}
	return int(size.columns)
}

// measure is how many columns text takes: its characters without the escapes of a color or a link.
func measure(text string) int {
	return utf8.RuneCountInString(stripped(text))
}

// stripped is text without the escapes of colors, ESC [ ... m, and of links, ESC ] 8 ; ; address ESC \.
func stripped(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		switch {
		case text[i] == '\x1b' && i+1 < len(text) && text[i+1] == '[':
			for i += 2; i < len(text) && text[i] != 'm'; i++ {
			}
		case text[i] == '\x1b' && i+1 < len(text) && text[i+1] == ']':
			end := strings.Index(text[i:], "\x1b\\")
			if end < 0 {
				return out.String()
			}
			i += end + 1
		default:
			out.WriteByte(text[i])
		}
	}
	return out.String()
}

// cut is text cut to the width, with ... at its end if it was longer.
func cut(text string, width int) string {
	if measure(text) <= width {
		return text
	}
	const more = "..."
	if width <= len(more) {
		return more[:max(width, 0)]
	}
	runes := []rune(text)
	for len(runes) > 0 && measure(string(runes))+len(more) > width {
		runes = runes[:len(runes)-1]
	}
	return strings.TrimRight(string(runes), " ") + more
}

// wrap splits text into lines of at most width columns: between words, a word wider than a line split where it has
// to be, or for text whose every space counts, such as a program's output, after width characters. Text that holds
// a link is split only between words, so the link stays whole.
func wrap(text string, width int, words bool) []string {
	if measure(text) <= width {
		return []string{text}
	}
	if !words {
		return split(text, width)
	}
	var parts []string
	line := ""
	for _, word := range strings.Split(text, " ") {
		switch {
		case line == "":
			line = word
		case measure(line)+1+measure(word) <= width:
			line += " " + word
		default:
			parts = append(parts, line)
			line = word
		}
		for measure(line) > width && !strings.Contains(line, "\x1b") {
			pieces := split(line, width)
			parts = append(parts, pieces[0])
			line = strings.Join(pieces[1:], "")
		}
	}
	return append(parts, line)
}

// split cuts text after every width characters; text with an escape stays whole.
func split(text string, width int) []string {
	if strings.Contains(text, "\x1b") {
		return []string{text}
	}
	var parts []string
	runes := []rune(text)
	for len(runes) > width {
		parts = append(parts, string(runes[:width]))
		runes = runes[width:]
	}
	return append(parts, string(runes))
}
