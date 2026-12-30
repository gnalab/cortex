// The width of text without its escapes, and text wrapped to a width.
package output

import (
	"os"
	"strings"
	"syscall"
	"unicode/utf8"
	"unsafe"
)

// https://man7.org/linux/man-pages/man2/TIOCGWINSZ.2const.html
func terminalWidth(file *os.File) int {
	var size struct{ rows, columns, x, y uint16 }
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), uintptr(syscall.TIOCGWINSZ), uintptr(unsafe.Pointer(&size)))
	if errno != 0 {
		return 0
	}
	return int(size.columns)
}

func measure(text string) int {
	return utf8.RuneCountInString(stripped(text))
}

// ESC [ ... m is a color, ESC ] 8 ; ; address ESC \ the start or the end of a link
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

// if not by words, every space counts, as in a program's output
func wrap(text string, width int, byWords bool) []string {
	if measure(text) <= width {
		return []string{text}
	}
	if !byWords {
		return split(text, width)
	}
	// a word that is too wide becomes several, so that the last piece shares its line with the next words
	var pieces []string
	for _, word := range strings.Split(text, " ") {
		pieces = append(pieces, split(word, width)...)
	}
	return fill(pieces, width)
}

func fill(words []string, width int) []string {
	parts := words[:1:1]
	for _, word := range words[1:] {
		last := &parts[len(parts)-1]
		switch {
		case *last == "":
			*last = word
		case measure(*last)+1+measure(word) <= width:
			*last += " " + word
		default:
			parts = append(parts, word)
		}
	}
	return parts
}

func split(text string, width int) []string {
	// a link has to stay whole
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
