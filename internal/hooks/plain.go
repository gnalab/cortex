// Plain characters: what a normal keyboard types, and the letters and digits of every script.
package hooks

import (
	"fmt"
	"unicode"
)

const (
	degreeSign  = '\u00b0'
	sectionSign = '\u00a7'
)

func isPlain(character rune) bool {
	switch {
	case character >= ' ' && character <= '~', character == '\t', character == '\n', character == '\r':
		return true
	case character == degreeSign, character == sectionSign:
		return true
	}
	return unicode.IsLetter(character) || unicode.Is(unicode.M, character) || unicode.IsDigit(character) ||
		unicode.Is(unicode.Sc, character)
}

// special returns a description of the first character in line that isn't plain, or "".
func special(line string) string {
	for _, character := range line {
		if !isPlain(character) {
			return fmt.Sprintf("%U %q is a special character", character, string(character))
		}
	}
	return ""
}
