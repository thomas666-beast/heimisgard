package textsafe

import "testing"

func TestLine(t *testing.T) {
	cases := map[string]string{
		"Odin's Hall":           "Odin's Hall",
		"  padded  ":            "padded",
		"two\nlines":            "two lines",
		"bell\x07 and nul\x00":  "bell and nul",
		"Evil\u202Eexe.txt":     "Evilexe.txt",
		"iso\u2066late\u2069d":  "isolated",
		"zero\u200Bwidth\uFEFF": "zerowidth",
		"bad\xffbyte":           "badbyte",
		"می\u200Cخواهم":         "می\u200Cخواهم",
		"👩\u200D💻 coder":        "👩\u200D💻 coder",
		"שלום \u200Fworld":      "שלום \u200Fworld",
	}
	for in, want := range cases {
		if got := Line(in); got != want {
			t.Errorf("Line(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTextKeepsNewlines(t *testing.T) {
	if got := Text("a\n\tb\r\nc\u202E"); got != "a\n\tb\nc" {
		t.Fatalf("Text = %q", got)
	}
}
