// Package git wraps the git CLI with the minimal operations Petitorium needs
// for synchronization. All commands run with GIT_TERMINAL_PROMPT=0 so a missing
// credential fails fast instead of hanging the TUI on an interactive prompt.
package git

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
)

// Config is the subset of the application Git config needed to run sync
// operations against a directory.
type Config struct {
	RemoteURL string
	Username  string
	Token     string
	Branch    string
}

// Available reports whether the git binary is on PATH.
func Available() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

func run(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// IsRepository reports whether dir is (or is inside) a git repository.
func IsRepository(dir string) bool {
	_, err := run(dir, "rev-parse", "--is-inside-work-tree")
	return err == nil
}

// Init creates a new repository in dir.
func Init(dir string) error {
	if _, err := run(dir, "init"); err != nil {
		return err
	}
	return nil
}

// RemoteURL returns the configured "origin" remote, or an empty string.
func RemoteURL(dir string) string {
	out, err := run(dir, "remote", "get-url", "origin")
	if err != nil {
		return ""
	}
	return out
}

// SetRemote sets the "origin" remote, adding or replacing it as needed.
func SetRemote(dir, remoteURL string) error {
	if remoteURL == "" {
		return nil
	}
	if _, err := run(dir, "remote", "remove", "origin"); err != nil {
		// No existing remote is fine.
	}
	if _, err := run(dir, "remote", "add", "origin", remoteURL); err != nil {
		return err
	}
	return nil
}

// Status reports whether dir has uncommitted changes.
func Status(dir string) (bool, error) {
	out, err := run(dir, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return out != "", nil
}

// CommitAll stages and commits every change in dir. It returns nil when there
// is nothing to commit.
func CommitAll(dir, message string) error {
	if _, err := run(dir, "add", "-A"); err != nil {
		return err
	}
	out, err := run(dir, "commit", "-m", message)
	if err != nil && !strings.Contains(out, "nothing to commit") {
		return fmt.Errorf("commit failed: %s", out)
	}
	return nil
}

// Push pushes the current branch to origin (or to remoteURL when provided).
// remoteURL is used verbatim and is never persisted, so credentials embedded in
// it do not leak into .git/config.
func Push(dir, remoteURL string) error {
	args := []string{"push", "-u"}
	if remoteURL != "" {
		args = append(args, remoteURL, "HEAD")
	} else {
		args = append(args, "origin", "HEAD")
	}
	if _, err := run(dir, args...); err != nil {
		return err
	}
	return nil
}

// Pull fetches and integrates the remote branch. It is best-effort: a remote
// that does not exist yet (first push) is not an error.
func Pull(dir string) error {
	_, err := run(dir, "pull", "--rebase")
	if err != nil {
		return err
	}
	return nil
}

// Clone clones remoteURL into dir (dir must not exist or be empty).
func Clone(remoteURL, dir string) error {
	if _, err := run("", "clone", remoteURL, dir); err != nil {
		return err
	}
	return nil
}

// AuthenticatedURL injects username/token into an HTTPS remote URL so network
// operations can use a personal access token without an interactive prompt.
// SSH URLs are returned unchanged.
func AuthenticatedURL(rawURL, username, token string) string {
	if rawURL == "" || (username == "" && token == "") {
		return rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	if u.Scheme == "ssh" || u.Scheme == "git" {
		return rawURL
	}
	if username != "" || token != "" {
		u.User = url.UserPassword(username, token)
	}
	return u.String()
}

// DefaultIgnorePatterns are the volatile/sensitive paths excluded from sync.
// They are written to a .gitignore on the first sync so logs, UI expansion
// state, and migration backups never end up in version control.
var DefaultIgnorePatterns = []string{
	"petitorium.log",
	"expansion_state.yaml",
	"*.backup",
	"credentials.yaml",
}

// EnsureGitignore writes a .gitignore to dir if one does not already exist.
func EnsureGitignore(dir string) error {
	path := dir + string(os.PathSeparator) + ".gitignore"
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	return WriteGitignore(dir, DefaultIgnorePatterns)
}

// WriteGitignore writes the given patterns to dir/.gitignore, overwriting any
// existing file. Used for repos whose ignore list changes over time (e.g. the
// global repo excludes workspace-scoped directories).
func WriteGitignore(dir string, patterns []string) error {
	content := strings.Join(patterns, "\n") + "\n"
	return os.WriteFile(dir+string(os.PathSeparator)+".gitignore", []byte(content), 0o644)
}

// Sync runs the full synchronization flow for dir and returns a short summary
// of the outcome. It never prompts: with no remote configured it only commits,
// and any network failure is returned as an error.
func Sync(dir string, cfg Config) (string, error) {
	if !Available() {
		return "", errors.New("git is not installed or not on PATH")
	}
	if !IsRepository(dir) {
		// Initialize a fresh repository. Cloning an existing remote into a
		// populated directory is out of scope for the first sync; use "git
		// clone" externally if you need to adopt an existing history.
		if err := Init(dir); err != nil {
			return "", err
		}
	}

	if err := EnsureGitignore(dir); err != nil {
		return "", err
	}

	if err := SetRemote(dir, cfg.RemoteURL); err != nil {
		return "", err
	}

	steps := []string{}

	if cfg.RemoteURL != "" {
		// Best-effort pull to reduce push rejections; a fresh repo has no
		// upstream yet so this is allowed to fail.
		if err := Pull(dir); err == nil {
			steps = append(steps, "pulled")
		}
	}

	if err := CommitAll(dir, "petitorium sync"); err != nil {
		return "", err
	}
	steps = append(steps, "committed")

	if cfg.RemoteURL != "" {
		authURL := AuthenticatedURL(cfg.RemoteURL, cfg.Username, cfg.Token)
		if err := Push(dir, authURL); err != nil {
			return "", err
		}
		steps = append(steps, "pushed")
	}

	return strings.Join(steps, ", "), nil
}
