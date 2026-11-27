package proto

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/thomas666-beast/heimisgard/internal/identity"
)

const (
	TypeChallenge = "challenge"
	TypeHello     = "hello"
	TypeWelcome   = "welcome"
	TypeError     = "error"

	MaxMessageSize      = 4096
	NonceSize           = 32
	MaxNameRunes        = 64
	MaxDescriptionRunes = 500
	MaxAdmissionLen     = 200
)

var (
	ErrVersion     = errors.New("unsupported protocol version")
	ErrType        = errors.New("unexpected message type")
	ErrNonce       = errors.New("invalid nonce")
	ErrPublicKey   = errors.New("invalid public key")
	ErrSignature   = errors.New("invalid signature")
	ErrName        = errors.New("invalid name")
	ErrDescription = errors.New("invalid description")
	ErrAdmission   = errors.New("invalid admission token")
	ErrTooLarge    = errors.New("message too large")
)

type Challenge struct {
	Type    string `json:"type"`
	Version int    `json:"version"`
	Nonce   []byte `json:"nonce"`
}

type Hello struct {
	Type        string `json:"type"`
	Version     int    `json:"version"`
	PublicKey   []byte `json:"public_key"`
	Signature   []byte `json:"signature"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Admission   string `json:"admission,omitempty"`
}

type Welcome struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type ErrorMsg struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func NewChallenge() (Challenge, error) {
	n := make([]byte, NonceSize)
	if _, err := rand.Read(n); err != nil {
		return Challenge{}, fmt.Errorf("nonce: %w", err)
	}
	return Challenge{Type: TypeChallenge, Version: Version, Nonce: n}, nil
}

func SigningPayload(audience string, nonce []byte) []byte {
	var b bytes.Buffer
	b.WriteString("heimisgard/handshake/v1")
	b.WriteByte(0)
	b.WriteString(audience)
	b.WriteByte(0)
	b.Write(nonce)
	return b.Bytes()
}

func ValidateProfile(name, description string) error {
	if !utf8.ValidString(name) || strings.TrimSpace(name) == "" ||
		utf8.RuneCountInString(name) > MaxNameRunes {
		return ErrName
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return ErrName
		}
	}
	if !utf8.ValidString(description) ||
		utf8.RuneCountInString(description) > MaxDescriptionRunes {
		return ErrDescription
	}
	for _, r := range description {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return ErrDescription
		}
	}
	return nil
}

// NewHello is used by the node to answer a relay challenge.
// The optional Admission field is set by the caller afterwards.
func NewHello(id *identity.Identity, audience string, ch Challenge, name, description string) (Hello, error) {
	if ch.Type != TypeChallenge {
		return Hello{}, ErrType
	}
	if ch.Version != Version {
		return Hello{}, ErrVersion
	}
	if len(ch.Nonce) != NonceSize {
		return Hello{}, ErrNonce
	}
	if err := ValidateProfile(name, description); err != nil {
		return Hello{}, err
	}
	return Hello{
		Type:        TypeHello,
		Version:     Version,
		PublicKey:   id.PublicKey(),
		Signature:   id.Sign(SigningPayload(audience, ch.Nonce)),
		Name:        name,
		Description: description,
	}, nil
}

// VerifyHello is used by the relay. It returns the node ID derived from the key.
func VerifyHello(audience string, ch Challenge, h Hello) (string, error) {
	if h.Type != TypeHello {
		return "", ErrType
	}
	if h.Version != Version {
		return "", ErrVersion
	}
	if len(ch.Nonce) != NonceSize {
		return "", ErrNonce
	}
	if err := ValidateProfile(h.Name, h.Description); err != nil {
		return "", err
	}
	if len(h.Admission) > MaxAdmissionLen {
		return "", ErrAdmission
	}
	if len(h.PublicKey) != ed25519.PublicKeySize {
		return "", ErrPublicKey
	}
	id := identity.IDFromPublicKey(h.PublicKey)
	if !identity.Verify(id, h.PublicKey, SigningPayload(audience, ch.Nonce), h.Signature) {
		return "", ErrSignature
	}
	return id, nil
}

func decode[T any](data []byte) (T, error) {
	var v T
	if len(data) > MaxMessageSize {
		return v, ErrTooLarge
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return v, fmt.Errorf("decode: %w", err)
	}
	if dec.More() {
		return v, errors.New("decode: trailing data")
	}
	return v, nil
}

func DecodeChallenge(data []byte) (Challenge, error) {
	c, err := decode[Challenge](data)
	if err == nil && c.Type != TypeChallenge {
		err = ErrType
	}
	return c, err
}

func DecodeHello(data []byte) (Hello, error) {
	h, err := decode[Hello](data)
	if err == nil && h.Type != TypeHello {
		err = ErrType
	}
	return h, err
}

func DecodeWelcome(data []byte) (Welcome, error) {
	w, err := decode[Welcome](data)
	if err == nil && w.Type != TypeWelcome {
		err = ErrType
	}
	return w, err
}

func Encode(v any) ([]byte, error) {
	return json.Marshal(v)
}

func PeekType(data []byte) string {
	var p struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return ""
	}
	return p.Type
}

func DecodeErrorMsg(data []byte) (ErrorMsg, error) {
	e, err := decode[ErrorMsg](data)
	if err == nil && e.Type != TypeError {
		err = ErrType
	}
	return e, err
}
