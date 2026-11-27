package identity

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func mustGen(t *testing.T) *Identity {
	t.Helper()
	i, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func TestIDFormat(t *testing.T) {
	i := mustGen(t)
	if !ValidID(i.ID()) {
		t.Fatalf("invalid id %q", i.ID())
	}
	if len(i.ID()) != IDLen {
		t.Fatalf("want len %d, got %d", IDLen, len(i.ID()))
	}
}

func TestIDDeterministic(t *testing.T) {
	i := mustGen(t)
	if i.ID() != IDFromPublicKey(i.PublicKey()) {
		t.Fatal("id not deterministic")
	}
}

func TestIDsDiffer(t *testing.T) {
	if mustGen(t).ID() == mustGen(t).ID() {
		t.Fatal("two keys produced same id")
	}
}

func TestSignVerify(t *testing.T) {
	i := mustGen(t)
	msg := []byte("challenge")
	sig := i.Sign(msg)
	if !Verify(i.ID(), i.PublicKey(), msg, sig) {
		t.Fatal("valid signature rejected")
	}
}

func TestVerifyRejectsTamperedMessage(t *testing.T) {
	i := mustGen(t)
	sig := i.Sign([]byte("a"))
	if Verify(i.ID(), i.PublicKey(), []byte("b"), sig) {
		t.Fatal("tampered message accepted")
	}
}

func TestVerifyRejectsWrongID(t *testing.T) {
	a, b := mustGen(t), mustGen(t)
	msg := []byte("m")
	sig := a.Sign(msg)
	if Verify(b.ID(), a.PublicKey(), msg, sig) {
		t.Fatal("key accepted for someone else's id")
	}
}

func TestVerifyRejectsBadInputs(t *testing.T) {
	i := mustGen(t)
	sig := i.Sign([]byte("m"))
	if Verify("short", i.PublicKey(), []byte("m"), sig) {
		t.Fatal("invalid id accepted")
	}
	if Verify(i.ID(), i.PublicKey()[:10], []byte("m"), sig) {
		t.Fatal("short public key accepted")
	}
}

func TestValidID(t *testing.T) {
	cases := map[string]bool{
		"": false,
		"UPPERCASEUPPERCASEUPPERCASEUPPERCASEUPPERCASE12": false,
		"../../etc/passwd": false,
	}
	for in, want := range cases {
		if ValidID(in) != want {
			t.Errorf("ValidID(%q) = %v, want %v", in, !want, want)
		}
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "node.key")
	i := mustGen(t)
	if err := i.Save(path); err != nil {
		t.Fatal(err)
	}
	j, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if i.ID() != j.ID() {
		t.Fatal("id changed after reload")
	}
}

func TestSaveRefusesOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "node.key")
	i := mustGen(t)
	if err := i.Save(path); err != nil {
		t.Fatal(err)
	}
	if err := mustGen(t).Save(path); err == nil {
		t.Fatal("overwrite should fail")
	}
}

func TestKeyFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix permissions only")
	}
	path := filepath.Join(t.TempDir(), "node.key")
	if err := mustGen(t).Save(path); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("want 0600, got %v", st.Mode().Perm())
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("loose permissions should be rejected")
	}
}

func TestLoadOrCreateIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "node.key")
	a, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID() != b.ID() {
		t.Fatal("LoadOrCreate returned a different identity")
	}
}

func TestLoadCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "node.key")
	if err := os.WriteFile(path, []byte("not-hex\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("corrupt key should fail")
	}
}
