package admission

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/thomas666-beast/heimisgard/internal/identity"
)

const (
	tokenPrefix  = "hmgadm1."
	secretPrefix = "heimisgard-admission-secret-v1:"
	publicPrefix = "heimisgard-admission-public-v1:"
	domain       = "heimisgard-admission/v1"
	maxTokenLen  = 200
)

var (
	ErrFormat    = errors.New("admission: malformed token")
	ErrSignature = errors.New("admission: token is not valid for this node and relay")
	ErrExpired   = errors.New("admission: token expired")
)

var enc = base64.RawURLEncoding

// Signer holds the operator's secret key. It can issue tokens.
type Signer struct{ priv ed25519.PrivateKey }

// Verifier holds the operator's public key. The relay uses it to check tokens.
type Verifier struct{ pub ed25519.PublicKey }

func GenerateKey() (*Signer, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return &Signer{priv: priv}, nil
}

func (s *Signer) Verifier() *Verifier {
	return &Verifier{pub: s.priv.Public().(ed25519.PublicKey)}
}

// String never prints key material, so a stray log line cannot leak it.
func (s *Signer) String() string { return "admission.Signer{redacted}" }

func message(audience, nodeID string, expires uint64) []byte {
	return []byte(fmt.Sprintf("%s\n%s\n%s\n%d", domain, audience, nodeID, expires))
}

func checkInputs(audience, nodeID string) error {
	if audience == "" || strings.IndexFunc(audience, func(r rune) bool { return r <= ' ' || r == 0x7f }) >= 0 {
		return errors.New("admission: invalid relay address")
	}
	if !identity.ValidID(nodeID) {
		return errors.New("admission: invalid node id")
	}
	return nil
}

// Issue creates a token that admits nodeID to the relay at audience until expires.
func (s *Signer) Issue(audience, nodeID string, expires time.Time) (string, error) {
	if err := checkInputs(audience, nodeID); err != nil {
		return "", err
	}
	exp := expires.Unix()
	if exp <= time.Now().Unix() {
		return "", errors.New("admission: expiry must be in the future")
	}
	var raw [8 + ed25519.SignatureSize]byte
	binary.BigEndian.PutUint64(raw[:8], uint64(exp))
	copy(raw[8:], ed25519.Sign(s.priv, message(audience, nodeID, uint64(exp))))
	return tokenPrefix + enc.EncodeToString(raw[:]), nil
}

// Verify checks that token was issued by the operator for exactly this node
// and relay, and has not expired at time now. A token is invalid from its
// expiry second onwards.
func (v *Verifier) Verify(token, audience, nodeID string, now time.Time) error {
	if len(token) > maxTokenLen {
		return ErrFormat
	}
	rest, ok := strings.CutPrefix(token, tokenPrefix)
	if !ok {
		return ErrFormat
	}
	raw, err := enc.DecodeString(rest)
	if err != nil || len(raw) != 8+ed25519.SignatureSize {
		return ErrFormat
	}
	exp := binary.BigEndian.Uint64(raw[:8])
	if !ed25519.Verify(v.pub, message(audience, nodeID, exp), raw[8:]) {
		return ErrSignature
	}
	if n := now.Unix(); n < 0 || uint64(n) >= exp {
		return ErrExpired
	}
	return nil
}

// ExpiresAt reads the expiry out of a token without checking its signature.
func ExpiresAt(token string) (time.Time, error) {
	if len(token) > maxTokenLen {
		return time.Time{}, ErrFormat
	}
	rest, ok := strings.CutPrefix(token, tokenPrefix)
	if !ok {
		return time.Time{}, ErrFormat
	}
	raw, err := enc.DecodeString(rest)
	if err != nil || len(raw) != 8+ed25519.SignatureSize {
		return time.Time{}, ErrFormat
	}
	exp := binary.BigEndian.Uint64(raw[:8])
	if exp > math.MaxInt64 {
		return time.Time{}, ErrFormat
	}
	return time.Unix(int64(exp), 0), nil
}

// LooksLikeToken reports whether s has the shape of an admission token.
func LooksLikeToken(s string) bool {
	_, err := ExpiresAt(s)
	return err == nil
}

// ---------- key serialisation and files ----------

func (s *Signer) Marshal() string   { return secretPrefix + enc.EncodeToString(s.priv.Seed()) }
func (v *Verifier) Marshal() string { return publicPrefix + enc.EncodeToString(v.pub) }

func ParseSigner(text string) (*Signer, error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(text), secretPrefix)
	if !ok {
		return nil, errors.New("admission: not a secret key file")
	}
	seed, err := enc.DecodeString(rest)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("admission: corrupt secret key")
	}
	return &Signer{priv: ed25519.NewKeyFromSeed(seed)}, nil
}

func ParseVerifier(text string) (*Verifier, error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(text), publicPrefix)
	if !ok {
		return nil, errors.New("admission: not a public key file")
	}
	pub, err := enc.DecodeString(rest)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, errors.New("admission: corrupt public key")
	}
	return &Verifier{pub: ed25519.PublicKey(pub)}, nil
}

func writeNew(path, data string, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(data + "\n"); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}

// SaveSigner and SaveVerifier refuse to overwrite an existing file.
func SaveSigner(path string, s *Signer) error     { return writeNew(path, s.Marshal(), 0o600) }
func SaveVerifier(path string, v *Verifier) error { return writeNew(path, v.Marshal(), 0o644) }

func LoadSigner(path string) (*Signer, error) {
	if runtime.GOOS != "windows" {
		st, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if st.Mode().Perm()&0o077 != 0 {
			return nil, fmt.Errorf("admission: %s is readable by others; run chmod 600 on it", path)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseSigner(string(b))
}

func LoadVerifier(path string) (*Verifier, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseVerifier(string(b))
}
