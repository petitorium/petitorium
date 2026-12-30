package cmd

import (
	"sync"
	"time"

	gitsync "github.com/petitorium/petitorium/internal/git"
	"github.com/petitorium/petitorium/workspace"
)

// installAutoSyncHook wires the workspace persistence layer to the debounced
// auto-sync scheduler. It is called once the app is fully initialized.
func installAutoSyncHook(ui *UIOrchestrator) {
	workspace.SaveHook = func(ws *workspace.Workspace) {
		if ws == nil {
			return
		}
		scheduleAutoSync(ui, ws.Git, ws.Name)
	}
}

// Auto-sync is a debounced background commit+push that runs after saves when
// the saved workspace has Git auto-sync enabled. It is driven by
// workspace.SaveHook, which the UI installs once the app is fully initialized
// (so startup migrations never trigger a sync).
var (
	autoSyncMu    sync.Mutex
	autoSyncTimer *time.Timer
	autoSyncing   bool
)

const autoSyncDebounce = 1500 * time.Millisecond

// scheduleAutoSync debounces a sync request for the given workspace. Rapid
// successive saves collapse into a single sync after a short quiet period.
func scheduleAutoSync(ui *UIOrchestrator, gitCfg workspace.GitConfig, workspaceName string) {
	if !gitCfg.AutoSync || workspaceName == "" {
		return
	}

	autoSyncMu.Lock()
	defer autoSyncMu.Unlock()

	if autoSyncTimer != nil {
		autoSyncTimer.Stop()
	}
	autoSyncTimer = time.AfterFunc(autoSyncDebounce, func() {
		runAutoSync(ui, gitCfg, workspaceName)
	})
}

// runAutoSync performs the actual sync. It is safe to call from a timer
// goroutine; UI updates are queued back onto the draw loop.
func runAutoSync(ui *UIOrchestrator, gitCfg workspace.GitConfig, workspaceName string) {
	autoSyncMu.Lock()
	if autoSyncing {
		autoSyncMu.Unlock()
		return
	}
	autoSyncing = true
	autoSyncMu.Unlock()

	defer func() {
		autoSyncMu.Lock()
		autoSyncing = false
		autoSyncMu.Unlock()
	}()

	dir := gitSyncDirFor(workspaceName)

	creds, err := workspace.LoadCredentials(workspaceName)
	if err != nil {
		debugLog("git auto-sync: failed to load credentials for %s: %v", workspaceName, err)
		creds = workspace.Credentials{}
	}

	if _, err := gitsync.Sync(dir, gitSyncConfig(gitCfg, creds)); err != nil {
		// Background auto-sync failures are not surfaced as modals (they would
		// interrupt typing); they are logged and reflected in the summary.
		debugLog("git auto-sync failed for %s: %v", dir, err)
	}

	if ui != nil {
		ui.App.QueueUpdateDraw(func() {
			refreshGitSummary(ui)
		})
	}
}
