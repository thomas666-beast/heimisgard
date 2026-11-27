package textsafe

import "strings"

// Line cleans single-line text such as names: newlines become spaces.
func Line(s string) string { return clean(s, false) }

// Text cleans multi-line text such as descriptions: newlines and tabs are kept.
func Text(s string) string { return clean(s, true) }

// clean drops control characters, invalid UTF-8, and invisible or direction-overriding
// characters used for spoofing. It keeps ZWNJ (U+200C), ZWJ (U+200D), LRM and RLM,
// which are needed by real scripts such as Persian and Arabic.
func clean(s string, multiline bool) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			if multiline {
				b.WriteRune(r)
			} else {
				b.WriteRune(' ')
			}
		case r < 0x20 || (r >= 0x7f && r <= 0x9f):
		case r == 0xFFFD || r == 0x200B || r == 0xFEFF:
		case r >= 0x202A && r <= 0x202E:
		case r >= 0x2060 && r <= 0x2064:
		case r >= 0x2066 && r <= 0x2069:
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}
