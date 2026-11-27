package relay

import (
	"strings"
	"testing"

	"github.com/thomas666-beast/heimisgard/internal/identity"
)

func TestSplitNodePath(t *testing.T) {
	id := strings.Repeat("a", identity.IDLen)
	cases := []struct {
		in       string
		wantRest string
		wantOK   bool
	}{
		{"/" + id + "/a/b", "/a/b", true},
		{"/" + id, "", true},
		{"/" + id + "/", "/", true},
		{"/" + id + "/dir/", "/dir/", true},
		{"/" + id + "/a/../b", "/b", true},
		{"/" + id + "/../../x", "/x", true},
		{"/" + id + "//double//slash", "/double/slash", true},
		{"/short/x", "", false},
		{"/" + strings.ToUpper(id) + "/x", "", false},
		{"", "", false},
		{"/", "", false},
	}
	for _, c := range cases {
		gotID, rest, ok := splitNodePath(c.in)
		if ok != c.wantOK || rest != c.wantRest || (ok && gotID != id) {
			t.Errorf("splitNodePath(%q) = (%q,%q,%v), want (%q,%q,%v)",
				c.in, gotID, rest, ok, id, c.wantRest, c.wantOK)
		}
	}
}
