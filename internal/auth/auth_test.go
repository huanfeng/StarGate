package auth

import (
	"path/filepath"
	"testing"

	"pgm/internal/store"
)

func TestPasswordPolicy(t *testing.T) {
	for _, bad := range []string{"", "short1A!", "alllowercaseletters", "Admin123456"[:0] + "admin123456"} {
		if ValidatePassword(bad, false) == nil {
			t.Fatalf("%q should be rejected", bad)
		}
	}
	if err := ValidatePassword("Str0ng-Passw0rd", false); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePassword("1", true); err != nil {
		t.Fatal("weak allowed in dev mode")
	}
	if ValidatePassword("", true) == nil {
		t.Fatal("empty never allowed")
	}
	if err := ValidatePassword(RandomPassword(), false); err != nil {
		t.Fatalf("generated password must pass policy: %v", err)
	}
}

func TestHashVerify(t *testing.T) {
	a, err := Hash("Str0ng-Passw0rd")
	if err != nil {
		t.Fatal(err)
	}
	if !Verify(a, "Str0ng-Passw0rd") || Verify(a, "wrong") {
		t.Fatal("verify")
	}
}

func TestEnsureAndSet(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "s.json"))
	gen, err := Ensure(st, "", "", false)
	if err != nil || gen == "" || st.D.Auth.Username != "admin" {
		t.Fatalf("%v %q", err, gen)
	}
	if g2, _ := Ensure(st, "x", "y", false); g2 != "" {
		t.Fatal("must not recreate")
	}
	st2, _ := store.Open(filepath.Join(t.TempDir(), "s2.json"))
	if _, err := Ensure(st2, "me", "weak", false); err == nil {
		t.Fatal("weak env password rejected by default")
	}
	if _, err := Ensure(st2, "me", "weak", true); err != nil || st2.D.Auth.Username != "me" {
		t.Fatal("weak allowed with dev flag")
	}
	if err := SetCredentials(st2, "bob", "Str0ng-Passw0rd", false); err != nil || !Verify(st2.D.Auth, "Str0ng-Passw0rd") {
		t.Fatal("set credentials")
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(3, 1<<40)
	for i := 0; i < 3; i++ {
		l.Fail("ip")
	}
	if !l.Blocked("ip") || l.Blocked("other") {
		t.Fatal("limiter")
	}
}
