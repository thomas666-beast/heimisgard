package admission

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

const (
	StatusActive  = "active"
	StatusExpired = "expired"
	StatusRevoked = "revoked"
)

// Fingerprint identifies a token in the ledger without storing the token itself.
func Fingerprint(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Entry is one issued token.
type Entry struct {
	Node        string    `json:"node"`
	Audience    string    `json:"audience"`
	IssuedAt    time.Time `json:"issued_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	Fingerprint string    `json:"fingerprint"`
}

// Record is an Entry together with its current status.
type Record struct {
	Entry
	Status string
}

type line struct {
	Event       string     `json:"event"`
	At          time.Time  `json:"at"`
	Node        string     `json:"node"`
	Audience    string     `json:"audience,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	Fingerprint string     `json:"fingerprint,omitempty"`
}

func appendLine(path string, l line) error {
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func AppendIssued(path string, e Entry) error {
	exp := e.ExpiresAt
	return appendLine(path, line{
		Event: "issued", At: e.IssuedAt, Node: e.Node,
		Audience: e.Audience, ExpiresAt: &exp, Fingerprint: e.Fingerprint,
	})
}

func AppendRevoked(path, node string, at time.Time) error {
	return appendLine(path, line{Event: "revoked", At: at, Node: node})
}

// ReadLedger replays the ledger. A revocation covers every token of that node
// issued before it; a token issued afterwards is active again. A missing file
// is an empty ledger.
func ReadLedger(path string, now time.Time) ([]Record, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	revoked := map[string]time.Time{}
	var recs []Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	n := 0
	for sc.Scan() {
		n++
		text := strings.TrimSpace(sc.Text())
		if text == "" {
			continue
		}
		var l line
		if err := json.Unmarshal([]byte(text), &l); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", path, n, err)
		}
		switch l.Event {
		case "issued":
			if l.ExpiresAt == nil {
				return nil, fmt.Errorf("%s line %d: issued entry without expiry", path, n)
			}
			recs = append(recs, Record{Entry: Entry{
				Node: l.Node, Audience: l.Audience, IssuedAt: l.At,
				ExpiresAt: *l.ExpiresAt, Fingerprint: l.Fingerprint,
			}})
		case "revoked":
			if l.At.After(revoked[l.Node]) {
				revoked[l.Node] = l.At
			}
		default:
			return nil, fmt.Errorf("%s line %d: unknown event %q", path, n, l.Event)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	for i := range recs {
		r := &recs[i]
		switch at, wasRevoked := revoked[r.Node]; {
		case wasRevoked && !r.IssuedAt.After(at):
			r.Status = StatusRevoked
		case !now.Before(r.ExpiresAt):
			r.Status = StatusExpired
		default:
			r.Status = StatusActive
		}
	}
	sort.SliceStable(recs, func(i, j int) bool { return recs[i].IssuedAt.Before(recs[j].IssuedAt) })
	return recs, nil
}
