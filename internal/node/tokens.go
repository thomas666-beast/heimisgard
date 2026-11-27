package node

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/thomas666-beast/heimisgard/internal/admission"
	"github.com/thomas666-beast/heimisgard/internal/tunnel"
)

// ParseTokens reads lines of the form "<relay-url> <token>". Text after '#'
// is a comment. The result is keyed by the relay's connect URL.
func ParseTokens(r io.Reader) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		s := sc.Text()
		if i := strings.IndexByte(s, '#'); i >= 0 {
			s = s[:i]
		}
		f := strings.Fields(s)
		if len(f) == 0 {
			continue
		}
		if len(f) != 2 {
			return nil, fmt.Errorf("line %d: expected \"<relay-url> <token>\"", n)
		}
		u, err := tunnel.ConnectURL(f[0])
		if err != nil {
			return nil, fmt.Errorf("line %d: %v", n, err)
		}
		if !admission.LooksLikeToken(f[1]) {
			return nil, fmt.Errorf("line %d: not an admission token", n)
		}
		out[u] = f[1]
	}
	return out, sc.Err()
}

// LoadTokens reads the token file; a missing file means no tokens.
func LoadTokens(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseTokens(f)
}
