package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuthenticatedURL(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		username string
		token    string
		want     string
	}{
		{
			name:     "no credentials",
			raw:      "https://github.com/user/repo.git",
			username: "",
			token:    "",
			want:     "https://github.com/user/repo.git",
		},
		{
			name:     "token only",
			raw:      "https://github.com/user/repo.git",
			username: "",
			token:    "secret",
			want:     "https://:secret@github.com/user/repo.git",
		},
		{
			name:     "username and token",
			raw:      "https://github.com/user/repo.git",
			username: "alice",
			token:    "secret",
			want:     "https://alice:secret@github.com/user/repo.git",
		},
		{
			name:     "ssh is left untouched",
			raw:      "git@github.com:user/repo.git",
			username: "alice",
			token:    "secret",
			want:     "git@github.com:user/repo.git",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := AuthenticatedURL(tc.raw, tc.username, tc.token)
			if got != tc.want {
				t.Fatalf("AuthenticatedURL(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestEnsureGitignore(t *testing.T) {
	dir := t.TempDir()
	if err := EnsureGitignore(dir); err != nil {
		t.Fatalf("EnsureGitignore: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatalf("read .gitignore: %v", err)
	}
	for _, pattern := range DefaultIgnorePatterns {
		if !strings.Contains(string(data), pattern) {
			t.Fatalf(".gitignore missing pattern %q:\n%s", pattern, data)
		}
	}

	// Writing again must be a no-op (does not error and does not overwrite).
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("custom\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureGitignore(dir); err != nil {
		t.Fatalf("EnsureGitignore second call: %v", err)
	}
	data, _ = os.ReadFile(filepath.Join(dir, ".gitignore"))
	if strings.TrimSpace(string(data)) != "custom" {
		t.Fatalf("EnsureGitignore overwrote existing .gitignore: %q", data)
	}
}
