package cmd

import (
	"path/filepath"

	"github.com/petitorium/petitorium/config"
	gitsync "github.com/petitorium/petitorium/internal/git"
	"github.com/petitorium/petitorium/workspace"
)

// gitSyncDirFor returns the directory a sync operation targets for the given
// workspace. Each workspace-scoped repo lives in its own directory.
func gitSyncDirFor(workspaceName string) string {
	return filepath.Join(config.AppDir, "workspaces", workspaceName)
}

// activeWorkspaceName returns the name of the active workspace.
func activeWorkspaceName(ui *UIOrchestrator) string {
	name := "Default"
	if ui.WorkspaceData != nil && ui.WorkspaceData.Name != "" {
		name = ui.WorkspaceData.Name
	}
	return name
}

// gitSyncConfig combines a per-workspace Git config with its credentials.
func gitSyncConfig(gitCfg workspace.GitConfig, creds workspace.Credentials) gitsync.Config {
	return gitsync.Config{
		RemoteURL: gitCfg.RemoteURL,
		Username:  creds.Username,
		Token:     creds.Token,
		Branch:    gitCfg.Branch,
	}
}

// gitGlobalSyncConfig combines the global Git config with its credentials.
func gitGlobalSyncConfig(gitCfg config.GitConfig, creds workspace.Credentials) gitsync.Config {
	return gitsync.Config{
		RemoteURL: gitCfg.RemoteURL,
		Username:  creds.Username,
		Token:     creds.Token,
		Branch:    gitCfg.Branch,
	}
}

// gitSyncTarget returns the sync directory, sync config, and whether the target
// is the global repo, based on the active workspace's scope.
func gitSyncTarget(ui *UIOrchestrator) (dir string, cfg gitsync.Config, isGlobal bool) {
	name := activeWorkspaceName(ui)
	scope := workspace.SyncScopeGlobal
	if ui.WorkspaceData != nil {
		scope = ui.WorkspaceData.Git.EffectiveScope()
	}

	if scope == workspace.SyncScopeWorkspace {
		var gitCfg workspace.GitConfig
		if ui.WorkspaceData != nil {
			gitCfg = ui.WorkspaceData.Git
		}
		creds, _ := workspace.LoadCredentials(name)
		return gitSyncDirFor(name), gitSyncConfig(gitCfg, creds), false
	}

	creds, _ := workspace.LoadGlobalCredentials()
	return config.AppDir, gitGlobalSyncConfig(config.C.Git, creds), true
}

// globalGitignorePatterns returns the .gitignore entries for the global repo:
// the volatile/sensitive files plus every workspace-scoped directory that has
// its own repository and must be excluded from the global one.
func globalGitignorePatterns() []string {
	patterns := append([]string{}, gitsync.DefaultIgnorePatterns...)
	names, err := workspace.ListWorkspaces()
	if err != nil {
		return patterns
	}
	for _, name := range names {
		if workspace.WorkspaceScope(name) == workspace.SyncScopeWorkspace {
			patterns = append(patterns, filepath.Join("workspaces", name))
		}
	}
	return patterns
}

// syncGlobalRepo refreshes the global repo's .gitignore (so workspace-scoped
// directories are excluded) and then runs the sync.
func syncGlobalRepo(dir string, cfg gitsync.Config) (string, error) {
	if err := gitsync.WriteGitignore(dir, globalGitignorePatterns()); err != nil {
		return "", err
	}
	return gitsync.Sync(dir, cfg)
}

// runSync runs the appropriate sync for a target directory.
func runSync(dir string, cfg gitsync.Config, isGlobal bool) (string, error) {
	if isGlobal {
		return syncGlobalRepo(dir, cfg)
	}
	return gitsync.Sync(dir, cfg)
}
