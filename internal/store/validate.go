package store

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxTitleRunes      = 120
	MaxBodyRunes       = 20000
	MaxVideoDescRunes  = 2000
	MaxFileNameRunes   = 200
	MaxFolderNameRunes = 100
	MaxFolderDepth     = 8
)

func invalidf(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, a...)...)
}

func checkText(field, v string, required bool, maxRunes int, multiline bool) error {
	if !utf8.ValidString(v) {
		return invalidf("%s is not valid UTF-8", field)
	}
	if required && strings.TrimSpace(v) == "" {
		return invalidf("%s is required", field)
	}
	if utf8.RuneCountInString(v) > maxRunes {
		return invalidf("%s is longer than %d characters", field, maxRunes)
	}
	for _, r := range v {
		if unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\t' || r == '\r')) {
			return invalidf("%s contains control characters", field)
		}
	}
	return nil
}

func checkSegment(field, v string, maxRunes int) error {
	if err := checkText(field, v, true, maxRunes, false); err != nil {
		return err
	}
	if v == "." || v == ".." || strings.ContainsAny(v, `/\`) || v != strings.TrimSpace(v) {
		return invalidf("%s is not allowed", field)
	}
	return nil
}

func ValidFileName(name string) error {
	return checkSegment("file name", name, MaxFileNameRunes)
}

// CleanFolder normalizes a library folder path ("" is the root).
func CleanFolder(in string) (string, error) {
	in = strings.Trim(in, "/")
	if in == "" {
		return "", nil
	}
	segs := strings.Split(in, "/")
	if len(segs) > MaxFolderDepth {
		return "", invalidf("folder is nested deeper than %d levels", MaxFolderDepth)
	}
	for _, sg := range segs {
		if err := checkSegment("folder name", sg, MaxFolderNameRunes); err != nil {
			return "", err
		}
	}
	return strings.Join(segs, "/"), nil
}

func ValidHash(h string) bool {
	if len(h) != 64 {
		return false
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
