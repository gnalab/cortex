// Text from elsewhere made visible: characters that would act on the terminal or show nothing become escapes.
// https://trojansource.codes
package output

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const closeLink = "\x1b]8;;\x1b\\"

func (p *Printer) visible(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); {
		// only a whole link that Link made, since text from elsewhere may hold a part of one
		if link := p.linkAt(text[i:]); link != "" {
			out.WriteString(link)
			i += len(link)
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&out, `\x%02x`, text[i])
		case r == '\t':
			out.WriteRune(r)
		case r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0:
			fmt.Fprintf(&out, `\x%02x`, r)
		case invisible(r) && r > 0xffff:
			fmt.Fprintf(&out, `\U%08x`, r)
		case invisible(r):
			fmt.Fprintf(&out, `\u%04x`, r)
		default:
			out.WriteRune(r)
		}
		i += size
	}
	return out.String()
}

// format characters, variation selectors with Mongolian's, the combining grapheme joiner, Hangul fillers, the braille
// blank, and the separators of lines and paragraphs
func invisible(r rune) bool {
	return unicode.Is(unicode.Cf, r) || r >= 0xfe00 && r <= 0xfe0f || r >= 0xe0100 && r <= 0xe01ef ||
		r >= 0x180b && r <= 0x180f || r == 0x034f || r == 0x115f || r == 0x1160 || r == 0x3164 || r == 0xffa0 ||
		r == 0x2800 || r == 0x2028 || r == 0x2029
}

func (p *Printer) linkAt(text string) string {
	found := ""
	p.links.Range(func(key, _ any) bool {
		if link := key.(string); strings.HasPrefix(text, link) {
			found = link
			return false
		}
		return true
	})
	return found
}

func Lines(text string) []string {
	text = strings.Trim(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}
