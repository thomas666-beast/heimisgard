package conf

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Entry is one "key = value" line of a config file.
type Entry struct {
	Key   string
	Value string
	Line  int
}

var keyRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

// Normalize maps a config key to its flag name: APP_TOKEN -> app-token.
func Normalize(key string) string {
	return strings.ReplaceAll(strings.ToLower(key), "_", "-")
}

// Parse reads "key = value" lines. Lines starting with # or ; are comments.
// A value may be double-quoted; unquoted values end at " #".
func Parse(r io.Reader) ([]Entry, error) {
	var out []Entry
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		s := strings.TrimSpace(sc.Text())
		if s == "" || s[0] == '#' || s[0] == ';' {
			continue
		}
		k, v, ok := strings.Cut(s, "=")
		if !ok {
			return nil, fmt.Errorf("line %d: expected \"name = value\"", n)
		}
		k = strings.TrimSpace(k)
		if !keyRe.MatchString(k) {
			return nil, fmt.Errorf("line %d: invalid option name %q", n, k)
		}
		val, err := parseValue(strings.TrimSpace(v))
		if err != nil {
			return nil, fmt.Errorf("line %d: %v", n, err)
		}
		out = append(out, Entry{Key: k, Value: val, Line: n})
	}
	return out, sc.Err()
}

func parseValue(v string) (string, error) {
	if strings.HasPrefix(v, `"`) {
		q, err := strconv.QuotedPrefix(v)
		if err != nil {
			return "", errors.New("unterminated quoted value")
		}
		rest := strings.TrimSpace(v[len(q):])
		if rest != "" && rest[0] != '#' {
			return "", errors.New("unexpected text after the quoted value")
		}
		return strconv.Unquote(q)
	}
	if strings.HasPrefix(v, "#") {
		return "", nil
	}
	for i := 1; i < len(v); i++ {
		if v[i] == '#' && (v[i-1] == ' ' || v[i-1] == '\t') {
			v = v[:i]
			break
		}
	}
	return strings.TrimSpace(v), nil
}

// Load reads and parses a config file.
func Load(path string) ([]Entry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := Parse(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return entries, nil
}

// Find returns the config file to use: the explicit path (which must exist),
// otherwise the first existing candidate, otherwise "" (no config file).
func Find(explicit string, candidates ...string) (string, error) {
	if explicit != "" {
		if _, err := os.Stat(explicit); err != nil {
			return "", fmt.Errorf("config file: %w", err)
		}
		return explicit, nil
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	return "", nil
}

// Apply sets flags from config entries. Flags given on the command line win.
// Relative values of the flags listed in pathFlags are resolved against dir
// (the folder of the config file). It returns the names of the flags it set.
func Apply(fs *flag.FlagSet, entries []Entry, dir string, pathFlags ...string) ([]string, error) {
	cmdline := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { cmdline[f.Name] = true })
	paths := map[string]bool{}
	for _, p := range pathFlags {
		paths[p] = true
	}

	var applied []string
	for _, e := range entries {
		name := Normalize(e.Key)
		f := fs.Lookup(name)
		if f == nil || name == "config" {
			return nil, fmt.Errorf("line %d: unknown option %q", e.Line, e.Key)
		}
		if cmdline[name] {
			continue
		}
		val := e.Value
		if paths[name] && val != "" && dir != "" && !filepath.IsAbs(val) {
			val = filepath.Join(dir, val)
		}
		if err := f.Value.Set(val); err != nil {
			return nil, fmt.Errorf("line %d: %s: %v", e.Line, e.Key, err)
		}
		applied = append(applied, name)
	}
	return applied, nil
}
