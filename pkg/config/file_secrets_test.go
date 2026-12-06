package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestApplyFileSecrets(t *testing.T) {
	const key = "DREXA_TEST_KEY"
	keys := []string{key}

	dir := t.TempDir()
	path := filepath.Join(dir, "key")
	if err := os.WriteFile(path, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("reads file into base var and trims whitespace", func(t *testing.T) {
		t.Setenv(key, "")
		t.Setenv(key+"_FILE", path)
		if err := applyFileSecrets(keys); err != nil {
			t.Fatal(err)
		}
		if got := os.Getenv(key); got != "s3cret" {
			t.Fatalf("got %q, want %q", got, "s3cret")
		}
	})

	t.Run("rejects both KEY and KEY_FILE", func(t *testing.T) {
		t.Setenv(key, "inline")
		t.Setenv(key+"_FILE", path)
		if err := applyFileSecrets(keys); err == nil {
			t.Fatal("expected an error when both are set")
		}
	})

	t.Run("fails on missing file", func(t *testing.T) {
		t.Setenv(key, "")
		t.Setenv(key+"_FILE", filepath.Join(dir, "missing"))
		if err := applyFileSecrets(keys); err == nil {
			t.Fatal("expected an error for a missing file")
		}
	})

	t.Run("ignores keys not in the list", func(t *testing.T) {
		t.Setenv("DREXA_OTHER", "")
		t.Setenv("DREXA_OTHER_FILE", path)
		if err := applyFileSecrets(keys); err != nil {
			t.Fatal(err)
		}
		if got := os.Getenv("DREXA_OTHER"); got != "" {
			t.Fatalf("unlisted key was resolved: %q", got)
		}
	})
}
