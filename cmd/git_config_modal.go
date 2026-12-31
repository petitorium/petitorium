package cmd

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/petitorium/petitorium/config"
	gitsync "github.com/petitorium/petitorium/internal/git"
	"github.com/petitorium/petitorium/workspace"
)

const gitModalPageName = "gitConfig"

// refreshGitSummary updates the sidebar Git panel summary from the active
// workspace's effective scope, config and repository state.
func refreshGitSummary(ui *UIOrchestrator) {
	if ui.GitSummary == nil {
		return
	}
	dir, cfg, _ := gitSyncTarget(ui)
	if cfg.RemoteURL == "" {
		ui.GitSummary.SetText(" Not configured ")
		return
	}
	if !gitsync.Available() {
		ui.GitSummary.SetText("[red] git not found [-:-:-]")
		return
	}
	if !gitsync.IsRepository(dir) {
		ui.GitSummary.SetText(" Ready (no repo yet) ")
		return
	}
	dirty, err := gitsync.Status(dir)
	if err != nil {
		ui.GitSummary.SetText(fmt.Sprintf("[red] %s [-:-:-]", err.Error()))
		return
	}
	if dirty {
		ui.GitSummary.SetText(" [yellow]Changes pending[-:-:-] ")
	} else {
		ui.GitSummary.SetText(" In sync ")
	}
}

// showGitModal opens the Git synchronization configuration form for the active
// workspace. A scope toggle chooses between the workspace's own repository and
// the shared global repository.
func showGitModal(ui *UIOrchestrator) {
	previousFocus := ui.App.GetFocus()
	if ui.EnterModal != nil {
		ui.EnterModal()
	}

	colors := ui.Colors
	workspaceName := activeWorkspaceName(ui)
	ws := ui.WorkspaceData

	scope := workspace.SyncScopeGlobal
	if ws != nil {
		scope = ws.Git.EffectiveScope()
	}

	form := tview.NewForm()
	form.SetBackgroundColor(colors.Background)
	form.SetBorderColor(colors.BorderFocus)
	form.SetTitleColor(colors.Title)
	form.SetFieldBackgroundColor(colors.Border)
	form.SetFieldTextColor(colors.Foreground)
	form.SetLabelColor(colors.Foreground)
	form.SetButtonBackgroundColor(colors.Background)
	form.SetButtonTextColor(colors.Foreground)

	newField := func(label, value string, mask rune) *tview.InputField {
		inp := tview.NewInputField().SetLabel(label).SetText(value).SetFieldWidth(58)
		inp.SetBackgroundColor(colors.Background)
		inp.SetFieldTextColor(colors.Foreground)
		inp.SetLabelColor(colors.Foreground)
		if mask != 0 {
			inp.SetMaskCharacter(mask)
		}
		return inp
	}

	remoteInput := newField("Remote URL: ", "", 0)
	branchInput := newField("Branch: ", "", 0)
	usernameInput := newField("Username: ", "", 0)
	tokenInput := newField("Token: ", "", '*')

	autoSyncCheck := tview.NewCheckbox().SetLabel("Auto-sync on save")
	autoSyncCheck.SetBackgroundColor(colors.Background)
	autoSyncCheck.SetFieldBackgroundColor(colors.Background)
	autoSyncCheck.SetLabelColor(colors.Foreground)

	scopeOptions := []string{workspace.SyncScopeGlobal, workspace.SyncScopeWorkspace}
	scopeDropdown := tview.NewDropDown().SetLabel("Sync scope: ")
	scopeDropdown.SetOptions(scopeOptions, nil)
	scopeDropdown.SetFieldBackgroundColor(colors.Background)
	scopeDropdown.SetBackgroundColor(colors.Background)
	scopeDropdown.SetFieldTextColor(colors.Foreground)
	scopeDropdown.SetLabelColor(colors.Foreground)
	for i, opt := range scopeOptions {
		if opt == scope {
			scopeDropdown.SetCurrentOption(i)
			break
		}
	}

	// populateFields loads the config and credentials for the given scope.
	populateFields := func(scope string) {
		switch scope {
		case workspace.SyncScopeWorkspace:
			var gitCfg workspace.GitConfig
			if ws != nil {
				gitCfg = ws.Git
			}
			remoteInput.SetText(gitCfg.RemoteURL)
			branchInput.SetText(gitCfg.Branch)
			autoSyncCheck.SetChecked(gitCfg.AutoSync)
			creds, err := workspace.LoadCredentials(workspaceName)
			if err != nil {
				debugLog("git modal: failed to load credentials for %s: %v", workspaceName, err)
				creds = workspace.Credentials{}
			}
			usernameInput.SetText(creds.Username)
			tokenInput.SetText(creds.Token)
		default:
			remoteInput.SetText(config.C.Git.RemoteURL)
			branchInput.SetText(config.C.Git.Branch)
			autoSyncCheck.SetChecked(config.C.Git.AutoSync)
			creds, err := workspace.LoadGlobalCredentials()
			if err != nil {
				debugLog("git modal: failed to load global credentials: %v", err)
				creds = workspace.Credentials{}
			}
			usernameInput.SetText(creds.Username)
			tokenInput.SetText(creds.Token)
		}
	}
	populateFields(scope)

	scopeDropdown.SetSelectedFunc(func(text string, index int) {
		populateFields(text)
	})

	form.AddFormItem(newFormDropDown(scopeDropdown, colors))
	form.AddFormItem(remoteInput)
	form.AddFormItem(branchInput)
	form.AddFormItem(usernameInput)
	form.AddFormItem(tokenInput)
	form.AddFormItem(autoSyncCheck)
	form.AddTextView("Warning", "Credentials are stored in a gitignored credentials file. ", 0, 2, true, false)

	readScope := func() string {
		_, s := scopeDropdown.GetCurrentOption()
		return s
	}

	readCreds := func() workspace.Credentials {
		return workspace.Credentials{
			Username: strings.TrimSpace(usernameInput.GetText()),
			Token:    strings.TrimSpace(tokenInput.GetText()),
		}
	}

	saveConfig := func() {
		if ws == nil {
			return
		}
		branch := strings.TrimSpace(branchInput.GetText())
		if branch == "" {
			branch = "main"
		}
		remote := strings.TrimSpace(remoteInput.GetText())
		autoSync := autoSyncCheck.IsChecked()
		creds := readCreds()

		if readScope() == workspace.SyncScopeWorkspace {
			ws.Git = workspace.GitConfig{
				RemoteURL: remote,
				Branch:    branch,
				AutoSync:  autoSync,
				Scope:     workspace.SyncScopeWorkspace,
			}
			if err := workspace.SaveWorkspace(ws); err != nil {
				debugLog("git config save: failed to save workspace: %v", err)
			}
			if err := workspace.SaveCredentials(workspaceName, creds); err != nil {
				debugLog("git config save: failed to save credentials: %v", err)
			}
		} else {
			// Keep the workspace's own repo settings; only flip its scope.
			ws.Git.Scope = workspace.SyncScopeGlobal
			if err := workspace.SaveWorkspace(ws); err != nil {
				debugLog("git config save: failed to save workspace: %v", err)
			}
			config.C.Git = config.GitConfig{RemoteURL: remote, Branch: branch, AutoSync: autoSync}
			if err := config.SaveConfig(&config.C); err != nil {
				debugLog("git config save: failed to save config: %v", err)
			}
			if err := workspace.SaveGlobalCredentials(creds); err != nil {
				debugLog("git config save: failed to save global credentials: %v", err)
			}
		}
		refreshGitSummary(ui)
	}

	closeModal := func() {
		ui.Pages.RemovePage(gitModalPageName)
		ui.Pages.SwitchToPage("main")
		if ui.ExitModal != nil {
			ui.ExitModal()
		}
		if ui.GitConfigButton != nil {
			ui.App.SetFocus(ui.GitConfigButton)
		} else if previousFocus != nil {
			ui.App.SetFocus(previousFocus)
		}
	}

	form.AddButton("Save", func() {
		saveConfig()
		closeModal()
	})

	form.AddButton("Sync Now", func() {
		saveConfig()
		dir, cfg, isGlobal := gitSyncTarget(ui)
		closeModal()
		go func() {
			summary, err := runSync(dir, cfg, isGlobal)
			ui.App.QueueUpdateDraw(func() {
				refreshGitSummary(ui)
				if err != nil {
					showErrorModalWithFocus(ui.App, ui.Pages, "Git sync failed: "+err.Error(), ui.GitConfigButton, colors)
					return
				}
				showSuccessModalWithFocus(ui.App, ui.Pages, "Git sync complete: "+summary, ui.GitConfigButton, colors)
			})
		}()
	})

	form.AddButton("Cancel", closeModal)

	form.SetCancelFunc(closeModal)
	form.SetButtonActivatedStyle(tcell.StyleDefault.Background(colors.Border).Foreground(colors.Foreground))
	form.SetBorder(true).SetTitle(" Git Configuration: " + workspaceName + " ")

	ui.Pages.RemovePage(gitModalPageName)
	ui.Pages.AddPage(gitModalPageName, createSizedModal(form, modalSizeLarge, colors.Background), true, true)
	ui.App.SetFocus(form)
}
