package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
)

const IDLen = 52

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

type Identity struct {
	priv ed25519.PrivateKey
}

func Generate() (*Identity, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate key: %w", err)
	}
	return &Identity{priv: priv}, nil
}

func (i *Identity) PublicKey() ed25519.PublicKey {
	return i.priv.Public().(ed25519.PublicKey)
}

func (i *Identity) ID() string {
	return IDFromPublicKey(i.PublicKey())
}

func (i *Identity) Sign(msg []byte) []byte {
	return ed25519.Sign(i.priv, msg)
}

func IDFromPublicKey(pub ed25519.PublicKey) string {
	h := sha256.Sum256(pub)
	return strings.ToLower(b32.EncodeToString(h[:]))
}

func ValidID(id string) bool {
	if len(id) != IDLen {
		return false
	}
	for _, c := range id {
		if !((c >= 'a' && c <= 'z') || (c >= '2' && c <= '7')) {
			return false
		}
	}
	return true
}

// Verify checks that pub belongs to id and that sig is a valid signature of msg.
func Verify(id string, pub ed25519.PublicKey, msg, sig []byte) bool {
	if len(pub) != ed25519.PublicKeySize || !ValidID(id) {
		return false
	}
	if IDFromPublicKey(pub) != id {
		return false
	}
	return ed25519.Verify(pub, msg, sig)
}

// Save writes the seed to path. It fails if the file already exists.
func (i *Identity) Save(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create key file: %w", err)
	}
	defer f.Close()
	if _, err := f.WriteString(hex.EncodeToString(i.priv.Seed()) + "\n"); err != nil {
		return fmt.Errorf("write key file: %w", err)
	}
	return f.Close()
}

func Load(path string) (*Identity, error) {
	if runtime.GOOS != "windows" {
		st, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if st.Mode().Perm()&0o077 != 0 {
			return nil, fmt.Errorf("key file %s is too permissive (%v), want 0600", path, st.Mode().Perm())
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := hex.DecodeString(strings.TrimSpace(string(data)))
	if err != nil {
		return nil, fmt.Errorf("decode key file: %w", err)
	}
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("key file has wrong seed length")
	}
	return &Identity{priv: ed25519.NewKeyFromSeed(seed)}, nil
}

// LoadOrCreate loads the key at path, or creates and saves a new one.
func LoadOrCreate(path string) (*Identity, error) {
	id, err := Load(path)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	id, err = Generate()
	if err != nil {
		return nil, err
	}
	if err := id.Save(path); err != nil {
		return nil, err
	}
	return id, nil
}
