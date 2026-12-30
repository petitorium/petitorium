package cmd

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/petitorium/petitorium/config"
	gitsync "github.com/petitorium/petitorium/internal/git"
	"github.com/petitorium/petitorium/workspace"
)

const gitModalPageName = "gitConfig"

// gitSyncDirFor returns the directory a sync operation targets for the given
// workspace. Each workspace syncs its own directory as its own repository.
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

// gitSyncDir returns the directory a sync operation targets for the active
// workspace.
func gitSyncDir(ui *UIOrchestrator) string {
	return gitSyncDirFor(activeWorkspaceName(ui))
}

// gitSyncConfig combines the per-workspace Git config with its credentials into
// the sync package's config type.
func gitSyncConfig(gitCfg workspace.GitConfig, creds workspace.Credentials) gitsync.Config {
	return gitsync.Config{
		RemoteURL: gitCfg.RemoteURL,
		Username:  creds.Username,
		Token:     creds.Token,
		Branch:    gitCfg.Branch,
	}
}

// refreshGitSummary updates the sidebar Git panel summary from the active
// workspace's Git config and repository state.
func refreshGitSummary(ui *UIOrchestrator) {
	if ui.GitSummary == nil {
		return
	}
	var gitCfg workspace.GitConfig
	if ui.WorkspaceData != nil {
		gitCfg = ui.WorkspaceData.Git
	}
	if gitCfg.RemoteURL == "" {
		ui.GitSummary.SetText(" Not configured ")
		return
	}
	if !gitsync.Available() {
		ui.GitSummary.SetText("[red] git not found [-:-:-]")
		return
	}
	dir := gitSyncDir(ui)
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
// workspace.
func showGitModal(ui *UIOrchestrator) {
	previousFocus := ui.App.GetFocus()
	if ui.EnterModal != nil {
		ui.EnterModal()
	}

	colors := ui.Colors
	workspaceName := activeWorkspaceName(ui)

	gitCfg := workspace.GitConfig{}
	if ui.WorkspaceData != nil {
		gitCfg = ui.WorkspaceData.Git
	}

	creds, err := workspace.LoadCredentials(workspaceName)
	if err != nil {
		debugLog("git modal: failed to load credentials for %s: %v", workspaceName, err)
		creds = workspace.Credentials{}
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

	remoteInput := newField("Remote URL: ", gitCfg.RemoteURL, 0)
	branchInput := newField("Branch: ", gitCfg.Branch, 0)
	usernameInput := newField("Username: ", creds.Username, 0)
	tokenInput := newField("Token: ", creds.Token, '*')

	autoSyncCheck := tview.NewCheckbox().SetLabel("Auto-sync on save")
	autoSyncCheck.SetBackgroundColor(colors.Background)
	autoSyncCheck.SetFieldBackgroundColor(colors.Background)
	autoSyncCheck.SetLabelColor(colors.Foreground)
	autoSyncCheck.SetChecked(gitCfg.AutoSync)

	form.AddFormItem(remoteInput)
	form.AddFormItem(branchInput)
	form.AddFormItem(usernameInput)
	form.AddFormItem(tokenInput)
	form.AddFormItem(autoSyncCheck)
	form.AddTextView("Warning", "Credentials are stored in a gitignored credentials file. ", 0, 2, true, false)

	readConfig := func() workspace.GitConfig {
		branch := strings.TrimSpace(branchInput.GetText())
		if branch == "" {
			branch = "main"
		}
		return workspace.GitConfig{
			RemoteURL: strings.TrimSpace(remoteInput.GetText()),
			Branch:    branch,
			AutoSync:  autoSyncCheck.IsChecked(),
		}
	}

	readCreds := func() workspace.Credentials {
		return workspace.Credentials{
			Username: strings.TrimSpace(usernameInput.GetText()),
			Token:    strings.TrimSpace(tokenInput.GetText()),
		}
	}

	saveConfig := func() {
		if ui.WorkspaceData == nil {
			return
		}
		ui.WorkspaceData.Git = readConfig()
		if err := workspace.SaveWorkspace(ui.WorkspaceData); err != nil {
			debugLog("git config save: failed to save workspace: %v", err)
		}
		if err := workspace.SaveCredentials(workspaceName, readCreds()); err != nil {
			debugLog("git config save: failed to save credentials: %v", err)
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
		dir := gitSyncDir(ui)
		cfg := gitSyncConfig(ui.WorkspaceData.Git, readCreds())
		closeModal()
		go func() {
			summary, err := gitsync.Sync(dir, cfg)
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
	form.SetBorder(true).SetTitle(" Git Configuration ")

	ui.Pages.RemovePage(gitModalPageName)
	ui.Pages.AddPage(gitModalPageName, createSizedModal(form, modalSizeLarge, colors.Background), true, true)
	ui.App.SetFocus(form)
}
