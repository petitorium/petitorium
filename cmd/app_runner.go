package cmd

import "github.com/gdamore/tcell/v2"

// RunApp starts the TUI application and handles the main event loop
func RunApp(ui *UIOrchestrator) error {
	// Track the terminal size so fullscreen modals can be centered to fit it.
	ui.App.SetBeforeDrawFunc(func(screen tcell.Screen) bool {
		setTerminalSize(screen.Size())
		return false
	})

	if err := ui.App.
		SetRoot(ui.Pages, true).
		SetFocus(ui.CollectionsTreeView).
		Run(); err != nil {
		return err
	}
	return nil
}
