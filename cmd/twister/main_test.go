package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGetenvFirst_prefersFirstSet(t *testing.T) {
	t.Setenv("TWISTER_A", "")
	t.Setenv("TWISTER_B", "from-b")
	t.Setenv("TWISTER_C", "from-c")

	if got := getenvFirst([]string{"TWISTER_A", "TWISTER_B", "TWISTER_C"}, "fallback"); got != "from-b" {
		t.Fatalf("got %q, want from-b", got)
	}
}

func TestGetenvFirst_fallback(t *testing.T) {
	t.Setenv("TWISTER_ONLY_EMPTY", "")

	if got := getenvFirst([]string{"TWISTER_ONLY_EMPTY", "ALSO_UNSET_XYZ"}, "fallback"); got != "fallback" {
		t.Fatalf("got %q, want fallback", got)
	}
}

func TestGetenvFirst_firstKeyWins(t *testing.T) {
	t.Setenv("P_FIRST", "one")
	t.Setenv("P_SECOND", "two")

	if got := getenvFirst([]string{"P_FIRST", "P_SECOND"}, "x"); got != "one" {
		t.Fatalf("got %q", got)
	}
}

func TestLoadOrCreateConsolePasswordPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), consolePasswordFile)

	first, created, err := loadOrCreateConsolePassword(path)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("expected a new password on first start")
	}
	if len(first) < 12 {
		t.Fatalf("generated password too short: %q", first)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("password file mode %o, want 0600", fi.Mode().Perm())
	}

	second, created, err := loadOrCreateConsolePassword(path)
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Fatal("expected existing password to be reused")
	}
	if second != first {
		t.Fatalf("password changed across restart: %q vs %q", first, second)
	}
}

func TestLoadOrCreateConsolePasswordReplacesInvalidFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), consolePasswordFile)
	if err := os.WriteFile(path, []byte("short\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, created, err := loadOrCreateConsolePassword(path)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("expected invalid file to be replaced")
	}
	if got == "short" || len(got) < 12 {
		t.Fatalf("got %q", got)
	}
	reloaded, created, err := loadOrCreateConsolePassword(path)
	if err != nil {
		t.Fatal(err)
	}
	if created || reloaded != got {
		t.Fatalf("reload: created=%v got %q want %q", created, reloaded, got)
	}
}
