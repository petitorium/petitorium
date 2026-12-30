package workspace

import (
	"os"
	"reflect"
	"testing"
)

func TestCredentialsRoundTrip(t *testing.T) {
	useTempAppDir(t)

	creds := Credentials{Username: "alice", Token: "secret"}
	if err := SaveCredentials("ws1", creds); err != nil {
		t.Fatalf("SaveCredentials: %v", err)
	}

	got, err := LoadCredentials("ws1")
	if err != nil {
		t.Fatalf("LoadCredentials: %v", err)
	}
	if !reflect.DeepEqual(got, creds) {
		t.Fatalf("credentials round-trip mismatch: got %+v want %+v", got, creds)
	}

	// An unknown workspace returns empty credentials.
	empty, err := LoadCredentials("ws2")
	if err != nil {
		t.Fatalf("LoadCredentials(ws2): %v", err)
	}
	if empty != (Credentials{}) {
		t.Fatalf("expected empty credentials, got %+v", empty)
	}

	// Saving empty credentials removes the entry.
	if err := SaveCredentials("ws1", Credentials{}); err != nil {
		t.Fatalf("SaveCredentials(empty): %v", err)
	}
	got, err = LoadCredentials("ws1")
	if err != nil {
		t.Fatalf("LoadCredentials after delete: %v", err)
	}
	if got != (Credentials{}) {
		t.Fatalf("expected empty credentials after delete, got %+v", got)
	}

	// The credentials file must be owner-only.
	info, err := os.Stat(getCredentialsFilePath())
	if err != nil {
		t.Fatalf("stat credentials file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("credentials file mode = %o, want 600", info.Mode().Perm())
	}
}
