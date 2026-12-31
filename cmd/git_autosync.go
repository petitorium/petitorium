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
	workspace.SaveHook = func(ws *workspace.Workspace) {
		if ws == nil {
			return
		}
		if ws.Git.EffectiveScope() == workspace.SyncScopeWorkspace {
			if !ws.Git.AutoSync {
				return
			}
			creds, _ := workspace.LoadCredentials(ws.Name)
			scheduleAutoSync(ui, gitSyncDirFor(ws.Name), gitSyncConfig(ws.Git, creds), false)
			return
		}
		if !config.C.Git.AutoSync {
			return
		}
		creds, _ := workspace.LoadGlobalCredentials()
		scheduleAutoSync(ui, config.AppDir, gitGlobalSyncConfig(config.C.Git, creds), true)
	}
}

// Auto-sync is a debounced background commit+push that runs after saves when
// the saved workspace has Git auto-sync enabled (for its effective scope). It
// is driven by workspace.SaveHook, which the UI installs once the app is fully
// initialized (so startup migrations never trigger a sync).
var (
	autoSyncMu    sync.Mutex
	autoSyncTimer *time.Timer
	autoSyncing   bool
)

const autoSyncDebounce = 1500 * time.Millisecond

// scheduleAutoSync debounces a sync request. Rapid successive saves collapse
// into a single sync after a short quiet period.
func scheduleAutoSync(ui *UIOrchestrator, dir string, cfg gitsync.Config, isGlobal bool) {
	if dir == "" {
		return
	}

	autoSyncMu.Lock()
	defer autoSyncMu.Unlock()

	if autoSyncTimer != nil {
		autoSyncTimer.Stop()
	}
	autoSyncTimer = time.AfterFunc(autoSyncDebounce, func() {
		runAutoSync(ui, dir, cfg, isGlobal)
	})
}

// runAutoSync performs the actual sync. It is safe to call from a timer
// goroutine; UI updates are queued back onto the draw loop.
func runAutoSync(ui *UIOrchestrator, dir string, cfg gitsync.Config, isGlobal bool) {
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

	if _, err := runSync(dir, cfg, isGlobal); err != nil {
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
