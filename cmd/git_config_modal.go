package cmd

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/petitorium/petitorium/config"
	gitsync "github.com/petitorium/petitorium/internal/git"
)

const gitModalPageName = "gitConfig"

// gitSyncDir returns the directory a sync operation targets for the current
// config scope.
// gitSyncDirFor returns the directory a sync operation targets for the current
// config scope and the given workspace name.
func gitSyncDirFor(workspaceName string) string {
	if config.C.Git.SyncScope == "global" {
		return config.AppDir
	}
	return filepath.Join(config.AppDir, "workspaces", workspaceName)
}

// gitSyncDir returns the directory a sync operation targets for the current
// config scope and the active workspace.
func gitSyncDir(ui *UIOrchestrator) string {
	name := "Default"
	if ui.WorkspaceData != nil && ui.WorkspaceData.Name != "" {
		name = ui.WorkspaceData.Name
	}
	return gitSyncDirFor(name)
}

// refreshGitSummary updates the sidebar Git panel summary from the current
// config and repository state.
func refreshGitSummary(ui *UIOrchestrator) {
	if ui.GitSummary == nil {
		return
	}
	gitCfg := config.C.Git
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

// showGitModal opens the Git synchronization configuration form.
func showGitModal(ui *UIOrchestrator) {
	previousFocus := ui.App.GetFocus()
	if ui.EnterModal != nil {
		ui.EnterModal()
	}

	colors := ui.Colors
	gitCfg := config.C.Git

	form := tview.NewForm()
	form.SetBackgroundColor(colors.Background)
	form.SetBorderColor(colors.BorderFocus)
	form.SetTitleColor(colors.Title)
	form.SetFieldBackgroundColor(colors.Background)
	form.SetFieldTextColor(colors.Foreground)
	form.SetLabelColor(colors.Foreground)
	form.SetButtonBackgroundColor(colors.Background)
	form.SetButtonTextColor(colors.Foreground)

	newField := func(label, value string, mask rune) *tview.InputField {
		inp := tview.NewInputField().SetLabel(label).SetText(value).SetFieldWidth(60)
		inp.SetFieldBackgroundColor(colors.Background)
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
	usernameInput := newField("Username: ", gitCfg.Username, 0)
	tokenInput := newField("Token: ", gitCfg.Token, '*')

	autoSyncCheck := tview.NewCheckbox().SetLabel("Auto-sync on save")
	autoSyncCheck.SetBackgroundColor(colors.Background)
	autoSyncCheck.SetFieldBackgroundColor(colors.Background)
	autoSyncCheck.SetLabelColor(colors.Foreground)
	autoSyncCheck.SetChecked(gitCfg.AutoSync)

	scopeOptions := []string{"workspace", "global"}
	scopeDropdown := tview.NewDropDown().SetLabel("Sync scope: ")
	scopeDropdown.SetOptions(scopeOptions, nil)
	scopeDropdown.SetFieldBackgroundColor(colors.Background)
	scopeDropdown.SetBackgroundColor(colors.Background)
	scopeDropdown.SetFieldTextColor(colors.Foreground)
	scopeDropdown.SetLabelColor(colors.Foreground)
	for i, opt := range scopeOptions {
		if opt == gitCfg.SyncScope {
			scopeDropdown.SetCurrentOption(i)
			break
		}
	}

	form.AddFormItem(remoteInput)
	form.AddFormItem(branchInput)
	form.AddFormItem(usernameInput)
	form.AddFormItem(tokenInput)
	form.AddFormItem(autoSyncCheck)
	form.AddFormItem(newFormDropDown(scopeDropdown, colors))
	form.AddTextView("Warning", " The token is stored in plaintext in config.yaml. Prefer an SSH remote or a dedicated token. ", 0, 2, true, false)

	readConfig := func() config.GitConfig {
		_, scope := scopeDropdown.GetCurrentOption()
		branch := strings.TrimSpace(branchInput.GetText())
		if branch == "" {
			branch = "main"
		}
		return config.GitConfig{
			RemoteURL: strings.TrimSpace(remoteInput.GetText()),
			Branch:    branch,
			Username:  strings.TrimSpace(usernameInput.GetText()),
			Token:     strings.TrimSpace(tokenInput.GetText()),
			AutoSync:  autoSyncCheck.IsChecked(),
			SyncScope: scope,
		}
	}

	saveConfig := func() {
		config.C.Git = readConfig()
		_ = config.SaveConfig(&config.C)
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
		cfg := gitsync.Config{
			RemoteURL: config.C.Git.RemoteURL,
			Username:  config.C.Git.Username,
			Token:     config.C.Git.Token,
			Branch:    config.C.Git.Branch,
		}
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
