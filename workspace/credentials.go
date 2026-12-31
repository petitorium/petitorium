package workspace

import (
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/petitorium/petitorium/config"
)

// getCredentialsFilePath returns the path to the gitignored credentials file.
// It lives at the config root, outside any workspace directory, so tokens are
// never committed to a workspace repository.
func getCredentialsFilePath() string {
	return filepath.Join(config.AppDir, "credentials.yaml")
}

// globalCredentialsKey is the reserved key under which the global repository's
// credentials are stored.
const globalCredentialsKey = "__global__"

// LoadCredentials returns the credentials for the given workspace, or empty
// credentials if none have been saved.
func LoadCredentials(workspaceName string) (Credentials, error) {
	return loadCredentials(workspaceName)
}

// LoadGlobalCredentials returns the credentials for the global repository.
func LoadGlobalCredentials() (Credentials, error) {
	return loadCredentials(globalCredentialsKey)
}

// SaveCredentials persists the credentials for the given workspace. Passing an
// empty Credentials removes the entry.
func SaveCredentials(workspaceName string, creds Credentials) error {
	return saveCredentials(workspaceName, creds)
}

// SaveGlobalCredentials persists the credentials for the global repository.
func SaveGlobalCredentials(creds Credentials) error {
	return saveCredentials(globalCredentialsKey, creds)
}

func loadCredentials(key string) (Credentials, error) {
	path := getCredentialsFilePath()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Credentials{}, nil
		}
		return Credentials{}, err
	}

	var all map[string]Credentials
	if err := yaml.Unmarshal(data, &all); err != nil {
		return Credentials{}, err
	}
	return all[key], nil
}

func saveCredentials(key string, creds Credentials) error {
	path := getCredentialsFilePath()

	all := map[string]Credentials{}
	if data, err := os.ReadFile(path); err == nil {
		_ = yaml.Unmarshal(data, &all)
	}

	if creds.Username == "" && creds.Token == "" {
		delete(all, key)
	} else {
		all[key] = creds
	}

	data, err := yaml.Marshal(all)
	if err != nil {
		return err
	}

	// Credentials contain secrets, so restrict file permissions.
	return writeFileAtomic(path, data, 0o600)
}
