package conf

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type strList []string

func (l *strList) String() string     { return strings.Join(*l, ",") }
func (l *strList) Set(v string) error { *l = append(*l, v); return nil }

func newFS() (fs *flag.FlagSet, listen *string, rate *float64, trust *bool, banlist *string, relays *strList) {
	fs = flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	listen = fs.String("listen", "default", "")
	rate = fs.Float64("rate", 20, "")
	trust = fs.Bool("trust-proxy", false, "")
	banlist = fs.String("banlist", "", "")
	relays = &strList{}
	fs.Var(relays, "relay", "")
	return
}

func TestParse(t *testing.T) {
	src := "# comment\n\nlisten = 127.0.0.1:8080  # inline\nname = \"Odin's # Hall\"\n" +
		"description = C# tutorials\nadmin =\nAPP_TOKEN=1\n; another comment\nnote = # nothing\n"
	got, err := Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"listen": "127.0.0.1:8080", "name": "Odin's # Hall", "description": "C# tutorials",
		"admin": "", "APP_TOKEN": "1", "note": "",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries: %+v", len(got), got)
	}
	for _, e := range got {
		if w, ok := want[e.Key]; !ok || w != e.Value {
			t.Errorf("entry %q = %q, want %q", e.Key, e.Value, w)
		}
	}
	if got[0].Line != 3 {
		t.Errorf("line numbers wrong: %+v", got[0])
	}
}

func TestParseErrors(t *testing.T) {
	for _, bad := range []string{"novalue\n", "bad key = 1\n", "x = \"unterminated\n", "x = \"a\" junk\n", "1abc = 2\n"} {
		if _, err := Parse(strings.NewReader(bad)); err == nil || !strings.Contains(err.Error(), "line 1") {
			t.Errorf("Parse(%q) = %v, want a line-1 error", bad, err)
		}
	}
}

func TestApply(t *testing.T) {
	fs, listen, rate, trust, banlist, relays := newFS()
	if err := fs.Parse([]string{"-listen", "cli:1"}); err != nil {
		t.Fatal(err)
	}
	entries, err := Parse(strings.NewReader("listen = file:2\nrate = 5\nTRUST_PROXY = 1\nbanlist = bans.txt\nrelay = a\nrelay = b\n"))
	if err != nil {
		t.Fatal(err)
	}
	applied, err := Apply(fs, entries, "/etc/h", "banlist")
	if err != nil {
		t.Fatal(err)
	}
	if *listen != "cli:1" {
		t.Errorf("command line must win, got %q", *listen)
	}
	if *rate != 5 || !*trust {
		t.Errorf("rate=%v trust=%v", *rate, *trust)
	}
	if *banlist != filepath.Join("/etc/h", "bans.txt") {
		t.Errorf("relative path not resolved: %q", *banlist)
	}
	if !reflect.DeepEqual([]string(*relays), []string{"a", "b"}) {
		t.Errorf("list option: %v", *relays)
	}
	for _, name := range applied {
		if name == "listen" {
			t.Error("listen was overridden on the command line and must not be reported as applied")
		}
	}
	if len(applied) != 5 {
		t.Errorf("applied = %v", applied)
	}
}

func TestApplyPaths(t *testing.T) {
	fs, _, _, _, banlist, _ := newFS()
	abs := filepath.Join(string(filepath.Separator), "abs", "bans.txt")
	entries, _ := Parse(strings.NewReader("banlist = " + abs + "\n"))
	if _, err := Apply(fs, entries, "/etc/h", "banlist"); err != nil || *banlist != abs {
		t.Fatalf("absolute path changed: %q %v", *banlist, err)
	}
	fs, _, _, _, banlist, _ = newFS()
	entries, _ = Parse(strings.NewReader("banlist = \"\"\n"))
	if _, err := Apply(fs, entries, "/etc/h", "banlist"); err != nil || *banlist != "" {
		t.Fatalf("empty path changed: %q %v", *banlist, err)
	}
}

func TestApplyErrors(t *testing.T) {
	cases := map[string]string{
		"rate = 5\nbogus = 1\n": "line 2",
		"rate = abc\n":          "line 1",
		"config = x.conf\n":     "line 1",
	}
	for src, want := range cases {
		fs, _, _, _, _, _ := newFS()
		fs.String("config", "", "")
		entries, err := Parse(strings.NewReader(src))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Apply(fs, entries, ""); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Apply(%q) = %v, want error containing %q", src, err, want)
		}
	}
}

func TestFind(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.conf")
	if err := os.WriteFile(file, []byte("rate = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := Find(file); err != nil || got != file {
		t.Fatalf("explicit: %q %v", got, err)
	}
	if _, err := Find(filepath.Join(dir, "missing.conf")); err == nil {
		t.Fatal("a missing explicit config must be an error")
	}
	if got, _ := Find("", filepath.Join(dir, "nope"), file); got != file {
		t.Fatalf("candidates: %q", got)
	}
	if got, err := Find("", filepath.Join(dir, "nope")); got != "" || err != nil {
		t.Fatalf("no config at all: %q %v", got, err)
	}
	if got, _ := Find("", dir); got != "" {
		t.Fatal("a directory is not a config file")
	}
}
