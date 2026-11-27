package proto

import (
	"errors"
	"strings"
	"testing"

	"github.com/thomas666-beast/heimisgard/internal/identity"
)

func TestHelloAdmissionField(t *testing.T) {
	id, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	ch, err := NewChallenge()
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHello(id, "relay.test", ch, "N", "d")
	if err != nil {
		t.Fatal(err)
	}

	raw, _ := Encode(h)
	if strings.Contains(string(raw), "admission") {
		t.Fatal("an empty admission field must be omitted so old relays still accept the hello")
	}

	h.Admission = "hmgadm1.abc"
	raw, _ = Encode(h)
	got, err := DecodeHello(raw)
	if err != nil || got.Admission != "hmgadm1.abc" {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	if _, err := VerifyHello("relay.test", ch, h); err != nil {
		t.Fatalf("hello with token rejected: %v", err)
	}

	h.Admission = strings.Repeat("x", MaxAdmissionLen+1)
	if _, err := VerifyHello("relay.test", ch, h); !errors.Is(err, ErrAdmission) {
		t.Fatalf("oversized token: %v", err)
	}
}
