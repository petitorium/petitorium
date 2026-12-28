package cmd

import (
	"sync"
	"time"

	"github.com/petitorium/petitorium/config"
	gitsync "github.com/petitorium/petitorium/internal/git"
	"github.com/petitorium/petitorium/workspace"
)

// installAutoSyncHook wires the workspace persistence layer to the debounced
// auto-sync scheduler. It is called once the app is fully initialized.
func installAutoSyncHook(ui *UIOrchestrator) {
	workspace.SaveHook = func(workspaceName string) {
		scheduleAutoSync(ui, gitSyncDirFor(workspaceName))
	}
	workspace.SaveManagerHook = func() {
		// The workspace registry (workspaces.yaml) lives at the config root, so
		// it is only part of a sync under the "global" scope.
		if config.C.Git.SyncScope == "global" {
			scheduleAutoSync(ui, config.AppDir)
		}
	}
}

// Auto-sync is a debounced background commit+push that runs after saves when
// config.C.Git.AutoSync is enabled. It is driven by the workspace save hooks,
// which the UI installs once the app is fully initialized (so startup
// migrations never trigger a sync).
var (
	autoSyncMu    sync.Mutex
	autoSyncTimer *time.Timer
	autoSyncing   bool
)

const autoSyncDebounce = 1500 * time.Millisecond

// scheduleAutoSync debounces a sync request for dir. Rapid successive saves
// collapse into a single sync after a short quiet period.
func scheduleAutoSync(ui *UIOrchestrator, dir string) {
	if !config.C.Git.AutoSync || dir == "" {
		return
	}

	autoSyncMu.Lock()
	defer autoSyncMu.Unlock()

	if autoSyncTimer != nil {
		autoSyncTimer.Stop()
	}
	autoSyncTimer = time.AfterFunc(autoSyncDebounce, func() {
		runAutoSync(ui, dir)
	})
}

// runAutoSync performs the actual sync. It is safe to call from a timer
// goroutine; UI updates are queued back onto the draw loop.
func runAutoSync(ui *UIOrchestrator, dir string) {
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

	cfg := gitsync.Config{
		RemoteURL: config.C.Git.RemoteURL,
		Username:  config.C.Git.Username,
		Token:     config.C.Git.Token,
		Branch:    config.C.Git.Branch,
	}

	if _, err := gitsync.Sync(dir, cfg); err != nil {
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
