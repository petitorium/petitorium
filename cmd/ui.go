package cmd

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dustin/go-humanize"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/petitorium/petitorium/config"
	"github.com/petitorium/petitorium/workspace"
)

var RequestTabDisplayNames = []string{"Body" /*"Auth",*/, "Query", "Headers"}

var RequestTabInternalNames = []string{"body" /*"auth",*/, "query", "headers"}

var responseTabDisplayNames = []string{"Preview", "Headers", "Cookies", "Timeline"}

var responseTabInternalNames = []string{"preview", "headers", "cookies", "timeline"}

type PanelOptions struct {
	HasBorder   *bool
	BorderColor *tcell.Color
	Scrollable  *bool
	Wrap        *bool
}

// copyToClipboard copies text to the system clipboard
func copyToClipboard(text string) error {
	var name string
	var args []string

	switch runtime.GOOS {
	case "android":
		// Termux exposes the clipboard via the termux-api `termux-clipboard-set`
		// command rather than X11 tools like xclip.
		name = "termux-clipboard-set"
	case "linux":
		// Termux can also report GOOS=linux depending on how it was built, so
		// prefer termux-clipboard-set when it is present.
		if _, err := exec.LookPath("termux-clipboard-set"); err == nil {
			name = "termux-clipboard-set"
		} else {
			name = "xclip"
			args = []string{"-selection", "clipboard"}
		}
	case "darwin":
		name = "pbcopy"
	case "windows":
		name = "clip"
	default:
		return fmt.Errorf("unsupported platform: %s", runtime.GOOS)
	}

	// Bound the wait so a missing/unresponsive clipboard helper (e.g.
	// termux-clipboard-set without the Termux:API app installed) can not
	// freeze the UI indefinitely.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(text)
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("clipboard command %q timed out (is the Termux:API app installed?)", name)
		}
		return err
	}
	return nil
}

// createPanel creates a new text view panel with consistent styling and 16m color support
func createPanel(title string, colors *ColorManager, opts *PanelOptions) *tview.TextView {
	border := true
	scrollable := true
	wrap := true
	borderColor := colors.Border

	if opts != nil {
		if opts.HasBorder != nil {
			border = *opts.HasBorder
		}
		if opts.Scrollable != nil {
			scrollable = *opts.Scrollable
		}
		if opts.Wrap != nil {
			wrap = *opts.Wrap
		}
		if opts.BorderColor != nil {
			borderColor = tcell.Color(*opts.BorderColor)
		}
	}

	tv := tview.NewTextView()
	tv.SetBorder(border)
	tv.SetTitle(title)
	tv.SetBackgroundColor(colors.Background)
	tv.SetBorderColor(borderColor)
	tv.SetTitleColor(colors.Title)
	tv.SetTextColor(colors.Foreground)
	tv.SetBorderPadding(0, 0, 0, 0)
	tv.SetDynamicColors(true)    // Enable color interpretation with hex support
	tv.SetRegions(true)          // Enable regions for better color handling
	tv.SetWordWrap(true)         // Enable word wrap for better formatting
	tv.SetScrollable(scrollable) // Enable scrolling for long content
	tv.SetWrap(wrap)

	return tv
}

// footerHint represents a single footer keybinding hint.
type footerHint struct {
	Action      string // key part, e.g. "j/k" - rendered bold in colors.ActiveTab (lighter)
	Description string // text part, e.g. "Navigate" - rendered in colors.Border (darker)
}

// footerSeparator is the configurable separator inserted between footer hints, colored to
// match the description color (colors.Border). When empty (the default), hints are joined
// with a single space for readability. Set it (e.g. to " | ") to render an explicit separator.
var footerSeparator = ""

// formatFooterHints builds a colored footer string from structured hints.
// Actions are rendered bold in colors.ActiveTab (lighter), descriptions in colors.Border (darker).
// Hints are joined with footerSeparator (colored to match the description); when it is empty,
// a single space is used.
func formatFooterHints(colors *ColorManager, hints []footerHint) string {
	focusHex := colorToHex(colors.ActiveTab)
	borderHex := colorToHex(colors.Border)

	parts := make([]string, 0, len(hints))
	for _, h := range hints {
		var s string
		if h.Action != "" {
			s += "[" + focusHex + "::b]" + h.Action + "[-:-:-]"
		}
		if h.Description != "" {
			if h.Action != "" {
				s += " "
			}
			s += "[" + borderHex + "]" + h.Description + "[-]"
		}
		parts = append(parts, s)
	}
	sep := footerSeparator
	if sep == "" {
		sep = " "
	}
	return strings.Join(parts, "["+borderHex+"]"+sep+"[-]")
}

// footerBrandText returns the "Petitorium" brand text styled with the active color and bold.
func footerBrandText(colors *ColorManager) string {
	return "[" + colorToHex(colors.ActiveTab) + "::b]Petitorium[-:-:-]"
}

// footerStatusText returns a transient status message styled with the description color (colors.Border).
func footerStatusText(colors *ColorManager, text string) string {
	return "[" + colorToHex(colors.Border) + "]" + text + "[-]"
}

// Transient footer-right status messages.
const (
	footerStatusResponseCopied = "Response copied to clipboard"
	footerStatusCurlCopied     = "cURL command copied to clipboard"
)

// createInputField creates a new input field with consistent styling
func createInputField(title string, colors *ColorManager) *tview.InputField {
	input := tview.NewInputField()
	input.SetBorder(true)
	input.SetTitle(title)
	input.SetBackgroundColor(colors.Background)
	input.SetBorderColor(colors.Border)
	input.SetTitleColor(colors.Title)
	input.SetFieldTextColor(colors.Foreground)
	input.SetFieldBackgroundColor(colors.Background)
	input.SetBorderPadding(0, 0, 0, 0)
	return input
}

// createSearchField creates a search input field with the unified search-box
// style shared by every search modal (command palette, Search Requests,
// Search Workspaces, marketplace). The field background uses InputBackground,
// the same color as the other input fields, customizable via the
// themeOverrides inputBackgroundColor setting. tview draws the input area
// with the field style once text is present but with the placeholder style
// while the field is empty, so both styles are given the same background to
// keep the box visually stable whether or not text has been typed.
func createSearchField(label, placeholder string, colors *ColorManager) *tview.InputField {
	input := tview.NewInputField().
		SetLabel(label).
		SetLabelColor(colors.LabelColor).
		SetPlaceholder(placeholder).
		SetPlaceholderStyle(tcell.StyleDefault.Background(colors.InputBackground).Foreground(colors.Placeholder)).
		SetFieldBackgroundColor(colors.InputBackground).
		SetFieldTextColor(colors.Foreground)
	input.SetBackgroundColor(colors.Background)
	return input
}

// createDropDown creates a dropdown with consistent styling
func createDropDown(title string,
	options []string,
	colors *ColorManager,
) *tview.DropDown {
	return createDropDownWithOpenOnFocus(title, options, colors, true)
}

func createDropDownWithOpenOnFocus(title string,
	options []string,
	colors *ColorManager,
	openOnFocus bool,
) *tview.DropDown {
	dropdown := tview.NewDropDown()
	dropdown.SetBorder(true)
	dropdown.SetTitle(title)
	dropdown.SetBackgroundColor(colors.Background)
	dropdown.SetBorderColor(colors.Border)
	dropdown.SetTitleColor(colors.Title)
	dropdown.SetFieldTextColor(colors.ActiveTab)
	dropdown.SetBorderPadding(0, 0, 0, 0)
	dropdown.SetOptions(options, nil)
	styleDropDown(dropdown, colors)

	// Use reflection to set openOnFocus
	if !openOnFocus {
		v := reflect.ValueOf(dropdown).Elem()
		field := v.FieldByName("openOnFocus")
		if field.IsValid() && field.CanSet() {
			field.SetBool(false)
		}
	}

	return dropdown
}

// styleDropDown applies the unified dropdown palette: the resting field uses the
// app background (only the focused/highlighted state is drawn with the dropdown
// focus color) and the open list uses the theme's selection colors.
func styleDropDown(dropdown *tview.DropDown, colors *ColorManager) {
	dropdown.SetFieldBackgroundColor(colors.Background)
	dropdown.SetFocusedStyle(tcell.StyleDefault.Background(colors.DropdownFocus).Foreground(colors.ActiveTab))
	dropdown.SetListStyles(
		tcell.StyleDefault.Background(colors.ButtonBackground).Foreground(colors.SelectedForeground),
		tcell.StyleDefault.Background(colors.SelectedBackground).Foreground(colors.SelectedForeground),
	)
}

// formDropDown adapts a dropdown for use as a tview.Form item while preserving
// the unified dropdown field style. A form re-applies its own field style to
// every item on each draw, which would otherwise paint the dropdown field with
// the form's field background (often a lighter input shade, or tview's default
// blue) instead of the app background.
type formDropDown struct {
	*tview.DropDown
	fieldBg   tcell.Color
	fieldText tcell.Color
}

// newFormDropDown wraps a dropdown so the hosting form cannot override its
// themed field background. Use it instead of Form.AddDropDown / AddFormItem for
// dropdowns that live inside a form.
func newFormDropDown(dropdown *tview.DropDown, colors *ColorManager) *formDropDown {
	styleDropDown(dropdown, colors)
	return &formDropDown{
		DropDown:  dropdown,
		fieldBg:   colors.Background,
		fieldText: colors.ActiveTab,
	}
}

// SetFormAttributes adopts the form's label width, label color, and background
// color, then restores the dropdown's own field style that the form just
// overwrote.
func (d *formDropDown) SetFormAttributes(labelWidth int, labelColor, bgColor, fieldTextColor, fieldBgColor tcell.Color) tview.FormItem {
	d.DropDown.SetFormAttributes(labelWidth, labelColor, bgColor, fieldTextColor, fieldBgColor)
	d.DropDown.SetFieldBackgroundColor(d.fieldBg)
	d.DropDown.SetFieldTextColor(d.fieldText)
	return d
}

func isDropdownOpen(dropdown *tview.DropDown) bool {
	v := reflect.ValueOf(dropdown).Elem()
	field := v.FieldByName("open")
	if field.IsValid() && field.Kind() == reflect.Bool {
		return field.Bool()
	}
	return false
}

func createButton(text string, colors *ColorManager) *tview.Button {
	button := tview.NewButton(text)
	button.SetBorder(false)
	button.SetBackgroundColor(colors.Background)
	button.SetLabelColor(colors.Foreground)
	button.SetBackgroundColorActivated(colors.ButtonSelect)
	button.SetLabelColorActivated(colors.Background)
	button.SetBorderPadding(0, 0, 0, 0)
	button.SetBorderColor(colors.Border)
	return button
}

// CustomButton is a custom button primitive with full control over styling
type CustomButton struct {
	*tview.Box
	text                    string
	textAlignment           string // "left", "center", "right"
	onSelected              func()
	backgroundColor         tcell.Color
	activatedColor          tcell.Color
	disabledBackgroundColor tcell.Color
	labelColor              tcell.Color
	labelActivatedColor     tcell.Color
	sendingLabelColor       tcell.Color
	isActivated             bool
	disabled                bool
	sending                 bool
	spinnerChars            []string
	spinnerIndex            int
	stopSpinner             chan struct{}
	app                     *tview.Application
}

// Flash triggers a brief background color change
func (cb *CustomButton) Flash() {
	if cb.app != nil {
		duration := config.C.UI.ButtonFlashDuration
		if duration <= 0 {
			duration = 100 // Default fallback
		}

		cb.isActivated = true
		cb.updateBackground()
		go func() {
			time.Sleep(time.Duration(duration) * time.Millisecond)
			cb.app.QueueUpdateDraw(func() {
				cb.isActivated = false
				cb.updateBackground()
			})
		}()
	}
}

// NewCustomButton creates a new custom button
func NewCustomButton(text string) *CustomButton {
	box := tview.NewBox()
	box.SetBorder(false)

	cb := &CustomButton{
		Box:                     box,
		text:                    text,
		textAlignment:           "center",
		backgroundColor:         tcell.ColorDefault,
		activatedColor:          tcell.ColorDefault,
		disabledBackgroundColor: tcell.ColorGray, // Default to gray
		labelColor:              tcell.ColorDefault,
		labelActivatedColor:     tcell.ColorDefault,
		sendingLabelColor:       tcell.ColorYellow, // Default to yellow
		isActivated:             false,
		disabled:                false,
		sending:                 false,
		spinnerChars:            []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"},
		spinnerIndex:            0,
		stopSpinner:             make(chan struct{}),
		app:                     globalAppPtr,
	}

	cb.Box.SetFocusFunc(func() {
		cb.Flash()
	})

	cb.Box.SetBlurFunc(func() {
		cb.isActivated = false
		cb.updateBackground()
	})

	return cb
}

// SetApp sets the application for the button to handle timed updates
func (cb *CustomButton) SetApp(app *tview.Application) *CustomButton {
	cb.app = app
	return cb
}

// SetBackgroundColor sets the normal background color
func (cb *CustomButton) SetBackgroundColor(color tcell.Color) *CustomButton {
	cb.backgroundColor = color
	cb.updateBackground()
	return cb
}

// SetBackgroundColorActivated sets the activated background color
func (cb *CustomButton) SetBackgroundColorActivated(color tcell.Color) *CustomButton {
	cb.activatedColor = color
	cb.updateBackground()
	return cb
}

// SetLabelColor sets the normal label color
func (cb *CustomButton) SetLabelColor(color tcell.Color) *CustomButton {
	cb.labelColor = color
	return cb
}

// SetLabelColorActivated sets the activated label color
func (cb *CustomButton) SetLabelColorActivated(color tcell.Color) *CustomButton {
	cb.labelActivatedColor = color
	return cb
}

// SetSendingLabelColor sets the label color for sending state
func (cb *CustomButton) SetSendingLabelColor(color tcell.Color) *CustomButton {
	cb.sendingLabelColor = color
	return cb
}

// SetDisabledBackgroundColor sets the background color for disabled/sending state
func (cb *CustomButton) SetDisabledBackgroundColor(color tcell.Color) *CustomButton {
	cb.disabledBackgroundColor = color
	return cb
}

// SetSelectedFunc sets the function to call when the button is selected
func (cb *CustomButton) SetSelectedFunc(handler func()) *CustomButton {
	cb.onSelected = handler
	return cb
}

// TriggerSelect triggers the button's selected handler if one is set
func (cb *CustomButton) TriggerSelect() {
	if cb.onSelected != nil {
		cb.onSelected()
	}
}

// SetText sets the button text
func (cb *CustomButton) SetText(text string) *CustomButton {
	cb.text = text
	return cb
}

// SetTextAlignment sets the text alignment ("left", "center", "right")
func (cb *CustomButton) SetTextAlignment(alignment string) *CustomButton {
	cb.textAlignment = alignment
	return cb
}

// SetDisabled sets the disabled state of the button
func (cb *CustomButton) SetDisabled(disabled bool) *CustomButton {
	cb.disabled = disabled
	if !disabled {
		cb.isActivated = false
	}
	cb.updateBackground()
	return cb
}

// IsDisabled returns whether the button is disabled
func (cb *CustomButton) IsDisabled() bool {
	return cb.disabled
}

// SetSending sets the sending state of the button
func (cb *CustomButton) SetSending(sending bool) *CustomButton {
	cb.sending = sending
	if sending {
		cb.disabled = true
		cb.isActivated = false
		cb.spinnerIndex = 0
		cb.stopSpinner = make(chan struct{})
		go func() {
			ticker := time.NewTicker(100 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-cb.stopSpinner:
					return
				case <-ticker.C:
					if cb.app != nil {
						cb.app.QueueUpdateDraw(func() {
							cb.spinnerIndex = (cb.spinnerIndex + 1) % len(cb.spinnerChars)
						})
					}
				}
			}
		}()
	} else {
		if cb.stopSpinner != nil {
			close(cb.stopSpinner)
		}
		cb.disabled = false
	}
	cb.updateBackground()
	return cb
}

// IsSending returns whether the button is in sending state
func (cb *CustomButton) IsSending() bool {
	return cb.sending
}

// updateBackground updates the background color based on activation state
func (cb *CustomButton) updateBackground() {
	if cb.sending {
		// Use a different color for sending state - maybe a muted version of button select
		cb.Box.SetBackgroundColor(cb.disabledBackgroundColor)
	} else if cb.disabled {
		cb.Box.SetBackgroundColor(cb.disabledBackgroundColor)
	} else if cb.isActivated && cb.activatedColor != tcell.ColorDefault {
		cb.Box.SetBackgroundColor(cb.activatedColor)
	} else {
		// Normal state - restore background color
		if cb.backgroundColor != tcell.ColorDefault {
			cb.Box.SetBackgroundColor(cb.backgroundColor)
		} else {
			cb.Box.SetBackgroundColor(tcell.ColorDefault)
		}
	}
}

// Draw implements the Primitive interface
func (cb *CustomButton) Draw(screen tcell.Screen) {
	cb.Box.Draw(screen)

	x, y, width, height := cb.Box.GetRect()
	if width <= 0 || height <= 0 {
		return
	}

	displayText := cb.text
	if cb.sending {
		// displayText = cb.spinnerChars[cb.spinnerIndex] + " " + cb.text
		displayText = cb.spinnerChars[cb.spinnerIndex]
	}

	// Calculate text X position based on alignment
	textLen := utf8.RuneCountInString(displayText)
	var textX int
	switch cb.textAlignment {
	case "left":
		textX = x
	case "right":
		textX = x + width - textLen
	default: // "center"
		textX = x + (width-textLen)/2
	}
	textY := y + height/2

	labelColor := cb.labelColor
	if cb.sending {
		labelColor = cb.sendingLabelColor
	} else if cb.disabled {
		labelColor = tcell.ColorGray
	} else if cb.isActivated && cb.labelActivatedColor != tcell.ColorDefault {
		labelColor = cb.labelActivatedColor
	}

	// Draw each character of the display text
	for i, ch := range displayText {
		if textX+i >= x && textX+i < x+width && textY >= y && textY < y+height {
			screen.SetContent(textX+i, textY, ch, nil, tcell.StyleDefault.Background(cb.Box.GetBackgroundColor()).Foreground(labelColor))
		}
	}
}

// InputHandler implements the Primitive interface
func (cb *CustomButton) InputHandler() func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
	return func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
		if event.Key() == tcell.KeyEnter && cb.onSelected != nil && !cb.disabled {
			cb.isActivated = true
			cb.updateBackground()
			cb.onSelected()
			// Reset activation after a short delay
			if cb.app != nil {
				go func() {
					// Small delay to show activated state
					time.Sleep(100 * time.Millisecond)
					cb.app.QueueUpdateDraw(func() {
						cb.isActivated = false
						cb.updateBackground()
					})
				}()
			} else {
				// Fallback if app is nil
				go func() {
					time.Sleep(100 * time.Millisecond)
					cb.isActivated = false
					cb.updateBackground()
				}()
			}
		}
	}
}

// MouseHandler implements the Primitive interface for mouse events
func (cb *CustomButton) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
	return func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
		if action == tview.MouseLeftClick {
			x, y := event.Position()
			bx, by, width, height := cb.Box.GetRect()

			// Check if click is within button bounds
			if x >= bx && x < bx+width && y >= by && y < by+height {
				if cb.onSelected != nil && !cb.disabled {
					cb.isActivated = true
					cb.updateBackground()
					cb.onSelected()
					// Reset activation after a short delay
					go func() {
						// Small delay to show activated state
						time.Sleep(100 * time.Millisecond)
						cb.isActivated = false
						cb.updateBackground()
					}()
				}
				return true, nil
			}
		}
		return false, nil
	}
}

// createCustomButton creates a custom button with full styling control
func createCustomButton(text string, backgroundColor, activatedColor, labelColor, labelActivatedColor tcell.Color) *CustomButton {
	button := NewCustomButton(text)
	button.SetBackgroundColor(backgroundColor)
	button.SetBackgroundColorActivated(activatedColor)
	button.SetLabelColor(labelColor)
	button.SetLabelColorActivated(labelActivatedColor)
	return button
}

// createThemedButton creates a button with theme-based background colors
func createThemedButton(text string, colors *ColorManager) *CustomButton {
	cb := NewCustomButtonWithColors(text, colors)
	if globalAppPtr != nil {
		cb.SetApp(globalAppPtr)
	}
	return cb
}

var globalAppPtr *tview.Application

// NewCustomButtonWithColors creates a new custom button with theme colors
func NewCustomButtonWithColors(text string, colors *ColorManager) *CustomButton {
	cb := NewCustomButton(text)
	cb.SetBackgroundColor(colors.ButtonBackground)
	cb.SetBackgroundColorActivated(colors.ButtonSelect)
	cb.SetDisabledBackgroundColor(colors.Selection)
	cb.SetLabelColor(colors.Foreground)
	cb.SetLabelColorActivated(colors.Background)
	cb.SetSendingLabelColor(colors.BorderFocus)
	return cb
}

// setFocusStyle sets the border color based on focus state
func setFocusStyle(p tview.Primitive, focused bool, borderColor, borderFocusColor tcell.Color) {
	type borderStyler interface {
		SetBorderColor(tcell.Color) *tview.Box
	}

	styler, ok := p.(borderStyler)

	if !ok {
		return
	}

	if focused {
		styler.SetBorderColor(borderFocusColor)
	} else {
		styler.SetBorderColor(borderColor)
	}
}

// createTextArea creates a new text area with consistent styling for body editing
func createTextArea(title string, backgroundColor, borderColor, titleColor, foregroundColor tcell.Color) *tview.TextArea {
	textArea := tview.NewTextArea()
	textArea.SetBorder(true)
	textArea.SetTitle(title)
	textArea.SetBackgroundColor(backgroundColor)
	textArea.SetBorderColor(borderColor)
	textArea.SetTitleColor(titleColor)
	textArea.SetTextStyle(tcell.StyleDefault.Foreground(foregroundColor).Background(backgroundColor))
	textArea.SetBorderPadding(0, 0, 0, 0)
	textArea.SetWordWrap(true)
	return textArea
}

// createMethodURLBar creates a unified method+URL+Send input component
func createMethodURLBar(
	title string,
	colors *ColorManager,
	app *tview.Application,
) (*tview.Flex, *tview.DropDown, *URLVariableInput, *CustomButton, *CustomButton) {
	// Create the components without borders
	methodDropdown := createDropDown(
		"",
		workspace.HTTPMethods,
		colors,
	)
	methodDropdown.SetBorder(false)

	urlInput := NewURLVariableInput(colors, app)

	sendButton := createThemedButton(" Send ", colors)
	curlButton := createThemedButton("📤", colors)
	curlButton.SetBackgroundColor(colors.Background)
	curlButton.SetBackgroundColorActivated(colors.ButtonSelect)

	spacer := tview.NewBox().SetBackgroundColor(colors.Background)

	// Create container with unified border
	container := tview.NewFlex().
		SetDirection(tview.FlexColumn).
		AddItem(spacer, 1, 0, false).
		AddItem(methodDropdown, 8, 0, false).
		AddItem(urlInput, 0, 1, false).
		AddItem(sendButton, 10, 0, false).
		AddItem(spacer, 1, 0, false).
		AddItem(curlButton, 2, 0, false).
		AddItem(spacer, 1, 0, false)

	container.SetBorder(true)
	container.SetTitle(title)
	container.SetBackgroundColor(colors.Background)
	container.SetBorderColor(colors.Border)
	container.SetTitleColor(colors.Title)
	container.SetBorderPadding(0, 0, 0, 0)

	return container, methodDropdown, urlInput, sendButton, curlButton
}

// createTabHeader creates a clickable tab header bar
func createTabHeader(tabs []string, colors *ColorManager, onTabClick func(int)) *tview.Flex {
	tabHeader := tview.NewFlex().SetDirection(tview.FlexColumn)
	tabHeader.SetBackgroundColor(colors.Background)

	// Tab titles and their active states
	activeTab := 0 // Default to first tab

	// Create tab buttons
	for i, tabTitle := range tabs {
		tabIndex := i // Capture for closure

		// Create individual tab as TextView (clickable)
		tab := tview.NewTextView()
		tab.SetBackgroundColor(colors.Background)
		tab.SetTextColor(colors.Foreground)
		tab.SetTextAlign(tview.AlignCenter)
		tab.SetBorder(false)
		tab.SetWrap(false)

		// Set initial text based on whether it's active
		if i == activeTab {
			tab.SetText(tabTitle)
			tab.SetTextColor(colors.Title)
			tab.SetBackgroundColor(colors.Background)
		} else {
			tab.SetText(tabTitle)
			tab.SetBackgroundColor(colors.Background)
		}

		// Make tab clickable
		tab.SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
			if action == tview.MouseLeftClick {
				onTabClick(tabIndex)
			}
			return action, event
		})

		tabHeader.AddItem(tab, 0, 1, false)

		// Add separator except for last tab
		if i < len(tabs)-1 {
			separator := tview.NewTextView()
			separator.SetBackgroundColor(colors.Background)
			separator.SetTextColor(colors.Foreground)
			separator.SetText("|")
			separator.SetWrap(false)
			tabHeader.AddItem(separator, 1, 0, false)
		}
	}

	return tabHeader
}

// updateTabHeader updates the active tab indicator in the tab header
func updateTabHeader(
	tabs []string,
	tabHeader *tview.Flex,
	activeTabIndex int,
	colors *ColorManager,
) {

	// Update each tab's appearance based on whether it's active
	for i := 0; i < len(tabs); i++ {
		// Find the tab TextView (skip separators)
		tabIndex := i * 2 // Every other item is a tab (alternating with separators)
		if tabIndex < tabHeader.GetItemCount() {
			if tab, ok := tabHeader.GetItem(tabIndex).(*tview.TextView); ok {
				if i == activeTabIndex {
					// Active tab - use active tab color and background
					tab.SetText(tabs[i])
					tab.SetTextColor(colors.Foreground)
					tab.SetBackgroundColor(colors.ButtonBackground)
				} else {
					// Inactive tab - use regular foreground color and background
					tab.SetText(fmt.Sprintf(" %s ", tabs[i]))
					tab.SetTextColor(colors.Foreground)
					tab.SetBackgroundColor(colors.Background)
				}
			}
		}
	}
}

// updateResponseTabHeader updates the active tab indicator in the response tab header
func updateResponseTabHeader(
	tabHeader *tview.Flex,
	activeTabIndex int,
	colors *ColorManager,
) {
	tabs := responseTabDisplayNames

	// Update each tab's appearance based on whether it's active
	for i := 0; i < len(tabs); i++ {
		// Find the tab TextView (skip separators)
		tabIndex := i * 2 // Every other item is a tab (alternating with separators)
		if tabIndex < tabHeader.GetItemCount() {
			if tab, ok := tabHeader.GetItem(tabIndex).(*tview.TextView); ok {
				if i == activeTabIndex {
					// Active tab - use active tab color and background
					tab.SetText(tabs[i])
					tab.SetTextColor(colors.Foreground)
					tab.SetBackgroundColor(colors.ButtonBackground)
				} else {
					// Inactive tab - use regular foreground color and background
					tab.SetText(fmt.Sprintf(" %s ", tabs[i]))
					tab.SetTextColor(colors.Foreground)
					tab.SetBackgroundColor(colors.Background)
				}
			}
		}
	}
}

// createAuthTab creates placeholder authentication tab content
func createAuthTab(colors *ColorManager) *tview.TextView {
	// Auth panel
	authPanel := createPanel("", colors, &PanelOptions{HasBorder: &[]bool{true}[0], BorderColor: &colors.Background})
	authPanel.SetText("Authentication settings will go here.\n\n• Bearer Token\n• Basic Auth\n• API Key\n• OAuth (future)")
	return authPanel
}

func createQueryParamsTabWithData(colors *ColorManager,
	initialParams map[string]workspace.Entry,
	saveCallback func(),
	focusSetter func(tview.Primitive),
	app *tview.Application,
	pages *tview.Pages,
	footerUpdater func(),
) *tview.Flex {
	queryContainer := tview.NewFlex().SetDirection(tview.FlexRow)
	queryContainer.SetBackgroundColor(colors.Background)
	queryContainer.SetBorder(true)
	queryContainer.SetBorderColor(colors.Background)
	queryContainer.SetTitleColor(colors.Title)
	queryContainer.SetBackgroundColor(colors.Background)

	// Scrollable area for query param entries
	queryList := tview.NewFlex().SetDirection(tview.FlexRow)
	queryList.SetBackgroundColor(colors.Background)
	queryListWrapper := newClipBox(queryList, colors.Background)
	queryListWrapper.SetRowStride(2)

	// Store references for global access
	currentQueryParamsTab = queryContainer
	currentQueryParamsList = queryList
	currentQueryParamsListWrapper = queryListWrapper

	// Initialize global query param rows
	currentQueryRows = []*QueryParamRow{}

	// Function to refresh the UI
	var refreshQueryParamsUI func()
	refreshQueryParamsUI = func() {
		queryList.Clear()
		for _, row := range currentQueryRows {
			queryList.AddItem(row.Row, rowHeight, 0, false)
		}
	}

	// Add initial rows based on data
	if initialParams != nil && len(initialParams) > 0 {
		for key, entry := range initialParams {
			addQueryParamRowWithData(queryList, colors, key, entry.Value, entry.Enabled, refreshQueryParamsUI, saveCallback, focusSetter, footerUpdater)
		}
	}

	// Add button row at the top
	buttonRow := tview.NewFlex().SetDirection(tview.FlexColumn)
	buttonRow.SetBackgroundColor(colors.Background)

	addButton := createThemedButton(" Add Param  ", colors)
	currentAddQueryParamButton = addButton
	addButton.SetSelectedFunc(func() {
		addQueryParamRow(queryList, colors, refreshQueryParamsUI, saveCallback, focusSetter, footerUpdater)
	})

	// Delete all button
	deleteAllButton := createThemedButton(" Delete All ", colors)
	currentDeleteAllQueryParamsButton = deleteAllButton
	deleteAllButton.SetSelectedFunc(func() {
		deleteCallback := func() {
			currentQueryRows = []*QueryParamRow{}
			refreshQueryParamsUI()
			if saveCallback != nil {
				saveCallback()
			}
		}
		form := createDeleteAllQueryParamsConfirm(app, pages, colors, deleteCallback)
		modal := createSizedModal(form, modalSizeForm, tcell.ColorDefault)
		pages.AddPage("deleteAllQueryParams", modal, true, true)
		app.SetFocus(form)
	})

	buttonRow.AddItem(addButton, 15, 0, false)
	buttonRow.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 1, 0, false)
	buttonRow.AddItem(deleteAllButton, 15, 0, false)
	buttonRow.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 0, 1, false)

	queryContainer.AddItem(buttonRow, 1, 0, false)

	spacer := tview.NewBox().SetBackgroundColor(colors.Background)
	queryContainer.AddItem(spacer, 1, 0, false)

	headerRow := createQueryParamsTableHeader(colors)
	queryContainer.AddItem(headerRow, 1, 0, false)
	queryContainer.AddItem(queryListWrapper, 0, 1, false)

	return queryContainer
}

// addQueryParamRow adds a new key-value query parameter input row
func addQueryParamRow(queryList *tview.Flex,
	colors *ColorManager,
	refreshUI func(),
	saveCallback func(),
	focusSetter func(tview.Primitive),
	footerUpdater func(),
) {
	row := tview.NewFlex().SetDirection(tview.FlexColumn)
	row.SetBackgroundColor(colors.Background)

	keyInput := AppInputDualMode(colors)
	keyInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	keyInput.onModeChange = footerUpdater

	valueInput := NewHeaderValueInput(colors)
	valueInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	valueInput.onModeChange = footerUpdater

	checkbox := AppCheckbox(config.C.UI.CheckboxOn, config.C.UI.CheckboxOff, true, colors)
	checkbox.SetEnabled(true)
	checkbox.SetChangedFunc(func(enabled bool) {
		if enabled {
			keyInput.SetBackgroundColor(colors.InputBackground)
			valueInput.SetBackgroundColor(colors.InputBackground)
		} else {
			keyInput.SetBackgroundColor(colors.Selection)
			valueInput.SetBackgroundColor(colors.Selection)
		}
		if saveCallback != nil {
			saveCallback()
		}
	})

	removeButton := tview.NewButton(config.C.UI.HeaderRemoveIcon)
	removeButton.SetBackgroundColor(colors.Background)
	removeButton.SetLabelColor(colors.Foreground)
	removeButton.SetBorder(false)
	removeButton.SetStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Error))

	removeButton.SetFocusFunc(func() {
		removeButton.SetStyle(tcell.StyleDefault.Background(colors.SelectedBackground).Foreground(colors.Error))
		removeButton.SetActivatedStyle(tcell.StyleDefault.Background(colors.SelectedBackground).Foreground(colors.Error))
	})
	removeButton.SetBlurFunc(func() {
		removeButton.SetStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Error))
	})

	queryParamRow := &QueryParamRow{
		KeyInput:     keyInput,
		ValueInput:   valueInput,
		Checkbox:     checkbox,
		DeleteButton: removeButton,
		Row:          row,
	}

	removeButton.SetSelectedFunc(func() {
		for i, r := range currentQueryRows {
			if r == queryParamRow {
				currentQueryRows = append(currentQueryRows[:i], currentQueryRows[i+1:]...)
				refreshUI()
				if saveCallback != nil {
					saveCallback()
				}
				break
			}
		}
	})

	spacer := tview.NewBox().SetBackgroundColor(colors.Background)
	row.AddItem(keyInput, headerInputWidth, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(valueInput, headerInputWidth, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(checkbox, 3, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(removeButton, 3, 0, false)
	row.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 0, 1, false)

	currentQueryRows = append(currentQueryRows, queryParamRow)
	queryList.AddItem(row, rowHeight, 0, false)

	separator := tview.NewBox().SetBackgroundColor(colors.Background)
	separator.SetBorder(false)
	queryList.AddItem(separator, 1, 0, false)

	if queryParamsCycle != nil {
		queryParamsCycle.UpdateInputs()
	}
}

// addQueryParamRowWithData adds a query parameter row with pre-filled data
func addQueryParamRowWithData(queryList *tview.Flex,
	colors *ColorManager,
	key string,
	value string,
	enabled bool,
	refreshUI func(),
	saveCallback func(),
	focusSetter func(tview.Primitive),
	footerUpdater func(),
) {
	row := tview.NewFlex().SetDirection(tview.FlexColumn)
	row.SetBackgroundColor(colors.Background)

	keyInput := AppInputDualMode(colors)
	keyInput.SetText(key)
	keyInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	keyInput.onModeChange = footerUpdater

	valueInput := NewHeaderValueInput(colors)
	valueInput.SetText(value)
	valueInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})

	checkbox := AppCheckbox(config.C.UI.CheckboxOn, config.C.UI.CheckboxOff, enabled, colors)
	if !enabled {
		keyInput.SetBackgroundColor(colors.Selection)
		valueInput.SetBackgroundColor(colors.Selection)
	}
	checkbox.SetChangedFunc(func(enabled bool) {
		if enabled {
			keyInput.SetBackgroundColor(colors.InputBackground)
			valueInput.SetBackgroundColor(colors.InputBackground)
		} else {
			keyInput.SetBackgroundColor(colors.Selection)
			valueInput.SetBackgroundColor(colors.Selection)
		}
		if saveCallback != nil {
			saveCallback()
		}
	})

	removeButton := tview.NewButton(config.C.UI.HeaderRemoveIcon)
	removeButton.SetBackgroundColor(colors.Background)
	removeButton.SetLabelColor(colors.Foreground)
	removeButton.SetBorder(false)
	removeButton.SetStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Error))

	removeButton.SetFocusFunc(func() {
		removeButton.SetStyle(tcell.StyleDefault.Background(colors.SelectedBackground).Foreground(colors.Error))
		removeButton.SetActivatedStyle(tcell.StyleDefault.Background(colors.SelectedBackground).Foreground(colors.Error))
	})
	removeButton.SetBlurFunc(func() {
		removeButton.SetStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Error))
	})

	queryParamRow := &QueryParamRow{
		Checkbox:     checkbox,
		KeyInput:     keyInput,
		ValueInput:   valueInput,
		DeleteButton: removeButton,
		Row:          row,
	}

	removeButton.SetSelectedFunc(func() {
		for i, r := range currentQueryRows {
			if r == queryParamRow {
				currentQueryRows = append(currentQueryRows[:i], currentQueryRows[i+1:]...)
				refreshUI()
				if saveCallback != nil {
					saveCallback()
				}
				break
			}
		}
	})

	// Handle Tab navigation for delete button
	removeButton.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyTab {
			if len(currentQueryRows) > 0 {
				firstRow := currentQueryRows[0]
				focusSetter(firstRow.KeyInput)
			}
			return nil
		}
		return event
	})

	// Handle Tab to add new param row when on the last value input
	valueInput.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyTab {
			if len(currentQueryRows) > 0 && currentQueryRows[len(currentQueryRows)-1] == queryParamRow {
				if currentAddQueryParamButton != nil {
					focusSetter(currentAddQueryParamButton)
				}
				return nil
			}
		}
		return event
	})

	spacer := tview.NewBox().SetBackgroundColor(colors.Background)
	row.AddItem(keyInput, headerInputWidth, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(valueInput, headerInputWidth, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(checkbox, 3, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(removeButton, 3, 0, false)
	row.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 0, 1, false)

	currentQueryRows = append(currentQueryRows, queryParamRow)
	queryList.AddItem(row, rowHeight, 0, false)

	separator := tview.NewBox().SetBackgroundColor(colors.Background)
	separator.SetBorder(false)
	queryList.AddItem(separator, 1, 0, false)

	if queryParamsCycle != nil {
		queryParamsCycle.UpdateInputs()
	}
}

// Global variables for headers management
var currentHeadersTab *tview.Flex

var currentHeaderRows []*HeaderRow

var currentHeadersList *tview.Flex

var currentHeadersListWrapper *clipBox

var currentAddHeaderButton *CustomButton

var currentDeleteAllHeadersButton *CustomButton

// Global variables for query parameters management
var currentQueryRows []*QueryParamRow

var currentQueryParamsList *tview.Flex

var currentQueryParamsListWrapper *clipBox

var currentQueryParamsTab *tview.Flex

var currentAddQueryParamButton *CustomButton

var currentDeleteAllQueryParamsButton *CustomButton

// Global variables for environment variables management
var currentEnvRows []*EnvVarRow

var currentEnvVarsList *tview.Flex

var currentCookies []workspace.Cookie

var currentCookiesList *tview.Flex

var currentCookiesTab *tview.Flex

var refreshCookiesTab func()

var rowHeight int = 1

const headerInputWidth = 30

type HeaderRow struct {
	KeyInput      *HeaderKeyInput
	ValueInput    *HeaderValueInput
	Checkbox      *CheckboxPrimitive
	DeleteButton  *tview.Button
	Row           *tview.Flex
	FooterUpdater func()
}

type QueryParamRow struct {
	KeyInput     *HeaderKeyInput
	ValueInput   *HeaderValueInput
	Checkbox     *CheckboxPrimitive
	DeleteButton *tview.Button
	Row          *tview.Flex
}

type CookieRow struct {
	DomainInput   *HeaderKeyInput
	NameInput     *HeaderKeyInput
	ValueInput    *HeaderValueInput
	PathInput     *HeaderKeyInput
	SecureInput   *HeaderKeyInput
	HttpOnlyInput *HeaderKeyInput
	Checkbox      *CheckboxPrimitive
	DeleteButton  *tview.Button
	Row           *tview.Flex
	FooterUpdater func()
}

var currentCookieRows []*CookieRow

// cookieScrollOffset is the number of cookie rows scrolled off the top of the
// cookies modal list. It is used to render only the visible rows so the list
// scrolls instead of overflowing the modal's bottom.
var cookieScrollOffset int

var currentAddCookieButton *CustomButton

var currentDeleteAllCookiesButton *CustomButton

// EnvVarRow represents a single environment variable key-value pair in the UI
type EnvVarRow struct {
	KeyInput     *tview.InputField
	ValueInput   *tview.InputField
	DeleteButton *tview.Button
	Row          *tview.Flex
}

func createHeadersTabWithData(colors *ColorManager,
	initialHeaders map[string]workspace.Entry,
	saveCallback func(),
	focusSetter func(tview.Primitive),
	app *tview.Application,
	pages *tview.Pages,
	footerUpdater func(),
) *tview.Flex {
	headersContainer := tview.NewFlex().SetDirection(tview.FlexRow)
	headersContainer.SetBackgroundColor(colors.Background)
	headersContainer.SetBorder(true)
	headersContainer.SetBorderColor(colors.Background)
	headersContainer.SetTitleColor(colors.Title)
	headersContainer.SetBackgroundColor(colors.Background)

	// Scrollable area for header entries
	headersList := tview.NewFlex().SetDirection(tview.FlexRow)
	headersList.SetBackgroundColor(colors.Background)
	headersListWrapper := newClipBox(headersList, colors.Background)
	headersListWrapper.SetRowStride(2)

	// Store references for global access
	currentHeadersTab = headersContainer
	currentHeadersList = headersList
	currentHeadersListWrapper = headersListWrapper

	// Initialize global header rows
	currentHeaderRows = []*HeaderRow{}

	// Function to refresh the UI
	var refreshHeadersUI func()
	refreshHeadersUI = func() {
		headersList.Clear()
		for _, row := range currentHeaderRows {
			headersList.AddItem(row.Row, rowHeight, 0, false)
		}
		// Don't automatically add empty row - user can use Add Header button
	}

	// Add initial rows based on data
	if initialHeaders != nil && len(initialHeaders) > 0 {
		for key, entry := range initialHeaders {
			addHeaderRowWithData(headersList, colors, key, entry.Value, entry.Enabled, refreshHeadersUI, saveCallback, focusSetter, footerUpdater)
		}
	}

	// Add button row at the top
	buttonRow := tview.NewFlex().SetDirection(tview.FlexColumn)
	buttonRow.SetBackgroundColor(colors.Background)

	addButton := createThemedButton(" Add Header ", colors)
	currentAddHeaderButton = addButton
	addButton.SetSelectedFunc(func() {
		addHeaderRow(headersList, colors, refreshHeadersUI, saveCallback, focusSetter, footerUpdater)
	})

	// Delete all button
	deleteAllButton := createThemedButton(" Delete All ", colors)
	currentDeleteAllHeadersButton = deleteAllButton
	deleteAllButton.SetSelectedFunc(func() {
		deleteCallback := func() {
			// Clear all header rows
			currentHeaderRows = []*HeaderRow{}
			refreshHeadersUI()
			if saveCallback != nil {
				saveCallback()
			}
		}
		form := createDeleteAllHeadersConfirm(app, pages, colors, deleteCallback)
		modal := createSizedModal(form, modalSizeForm, tcell.ColorDefault)
		pages.AddPage("deleteAllHeaders", modal, true, true)
		app.SetFocus(form)
	})

	buttonRow.AddItem(addButton, 15, 0, false)
	buttonRow.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 1, 0, false)
	buttonRow.AddItem(deleteAllButton, 15, 0, false)
	buttonRow.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 0, 1, false)

	headersContainer.AddItem(buttonRow, 1, 0, false)

	spacer := tview.NewBox().SetBackgroundColor(colors.Background)
	headersContainer.AddItem(spacer, 1, 0, false)

	headerRow := createHeadersTableHeader(colors)
	headersContainer.AddItem(headerRow, 1, 0, false)
	headersContainer.AddItem(headersListWrapper, 0, 1, false)

	return headersContainer
}

func createQueryParamsTableHeader(colors *ColorManager) *tview.Flex {
	headerRow := tview.NewFlex().SetDirection(tview.FlexColumn)
	headerRow.SetBackgroundColor(colors.Background)

	spacer := tview.NewBox().SetBackgroundColor(colors.Background)

	keyLabel := tview.NewTextView()
	keyLabel.SetText("Key")
	keyLabel.SetTextColor(colors.Foreground)
	keyLabel.SetBackgroundColor(colors.Background)
	keyLabel.SetTextAlign(tview.AlignLeft)

	valueLabel := tview.NewTextView()
	valueLabel.SetText("Value")
	valueLabel.SetTextColor(colors.Foreground)
	valueLabel.SetBackgroundColor(colors.Background)
	valueLabel.SetTextAlign(tview.AlignLeft)

	headerRow.AddItem(keyLabel, headerInputWidth, 0, false)
	headerRow.AddItem(spacer, 1, 0, false)
	headerRow.AddItem(valueLabel, headerInputWidth, 0, false)
	headerRow.AddItem(spacer, 1, 0, false)
	headerRow.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 3, 0, false)
	headerRow.AddItem(spacer, 1, 0, false)
	headerRow.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 3, 0, false)
	headerRow.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 0, 1, false)

	return headerRow
}

func createHeadersTableHeader(colors *ColorManager) *tview.Flex {
	headerRow := tview.NewFlex().SetDirection(tview.FlexColumn)
	headerRow.SetBackgroundColor(colors.Background)

	spacer := tview.NewBox().SetBackgroundColor(colors.Background)

	keyLabel := tview.NewTextView()
	keyLabel.SetText("Key")
	keyLabel.SetTextColor(colors.Foreground)
	keyLabel.SetBackgroundColor(colors.Background)
	keyLabel.SetTextAlign(tview.AlignLeft)

	valueLabel := tview.NewTextView()
	valueLabel.SetText("Value")
	valueLabel.SetTextColor(colors.Foreground)
	valueLabel.SetBackgroundColor(colors.Background)
	valueLabel.SetTextAlign(tview.AlignLeft)

	headerRow.AddItem(keyLabel, headerInputWidth, 0, false)
	headerRow.AddItem(spacer, 1, 0, false)
	headerRow.AddItem(valueLabel, headerInputWidth, 0, false)
	headerRow.AddItem(spacer, 1, 0, false)
	headerRow.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 3, 0, false)
	headerRow.AddItem(spacer, 1, 0, false)
	headerRow.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 3, 0, false)
	headerRow.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 0, 1, false)

	return headerRow
}

func createCookiesTableHeader(colors *ColorManager) *tview.Flex {
	headerRow := tview.NewFlex().SetDirection(tview.FlexColumn)
	headerRow.SetBackgroundColor(colors.Background)

	spacer := tview.NewBox().SetBackgroundColor(colors.Background)

	domainLabel := tview.NewTextView()
	domainLabel.SetText("Domain")
	domainLabel.SetTextColor(colors.Foreground)
	domainLabel.SetBackgroundColor(colors.Background)
	domainLabel.SetTextAlign(tview.AlignLeft)

	nameLabel := tview.NewTextView()
	nameLabel.SetText("Name")
	nameLabel.SetTextColor(colors.Foreground)
	nameLabel.SetBackgroundColor(colors.Background)
	nameLabel.SetTextAlign(tview.AlignLeft)

	valueLabel := tview.NewTextView()
	valueLabel.SetText("Value")
	valueLabel.SetTextColor(colors.Foreground)
	valueLabel.SetBackgroundColor(colors.Background)
	valueLabel.SetTextAlign(tview.AlignLeft)

	pathLabel := tview.NewTextView()
	pathLabel.SetText("Path")
	pathLabel.SetTextColor(colors.Foreground)
	pathLabel.SetBackgroundColor(colors.Background)
	pathLabel.SetTextAlign(tview.AlignLeft)

	secureLabel := tview.NewTextView()
	secureLabel.SetText("Secure")
	secureLabel.SetTextColor(colors.Foreground)
	secureLabel.SetBackgroundColor(colors.Background)
	secureLabel.SetTextAlign(tview.AlignLeft)

	httpOnlyLabel := tview.NewTextView()
	httpOnlyLabel.SetText("HttpOnly")
	httpOnlyLabel.SetTextColor(colors.Foreground)
	httpOnlyLabel.SetBackgroundColor(colors.Background)
	httpOnlyLabel.SetTextAlign(tview.AlignLeft)

	headerRow.AddItem(domainLabel, 15, 0, false)
	headerRow.AddItem(spacer, 1, 0, false)
	headerRow.AddItem(nameLabel, 15, 0, false)
	headerRow.AddItem(spacer, 1, 0, false)
	headerRow.AddItem(valueLabel, 15, 0, false)
	headerRow.AddItem(spacer, 1, 0, false)
	headerRow.AddItem(pathLabel, 8, 0, false)
	headerRow.AddItem(spacer, 1, 0, false)
	headerRow.AddItem(secureLabel, 9, 0, false)
	headerRow.AddItem(spacer, 1, 0, false)
	headerRow.AddItem(httpOnlyLabel, 9, 0, false)
	headerRow.AddItem(spacer, 1, 0, false)
	headerRow.AddItem(spacer, 3, 0, false)
	headerRow.AddItem(spacer, 1, 0, false)
	headerRow.AddItem(spacer, 3, 0, false)
	headerRow.AddItem(spacer, 0, 1, false)

	return headerRow
}

func RefreshCookiesTab(cookies []workspace.Cookie, colors *ColorManager, app *tview.Application, pages *tview.Pages) {
	if currentCookiesList == nil {
		return
	}
	currentCookieRows = nil
	currentCookiesList.Clear()
	for _, cookie := range cookies {
		addCookieRowWithData(currentCookiesList, colors, cookie.Domain, cookie.Name, cookie.Value, cookie.Path, cookie.Secure, cookie.HttpOnly, cookie.Enabled, refreshCookiesTab, nil, func(p tview.Primitive) {}, func() {}, app, pages)
	}
	if len(cookies) == 0 {
		emptyLabel := tview.NewTextView()
		emptyLabel.SetText("No cookies in jar")
		emptyLabel.SetTextColor(colors.Foreground)
		emptyLabel.SetBackgroundColor(colors.Background)
		emptyLabel.SetTextAlign(tview.AlignCenter)
		currentCookiesList.AddItem(emptyLabel, 1, 0, false)
	}
}

func createCookieDisplayRow(cookie workspace.Cookie, colors *ColorManager) *tview.Flex {
	row := tview.NewFlex().SetDirection(tview.FlexColumn)
	row.SetBackgroundColor(colors.Background)
	row.SetBorder(true)
	row.SetBorderColor(colors.Border)

	nameText := tview.NewTextView()
	nameText.SetText(fmt.Sprintf("Name: %s", cookie.Name))
	nameText.SetTextColor(colors.Foreground)
	nameText.SetBackgroundColor(colors.Background)
	nameText.SetWordWrap(true)

	valueText := tview.NewTextView()
	valueText.SetText(fmt.Sprintf("Value: %s", cookie.Value))
	valueText.SetTextColor(colors.Foreground)
	valueText.SetBackgroundColor(colors.Background)
	valueText.SetWordWrap(true)

	detailsText := fmt.Sprintf("Domain: %s | Path: %s | Secure: %t | HttpOnly: %t", cookie.Domain, cookie.Path, cookie.Secure, cookie.HttpOnly)
	detailsView := tview.NewTextView()
	detailsView.SetText(detailsText)
	detailsView.SetTextColor(colors.Foreground)
	detailsView.SetBackgroundColor(colors.Background)
	detailsView.SetWordWrap(true)

	row.AddItem(nameText, 0, 1, false)
	row.AddItem(valueText, 0, 1, false)
	row.AddItem(detailsView, 0, 1, false)

	return row
}

func addCookieRow(cookiesList *tview.Flex,
	colors *ColorManager,
	refreshUI func(),
	saveCallback func(),
	focusSetter func(tview.Primitive),
	footerUpdater func(),
	app *tview.Application,
	pages *tview.Pages,
) {
	row := tview.NewFlex().SetDirection(tview.FlexColumn)
	row.SetBackgroundColor(colors.Background)

	domainInput := AppInputDualMode(colors)
	domainInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	domainInput.onModeChange = footerUpdater

	nameInput := AppInputDualMode(colors)
	nameInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	nameInput.onModeChange = footerUpdater

	valueInput := NewHeaderValueInput(colors)
	valueInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	valueInput.onModeChange = footerUpdater

	pathInput := AppInputDualMode(colors)
	pathInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	pathInput.onModeChange = footerUpdater

	secureInput := AppInputDualMode(colors)
	secureInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	secureInput.onModeChange = footerUpdater
	secureInput.SetTitleAlign(tview.AlignCenter)

	httpOnlyInput := AppInputDualMode(colors)
	httpOnlyInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	httpOnlyInput.onModeChange = footerUpdater

	checkbox := AppCheckbox(config.C.UI.CheckboxOn, config.C.UI.CheckboxOff, true, colors)
	checkbox.SetEnabled(true)
	checkbox.SetChangedFunc(func(enabled bool) {
		if enabled {
			domainInput.SetBackgroundColor(colors.InputBackground)
			nameInput.SetBackgroundColor(colors.InputBackground)
			valueInput.SetBackgroundColor(colors.InputBackground)
			pathInput.SetBackgroundColor(colors.InputBackground)
			secureInput.SetBackgroundColor(colors.InputBackground)
			httpOnlyInput.SetBackgroundColor(colors.InputBackground)
		} else {
			domainInput.SetBackgroundColor(colors.Selection)
			nameInput.SetBackgroundColor(colors.Selection)
			valueInput.SetBackgroundColor(colors.Selection)
			pathInput.SetBackgroundColor(colors.Selection)
			secureInput.SetBackgroundColor(colors.Selection)
			httpOnlyInput.SetBackgroundColor(colors.Selection)
		}
		if saveCallback != nil {
			saveCallback()
		}
	})

	removeButton := tview.NewButton(config.C.UI.HeaderRemoveIcon)
	removeButton.SetBackgroundColor(colors.Background)
	removeButton.SetLabelColor(colors.Foreground)
	removeButton.SetBorder(false)
	removeButton.SetStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Error))

	removeButton.SetFocusFunc(func() {
		removeButton.SetStyle(tcell.StyleDefault.Background(colors.SelectedBackground).Foreground(colors.Error))
		removeButton.SetActivatedStyle(tcell.StyleDefault.Background(colors.SelectedBackground).Foreground(colors.Error))
	})
	removeButton.SetBlurFunc(func() {
		removeButton.SetStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Error))
	})

	cookieRow := &CookieRow{
		DomainInput:   domainInput,
		NameInput:     nameInput,
		ValueInput:    valueInput,
		PathInput:     pathInput,
		SecureInput:   secureInput,
		HttpOnlyInput: httpOnlyInput,
		Checkbox:      checkbox,
		DeleteButton:  removeButton,
		Row:           row,
	}

	removeButton.SetSelectedFunc(func() {
		deleteCallback := func() {
			for i, r := range currentCookieRows {
				if r == cookieRow {
					currentCookieRows = append(currentCookieRows[:i], currentCookieRows[i+1:]...)
					refreshUI()
					if saveCallback != nil {
						saveCallback()
					}
					break
				}
			}
		}
		form := createDeleteCookieConfirm(app, pages, colors, "this cookie", deleteCallback)
		modal := createSizedModal(form, modalSizeForm, tcell.ColorDefault)
		pages.AddPage("deleteCookie", modal, true, true)
		app.SetFocus(form)
	})

	spacer := tview.NewBox().SetBackgroundColor(colors.Background)
	row.AddItem(domainInput, 15, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(nameInput, 15, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(valueInput, 15, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(pathInput, 8, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(secureInput, 9, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(httpOnlyInput, 9, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(checkbox, 3, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(removeButton, 3, 0, false)
	row.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 0, 1, false)

	currentCookieRows = append(currentCookieRows, cookieRow)
	if refreshUI != nil {
		refreshUI()
	}
}

// addCookieRowWithData adds a cookie row with pre-filled data
func addCookieRowWithData(cookiesList *tview.Flex,
	colors *ColorManager,
	domain string,
	name string,
	value string,
	path string,
	secure bool,
	httpOnly bool,
	enabled bool,
	refreshUI func(),
	saveCallback func(),
	focusSetter func(tview.Primitive),
	footerUpdater func(),
	app *tview.Application,
	pages *tview.Pages,
) {
	row := tview.NewFlex().SetDirection(tview.FlexColumn)
	row.SetBackgroundColor(colors.Background)

	domainInput := AppInputDualMode(colors)
	domainInput.SetText(domain)
	domainInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	domainInput.onModeChange = footerUpdater

	nameInput := AppInputDualMode(colors)
	nameInput.SetText(name)
	nameInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	nameInput.onModeChange = footerUpdater

	valueInput := NewHeaderValueInput(colors)
	valueInput.SetText(value)
	valueInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	valueInput.onModeChange = footerUpdater

	pathInput := AppInputDualMode(colors)
	pathInput.SetText(path)
	pathInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	pathInput.onModeChange = footerUpdater

	secureInput := AppInputDualMode(colors)
	secureInput.SetText(fmt.Sprintf("%t", secure))
	secureInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	secureInput.onModeChange = footerUpdater
	secureInput.SetTitleAlign(tview.AlignRight)

	httpOnlyInput := AppInputDualMode(colors)
	httpOnlyInput.SetText(fmt.Sprintf("%t", httpOnly))
	httpOnlyInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	httpOnlyInput.onModeChange = footerUpdater

	checkbox := AppCheckbox(config.C.UI.CheckboxOn, config.C.UI.CheckboxOff, enabled, colors)
	checkbox.SetChangedFunc(func(enabled bool) {
		if enabled {
			domainInput.SetBackgroundColor(colors.InputBackground)
			nameInput.SetBackgroundColor(colors.InputBackground)
			valueInput.SetBackgroundColor(colors.InputBackground)
			pathInput.SetBackgroundColor(colors.InputBackground)
			secureInput.SetBackgroundColor(colors.InputBackground)
			httpOnlyInput.SetBackgroundColor(colors.InputBackground)
		} else {
			domainInput.SetBackgroundColor(colors.Selection)
			nameInput.SetBackgroundColor(colors.Selection)
			valueInput.SetBackgroundColor(colors.Selection)
			pathInput.SetBackgroundColor(colors.Selection)
			secureInput.SetBackgroundColor(colors.Selection)
			httpOnlyInput.SetBackgroundColor(colors.Selection)
		}
		if saveCallback != nil {
			saveCallback()
		}
	})
	if !enabled {
		domainInput.SetBackgroundColor(colors.Selection)
		nameInput.SetBackgroundColor(colors.Selection)
		valueInput.SetBackgroundColor(colors.Selection)
		pathInput.SetBackgroundColor(colors.Selection)
		secureInput.SetBackgroundColor(colors.Selection)
		httpOnlyInput.SetBackgroundColor(colors.Selection)
	}

	removeButton := tview.NewButton(config.C.UI.HeaderRemoveIcon)
	removeButton.SetBackgroundColor(colors.Background)
	removeButton.SetLabelColor(colors.Foreground)
	removeButton.SetBorder(false)
	removeButton.SetStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Error))

	removeButton.SetFocusFunc(func() {
		removeButton.SetStyle(tcell.StyleDefault.Background(colors.SelectedBackground).Foreground(colors.Error))
		removeButton.SetActivatedStyle(tcell.StyleDefault.Background(colors.SelectedBackground).Foreground(colors.Error))
	})
	removeButton.SetBlurFunc(func() {
		removeButton.SetStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Error))
	})

	cookieRow := &CookieRow{
		DomainInput:   domainInput,
		NameInput:     nameInput,
		ValueInput:    valueInput,
		PathInput:     pathInput,
		SecureInput:   secureInput,
		HttpOnlyInput: httpOnlyInput,
		Checkbox:      checkbox,
		DeleteButton:  removeButton,
		Row:           row,
	}

	removeButton.SetSelectedFunc(func() {
		deleteCallback := func() {
			for i, r := range currentCookieRows {
				if r == cookieRow {
					currentCookieRows = append(currentCookieRows[:i], currentCookieRows[i+1:]...)
					refreshUI()
					if saveCallback != nil {
						saveCallback()
					}
					break
				}
			}
		}
		form := createDeleteCookieConfirm(app, pages, colors, name, deleteCallback)
		modal := createSizedModal(form, modalSizeForm, tcell.ColorDefault)
		pages.AddPage("deleteCookie", modal, true, true)
		app.SetFocus(form)
	})

	spacer := tview.NewBox().SetBackgroundColor(colors.Background)
	row.AddItem(domainInput, 15, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(nameInput, 15, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(valueInput, 15, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(pathInput, 8, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(secureInput, 9, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(httpOnlyInput, 9, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(checkbox, 3, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(removeButton, 3, 0, false)
	row.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 0, 1, false)

	currentCookieRows = append(currentCookieRows, cookieRow)
	cookiesList.AddItem(row, rowHeight, 0, false)

	separator := tview.NewBox().SetBackgroundColor(colors.Background)
	separator.SetBorder(false)
	cookiesList.AddItem(separator, 1, 0, false)
}

// addHeaderRow adds a new key-value header input row to the headers list
func addHeaderRow(headersList *tview.Flex,
	colors *ColorManager,
	refreshUI func(),
	saveCallback func(),
	focusSetter func(tview.Primitive),
	footerUpdater func(),
) {
	row := tview.NewFlex().SetDirection(tview.FlexColumn)
	row.SetBackgroundColor(colors.Background)

	keyInput := AppInputDualMode(colors)
	keyInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	keyInput.onModeChange = footerUpdater

	valueInput := NewHeaderValueInput(colors) // app will be set later if needed
	valueInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	valueInput.onModeChange = footerUpdater

	checkbox := AppCheckbox(config.C.UI.CheckboxOn, config.C.UI.CheckboxOff, true, colors)
	checkbox.SetEnabled(true)
	checkbox.SetChangedFunc(func(enabled bool) {
		if enabled {
			keyInput.SetBackgroundColor(colors.InputBackground)
			valueInput.SetBackgroundColor(colors.InputBackground)
		} else {
			keyInput.SetBackgroundColor(colors.Selection)
			valueInput.SetBackgroundColor(colors.Selection)
		}
		if saveCallback != nil {
			saveCallback()
		}
	})

	removeButton := tview.NewButton(config.C.UI.HeaderRemoveIcon)
	removeButton.SetBackgroundColor(colors.Background)
	removeButton.SetLabelColor(colors.Foreground)
	removeButton.SetBorder(false)
	removeButton.SetStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Error))

	removeButton.SetFocusFunc(func() {
		removeButton.SetStyle(tcell.StyleDefault.Background(colors.SelectedBackground).Foreground(colors.Error))
		removeButton.SetActivatedStyle(tcell.StyleDefault.Background(colors.SelectedBackground).Foreground(colors.Error))
	})
	removeButton.SetBlurFunc(func() {
		removeButton.SetStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Error))
	})

	headerRow := &HeaderRow{
		KeyInput:     keyInput,
		ValueInput:   valueInput,
		Checkbox:     checkbox,
		DeleteButton: removeButton,
		Row:          row,
	}

	removeButton.SetSelectedFunc(func() {
		// Find and remove this row
		for i, r := range currentHeaderRows {
			if r == headerRow {
				currentHeaderRows = append(currentHeaderRows[:i], currentHeaderRows[i+1:]...)
				refreshUI()
				if saveCallback != nil {
					saveCallback()
				}
				break
			}
		}
	})

	spacer := tview.NewBox().SetBackgroundColor(colors.Background)
	row.AddItem(keyInput, headerInputWidth, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(valueInput, headerInputWidth, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(checkbox, 3, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(removeButton, 3, 0, false)
	row.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 0, 1, false)

	currentHeaderRows = append(currentHeaderRows, headerRow)
	headersList.AddItem(row, rowHeight, 0, false)

	// Add separator line between rows
	separator := tview.NewBox().SetBackgroundColor(colors.Background)
	separator.SetBorder(false)
	headersList.AddItem(separator, 1, 0, false)

	// Update cycles if needed
	if headersCycle != nil {
		headersCycle.UpdateInputs()
	}
}

// addHeaderRowWithData adds a header row with pre-filled data
func addHeaderRowWithData(headersList *tview.Flex,
	colors *ColorManager,
	key string,
	value string,
	enabled bool,
	refreshUI func(),
	saveCallback func(),
	focusSetter func(tview.Primitive),
	footerUpdater func(),
) {
	row := tview.NewFlex().SetDirection(tview.FlexColumn)
	row.SetBackgroundColor(colors.Background)

	keyInput := AppInputDualMode(colors)
	keyInput.SetText(key)
	keyInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	keyInput.onModeChange = footerUpdater

	valueInput := NewHeaderValueInput(colors) // app will be set later if needed
	valueInput.SetText(value)
	valueInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	valueInput.onModeChange = footerUpdater

	checkbox := AppCheckbox(config.C.UI.CheckboxOn, config.C.UI.CheckboxOff, enabled, colors)
	checkbox.SetChangedFunc(func(enabled bool) {
		if enabled {
			keyInput.SetBackgroundColor(colors.InputBackground)
			valueInput.SetBackgroundColor(colors.InputBackground)
		} else {
			keyInput.SetBackgroundColor(colors.Selection)
			valueInput.SetBackgroundColor(colors.Selection)
		}
		if saveCallback != nil {
			saveCallback()
		}
	})
	if !enabled {
		keyInput.SetBackgroundColor(colors.Selection)
		valueInput.SetBackgroundColor(colors.Selection)
	}

	removeButton := tview.NewButton(config.C.UI.HeaderRemoveIcon)
	removeButton.SetBackgroundColor(colors.Background)
	removeButton.SetLabelColor(colors.Foreground)
	removeButton.SetBorder(false)
	removeButton.SetStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Error))

	removeButton.SetFocusFunc(func() {
		removeButton.SetStyle(tcell.StyleDefault.Background(colors.SelectedBackground).Foreground(colors.Error))
		removeButton.SetActivatedStyle(tcell.StyleDefault.Background(colors.SelectedBackground).Foreground(colors.Error))
	})
	removeButton.SetBlurFunc(func() {
		removeButton.SetStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Error))
	})

	headerRow := &HeaderRow{
		KeyInput:     keyInput,
		ValueInput:   valueInput,
		Checkbox:     checkbox,
		DeleteButton: removeButton,
		Row:          row,
	}

	removeButton.SetSelectedFunc(func() {
		// Find and remove this row
		for i, r := range currentHeaderRows {
			if r == headerRow {
				currentHeaderRows = append(currentHeaderRows[:i], currentHeaderRows[i+1:]...)
				refreshUI()
				if saveCallback != nil {
					saveCallback()
				}
				break
			}
		}
	})

	// Handle Tab navigation for delete button
	removeButton.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyTab {
			// Tab from delete button to next row's key input
			// Simple implementation: cycle to first row's key input
			if len(currentHeaderRows) > 0 {
				firstRow := currentHeaderRows[0]
				focusSetter(firstRow.KeyInput)
			}
			return nil
		}
		return event
	})

	// Handle Tab to add new header row when on the last value input
	valueInput.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyTab {
			// Check if this is the last value input
			if len(currentHeaderRows) > 0 && currentHeaderRows[len(currentHeaderRows)-1] == headerRow {
				// Tab from last value input to Add Header button
				if currentAddHeaderButton != nil {
					focusSetter(currentAddHeaderButton)
				}
				return nil
			}
		}
		return event
	})

	spacer := tview.NewBox().SetBackgroundColor(colors.Background)
	row.AddItem(keyInput, headerInputWidth, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(valueInput, headerInputWidth, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(checkbox, 3, 0, false)
	row.AddItem(spacer, 1, 0, false)
	row.AddItem(removeButton, 3, 0, false)
	row.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 0, 1, false)

	currentHeaderRows = append(currentHeaderRows, headerRow)
	headersList.AddItem(row, rowHeight, 0, false)

	separator := tview.NewBox().SetBackgroundColor(colors.Background)
	separator.SetBorder(false)
	headersList.AddItem(separator, 1, 0, false)

	// Update cycles if needed
	if headersCycle != nil {
		headersCycle.UpdateInputs()
	}
}

// addEnvVarRowWithData adds an environment variable row with pre-filled data
func addEnvVarRowWithData(
	variablesList *tview.Flex,
	colors *ColorManager,
	key, value string,
	refreshUI func(),
	saveCallback func(),
	focusSetter func(tview.Primitive),
) {
	row := tview.NewFlex().SetDirection(tview.FlexColumn)
	row.SetBackgroundColor(colors.Background)

	keyInput := tview.NewInputField()
	keyInput.SetBackgroundColor(colors.Background)
	keyInput.SetFieldBackgroundColor(colors.Background)
	keyInput.SetFieldTextColor(colors.Foreground)
	keyInput.SetLabelColor(colors.Foreground)
	keyInput.SetPlaceholder("Variable name")
	keyInput.SetPlaceholderStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Foreground))
	keyInput.SetText(key)
	keyInput.SetFieldStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Foreground))
	if saveCallback != nil {
		keyInput.SetChangedFunc(func(text string) {
			saveCallback()
		})
		keyInput.SetBlurFunc(func() {
			saveCallback()
		})
	}

	valueInput := tview.NewInputField()
	valueInput.SetBackgroundColor(colors.Background)
	valueInput.SetFieldBackgroundColor(colors.Background)
	valueInput.SetFieldTextColor(colors.Foreground)
	valueInput.SetLabelColor(colors.Foreground)
	valueInput.SetPlaceholder("Variable value")
	valueInput.SetPlaceholderStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Foreground))
	valueInput.SetText(value)
	valueInput.SetFieldStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Foreground))
	if saveCallback != nil {
		valueInput.SetChangedFunc(func(text string) {
			saveCallback()
		})
		valueInput.SetBlurFunc(func() {
			saveCallback()
		})
	}

	removeButton := tview.NewButton(config.C.UI.HeaderRemoveIcon)
	removeButton.SetBackgroundColor(colors.Background)
	removeButton.SetLabelColor(colors.Foreground)
	removeButton.SetBorder(false)
	removeButton.SetStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Foreground))

	envVarRow := &EnvVarRow{
		KeyInput:     keyInput,
		ValueInput:   valueInput,
		DeleteButton: removeButton,
		Row:          row,
	}

	removeButton.SetSelectedFunc(func() {
		// Find and remove this row
		for i, r := range currentEnvRows {
			if r == envVarRow {
				currentEnvRows = append(currentEnvRows[:i], currentEnvRows[i+1:]...)
				refreshUI()
				if saveCallback != nil {
					saveCallback()
				}
				break
			}
		}
	})

	// Handle Tab navigation for delete button
	removeButton.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyTab {
			// Tab from delete button to next row's key input
			// Simple implementation: cycle to first row's key input
			if len(currentEnvRows) > 0 {
				firstRow := currentEnvRows[0]
				focusSetter(firstRow.KeyInput)
			}
			return nil
		}
		return event
	})

	// Handle Shift+Tab navigation between key/value inputs
	keyInput.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyBacktab {
			// Shift+Tab: Find current row index and move to previous row's value input
			currentIndex := -1
			for i, row := range currentEnvRows {
				if row == envVarRow {
					currentIndex = i
					break
				}
			}

			if currentIndex > 0 {
				// Move to previous row's value input
				prevRow := currentEnvRows[currentIndex-1]
				focusSetter(prevRow.ValueInput)
			} else {
				// First row, cycle to last row's value input
				lastRow := currentEnvRows[len(currentEnvRows)-1]
				focusSetter(lastRow.ValueInput)
			}
			return nil
		}
		return event
	})

	valueInput.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyBacktab {
			// Shift+Tab: Move to key input of same row
			focusSetter(keyInput)
			return nil
		}
		return event
	})

	// Wrap button in a container to match row height
	buttonContainer := tview.NewFlex().SetDirection(tview.FlexColumn)
	buttonContainer.SetBackgroundColor(colors.Background)
	buttonContainer.AddItem(nil, 0, 1, false)
	buttonContainer.AddItem(removeButton, 1, 0, false)
	buttonContainer.AddItem(nil, 0, 1, false)

	spacer := tview.NewBox().SetBackgroundColor(colors.Background)
	row.AddItem(keyInput, headerInputWidth, 0, false)
	row.AddItem(spacer, 5, 0, false)
	row.AddItem(valueInput, headerInputWidth, 0, false)
	row.AddItem(buttonContainer, 4, 0, false)

	currentEnvRows = append(currentEnvRows, envVarRow)
	variablesList.AddItem(row, rowHeight, 0, false)

	// Add separator line between rows
	separator := tview.NewBox().SetBackgroundColor(colors.Background)
	separator.SetBorder(false)
	variablesList.AddItem(separator, 1, 0, false)

	// Update cycles if needed
	if headersCycle != nil {
		headersCycle.UpdateInputs()
	}
}

// addEnvVarRow adds a new environment variable row to the variables list
func addEnvVarRow(variablesList *tview.Flex,
	colors *ColorManager,
	refreshUI func(),
	saveCallback func(),
	focusSetter func(tview.Primitive),
) {
	row := tview.NewFlex().SetDirection(tview.FlexColumn)
	row.SetBackgroundColor(colors.Background)

	keyInput := tview.NewInputField()
	keyInput.SetBackgroundColor(colors.Background)
	keyInput.SetFieldBackgroundColor(colors.Background)
	keyInput.SetFieldTextColor(colors.Foreground)
	keyInput.SetLabelColor(colors.Foreground)
	keyInput.SetPlaceholder("Variable name")
	keyInput.SetPlaceholderStyle(tcell.StyleDefault.Background(colors.Background).Foreground(hexToColor("#4A5053")))
	keyInput.SetFieldStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Foreground))
	keyInput.SetFieldBackgroundColor(colors.Background)
	keyInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	keyInput.SetBlurFunc(func() {
		if saveCallback != nil {
			saveCallback()
		}
	})

	valueInput := tview.NewInputField()
	valueInput.SetBackgroundColor(colors.Background)
	valueInput.SetFieldBackgroundColor(colors.Background)
	valueInput.SetFieldTextColor(colors.Foreground)
	valueInput.SetLabelColor(colors.Foreground)
	valueInput.SetPlaceholder("Variable value")
	valueInput.SetPlaceholderStyle(tcell.StyleDefault.Background(colors.Background).Foreground(hexToColor("#4A5053")))
	valueInput.SetFieldStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Foreground))
	valueInput.SetFieldBackgroundColor(colors.Background)
	valueInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	valueInput.SetBlurFunc(func() {
		if saveCallback != nil {
			saveCallback()
		}
	})

	removeButton := tview.NewButton(config.C.UI.HeaderRemoveIcon)
	removeButton.SetBackgroundColor(colors.Background)
	removeButton.SetLabelColor(colors.Foreground)
	removeButton.SetBorder(false)
	removeButton.SetStyle(tcell.StyleDefault.Background(colors.Background).Foreground(colors.Foreground))

	envVarRow := &EnvVarRow{
		KeyInput:     keyInput,
		ValueInput:   valueInput,
		DeleteButton: removeButton,
		Row:          row,
	}

	removeButton.SetSelectedFunc(func() {
		// Find and remove this row
		for i, r := range currentEnvRows {
			if r == envVarRow {
				currentEnvRows = append(currentEnvRows[:i], currentEnvRows[i+1:]...)
				refreshUI()
				if saveCallback != nil {
					saveCallback()
				}
				break
			}
		}
	})

	// Handle Tab navigation for delete button
	removeButton.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyTab {
			// Tab from delete button to next row's key input
			// Simple implementation: cycle to first row's key input
			if len(currentEnvRows) > 0 {
				firstRow := currentEnvRows[0]
				focusSetter(firstRow.KeyInput)
			}
			return nil
		}
		return event
	})

	// Handle Tab to add new variable row when on the last value input
	valueInput.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyTab {
			// Check if this is the last value input
			if len(currentEnvRows) > 0 && currentEnvRows[len(currentEnvRows)-1] == envVarRow {
				// Cycle back to first key input
				firstRow := currentEnvRows[0]
				focusSetter(firstRow.KeyInput)
				return nil
			}
		}
		return event
	})

	// Wrap button in a container to match row height
	buttonContainer := tview.NewFlex().SetDirection(tview.FlexColumn)
	buttonContainer.SetBackgroundColor(colors.Background)
	buttonContainer.AddItem(nil, 0, 1, false)
	buttonContainer.AddItem(removeButton, 1, 0, false)
	buttonContainer.AddItem(nil, 0, 1, false)

	spacer := tview.NewBox().SetBackgroundColor(colors.Background)
	row.AddItem(keyInput, headerInputWidth, 0, false)
	row.AddItem(spacer, 5, 0, false)
	row.AddItem(valueInput, headerInputWidth, 0, false)
	row.AddItem(buttonContainer, 4, 0, false)

	currentEnvRows = append(currentEnvRows, envVarRow)
	variablesList.AddItem(row, rowHeight, 0, false)

	// Add separator line between rows
	separator := tview.NewBox().SetBackgroundColor(colors.Background)
	separator.SetBorder(false)
	variablesList.AddItem(separator, 1, 0, false)

	// Update cycles if needed
	if headersCycle != nil {
		headersCycle.UpdateInputs()
	}
}

func setHeadersInUI(colors *ColorManager, headers map[string]workspace.Entry, saveCallback func(), focusSetter func(tview.Primitive), footerUpdater func()) {
	currentHeaderRows = []*HeaderRow{}
	if currentHeadersListWrapper != nil {
		currentHeadersListWrapper.SetScrollRow(0)
	}

	if currentHeadersList != nil {
		currentHeadersList.Clear()

		// Add rows for each header (sorted by key for consistent ordering)
		var keys []string
		for key := range headers {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		for _, key := range keys {
			entry := headers[key]
			addHeaderRowWithData(currentHeadersList, colors, key, entry.Value, entry.Enabled, func() {
				setHeadersInUI(colors, getHeadersFromUI(), saveCallback, focusSetter, footerUpdater)
			}, saveCallback, focusSetter, footerUpdater)
		}

		// Don't automatically add empty row - user can use Add Header button
	}

	// Update the "Add Header" button callback to use the new saveCallback
	if currentAddHeaderButton != nil && currentHeadersList != nil {
		// Create a refresh function for the headers list
		refreshHeadersUI := func() {
			if currentHeadersList != nil {
				currentHeadersList.Clear()
				for _, row := range currentHeaderRows {
					currentHeadersList.AddItem(row.Row, rowHeight, 0, false)
				}
			}
		}

		// Update the "Add Header" button's callback
		currentAddHeaderButton.SetSelectedFunc(func() {
			addHeaderRow(currentHeadersList, colors, refreshHeadersUI, saveCallback, focusSetter, footerUpdater)
		})
	}

	// Update the "Delete All" button callback to use the new saveCallback
	if currentDeleteAllHeadersButton != nil {
		// Note: We need app and pages to create the confirmation modal
		// These are not available in setHeadersInUI, so we can't update this fully
		// The delete callback will still use the old saveCallback
		// For now, we'll leave it as is since the main issue is with adding headers
		// When the button is clicked, it will use the original callback
		// which has access to app and pages
	}
}

func getHeadersFromUI() map[string]workspace.Entry {
	headers := make(map[string]workspace.Entry)
	for _, row := range currentHeaderRows {
		key := strings.TrimSpace(row.KeyInput.GetText())
		value := strings.TrimSpace(row.ValueInput.GetText())
		if key != "" {
			enabled := row.Checkbox == nil || row.Checkbox.IsEnabled()
			headers[key] = workspace.Entry{Value: value, Enabled: enabled}
		}
	}
	return headers
}

// getEnvVarsFromUI extracts environment variables from the current UI state
func getEnvVarsFromUI() map[string]string {
	variables := make(map[string]string)
	for _, row := range currentEnvRows {
		key := strings.TrimSpace(row.KeyInput.GetText())
		value := strings.TrimSpace(row.ValueInput.GetText())
		if key != "" {
			variables[key] = value
		}
	}
	return variables
}

func getQueryParamsFromUI() map[string]workspace.Entry {
	params := make(map[string]workspace.Entry)
	for _, row := range currentQueryRows {
		key := strings.TrimSpace(row.KeyInput.GetText())
		value := strings.TrimSpace(row.ValueInput.GetText())
		if key != "" {
			enabled := row.Checkbox == nil || row.Checkbox.IsEnabled()
			params[key] = workspace.Entry{Value: value, Enabled: enabled}
		}
	}
	return params
}

func setQueryParamsInUI(colors *ColorManager, params map[string]workspace.Entry, saveCallback func(), focusSetter func(tview.Primitive), footerUpdater func()) {
	currentQueryRows = []*QueryParamRow{}
	if currentQueryParamsListWrapper != nil {
		currentQueryParamsListWrapper.SetScrollRow(0)
	}

	if currentQueryParamsList != nil {
		currentQueryParamsList.Clear()

		var keys []string
		for key := range params {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		for _, key := range keys {
			entry := params[key]
			addQueryParamRowWithData(currentQueryParamsList, colors, key, entry.Value, entry.Enabled, func() {
				setQueryParamsInUI(colors, getQueryParamsFromUI(), saveCallback, focusSetter, footerUpdater)
			}, saveCallback, focusSetter, footerUpdater)
		}
	}

	if currentAddQueryParamButton != nil && currentQueryParamsList != nil {
		refreshQueryParamsUI := func() {
			if currentQueryParamsList != nil {
				currentQueryParamsList.Clear()
				for _, row := range currentQueryRows {
					currentQueryParamsList.AddItem(row.Row, rowHeight, 0, false)
				}
			}
		}

		currentAddQueryParamButton.SetSelectedFunc(func() {
			addQueryParamRow(currentQueryParamsList, colors, refreshQueryParamsUI, saveCallback, focusSetter, footerUpdater)
		})
	}
}

// setEnvVarsInUI populates the UI with the given environment variables
func setEnvVarsInUI(colors *ColorManager, variables map[string]string, saveCallback func(), focusSetter func(tview.Primitive)) {
	// Clear existing rows
	currentEnvRows = []*EnvVarRow{}

	if currentEnvVarsList != nil {
		currentEnvVarsList.Clear()

		// Add rows for each variable (sorted by key for consistent ordering)
		var keys []string
		for key := range variables {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		for _, key := range keys {
			value := variables[key]
			addEnvVarRowWithData(currentEnvVarsList, colors, key, value, func() {
				// Refresh function - for now just rebuild the list
				setEnvVarsInUI(colors, getEnvVarsFromUI(), saveCallback, focusSetter)
			}, saveCallback, focusSetter)
		}

		// Always add one empty row
		addEnvVarRow(currentEnvVarsList, colors, func() {
			setEnvVarsInUI(colors, getEnvVarsFromUI(), saveCallback, focusSetter)
		}, saveCallback, focusSetter)
	}

	// Update cycles if needed
	if headersCycle != nil {
		headersCycle.UpdateInputs()
	}
}

// createResponseInfoBar creates the response information bar
func createResponseInfoBar(colors *ColorManager, resp *HTTPResponse, lastTime *time.Time, copyCallback func(), saveCallback func(), history *responseHistoryState) (*tview.Flex, *tview.TextView, int, *tview.DropDown) {
	infoBar := tview.NewFlex().SetDirection(tview.FlexColumn)
	infoBar.SetBackgroundColor(colors.Background)

	var timeText *tview.TextView

	// Copy button - always visible
	copyButtonSize := 3
	saveButtonSize := 3

	// History dropdown is rendered only when there are multiple stored responses.
	// When present it replaces the plain time text in the time slot, keeping the
	// original realtime "…ago" counter but adding the dropdown affordance.
	historyDropdownWidth := 0
	var historyDropdown *tview.DropDown
	if history != nil && len(history.labels) > 1 {
		historyDropdownWidth = historyDropdownContentWidth(history.labels)
		historyDropdown = createDropDownWithOpenOnFocus("", history.labels, colors, false)
		historyDropdown.SetBorder(false)
		// Theme the closed field like the original time counter.
		historyDropdown.SetFieldBackgroundColor(colors.Border)
		historyDropdown.SetFieldTextColor(colors.Foreground)
		// Chevron after the selected option when closed, as a dropdown affordance.
		historyDropdown.SetTextOptions("", "", "", " ▾", "")
		// Select the currently rendered response (fall back to newest). The
		// current option must be set BEFORE the selected callback is attached:
		// SetCurrentOption fires the selected func, which would otherwise loop
		// back into a re-render.
		current := history.selected
		if current < 0 || current >= len(history.labels) {
			current = len(history.labels) - 1
		}
		historyDropdown.SetCurrentOption(current)
		historyDropdown.SetSelectedFunc(func(_ string, index int) {
			if index >= 0 && index < len(history.indexes) && history.onSelect != nil {
				history.onSelect(history.indexes[index])
			}
		})
	}

	if resp == nil {
		// No response yet
		noResponseText := tview.NewTextView()
		noResponseText.SetBackgroundColor(colors.Background)
		noResponseText.SetTextColor(colors.Foreground)
		noResponseText.SetText("No response")
		infoBar.AddItem(noResponseText, 0, 1, false)
		return infoBar, nil, 14 + historyDropdownWidth, historyDropdown // "No response" is 11 chars, plus copy button width 3, plus some padding
	} else {
		if copyCallback != nil {
			copyIcon := config.C.UI.CopyResponseIcon
			if copyIcon == "" {
				copyIcon = "📋"
			}
			copyButton := NewCustomButtonWithColors(copyIcon, colors)
			copyButton.SetSelectedFunc(copyCallback)
			infoBar.AddItem(copyButton, copyButtonSize, 0, false)
		}
		if saveCallback != nil {
			exportIcon := config.C.UI.ExportResponseIcon
			if exportIcon == "" {
				exportIcon = "💾"
			}
			saveButton := NewCustomButtonWithColors(exportIcon, colors)
			saveButton.SetSelectedFunc(saveCallback)
			infoBar.AddItem(saveButton, saveButtonSize, 0, false)
		}
	}

	// Determine status background color
	var statusBgColor, statusFgColor tcell.Color
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		statusBgColor = colors.StatusSuccessBg
		statusFgColor = colors.StatusSuccessFg
	} else if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		statusBgColor = colors.StatusRedirectBg
		statusFgColor = colors.StatusRedirectFg
	} else if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		statusBgColor = colors.StatusClientErrorBg
		statusFgColor = colors.StatusClientErrorFg
	} else if resp.StatusCode >= 500 {
		statusBgColor = colors.StatusServerErrorBg
		statusFgColor = colors.StatusServerErrorFg
	} else {
		statusBgColor = colors.StatusDefaultBg
		statusFgColor = colors.StatusDefaultFg
	}

	// Status code and status
	statusTextSize := 5
	statusText := tview.NewTextView()
	statusText.SetBackgroundColor(statusBgColor)
	statusText.SetTextColor(statusFgColor)
	statusText.SetText(fmt.Sprintf("%d", resp.StatusCode))
	statusText.SetTextAlign(tview.AlignCenter)
	infoBar.AddItem(statusText, statusTextSize, 0, false)

	// Size
	minSizeWidth := 9
	sizeText := tview.NewTextView()
	sizeText.SetBackgroundColor(colors.Border)
	sizeText.SetTextColor(colors.Foreground)
	sizeStr := fmt.Sprintf(" %s", humanize.IBytes(uint64(resp.BodySize)))
	sizeText.SetText(sizeStr)
	sizeText.SetTextAlign(tview.AlignCenter)
	sizeWidth := utf8.RuneCountInString(sizeStr)
	if sizeWidth < minSizeWidth {
		sizeWidth = minSizeWidth
	}
	infoBar.AddItem(sizeText, sizeWidth, 0, false)

	// Duration
	minDurationWidth := 7
	durationText := tview.NewTextView()
	durationText.SetBackgroundColor(colors.Border)
	durationText.SetTextColor(colors.Foreground)
	durationStr := " -"
	if resp.Duration > 0 {
		durationStr = fmt.Sprintf(" %v", resp.Duration.Round(time.Millisecond))
		if config.C.ShowPreparationTime && resp.TotalDuration > resp.Duration {
			durationStr = fmt.Sprintf(" %v / %v total", resp.Duration.Round(time.Millisecond), resp.TotalDuration.Round(time.Millisecond))
		}
	}
	durationText.SetText(durationStr)
	durationText.SetTextAlign(tview.AlignCenter)
	durationWidth := utf8.RuneCountInString(durationStr)
	durationWidth = max(durationWidth, minDurationWidth)
	infoBar.AddItem(durationText, durationWidth, 0, false)

	// Spacer between the duration and the time/dropdown so the two components
	// don't visually run together.
	timeSpacerWidth := 1
	infoBar.AddItem(tview.NewBox().SetBackgroundColor(colors.Border), timeSpacerWidth, 0, false)

	// Time: either the realtime "…ago" counter (no history) or the history
	// dropdown, which embeds the same counter with a dropdown affordance.
	minWidth := 16
	timeWidth := 0
	if historyDropdown != nil {
		// The dropdown takes the time slot; the width already accounts for the
		// chevron and the longest "…ago" label.
		timeWidth = historyDropdownWidth
		if timeWidth < minWidth {
			timeWidth = minWidth
		}
		infoBar.AddItem(historyDropdown, timeWidth, 0, false)
	} else {
		timeText = tview.NewTextView()
		timeText.SetBackgroundColor(colors.Border)
		timeText.SetTextColor(colors.Foreground)
		timeStr := " -"
		if lastTime != nil {
			timeStr = fmt.Sprintf(" %s", humanize.Time(*lastTime))
		}
		timeText.SetText(timeStr)
		timeText.SetTextAlign(tview.AlignLeft)
		timeWidth = utf8.RuneCountInString(timeStr)
		if timeWidth < minWidth {
			timeWidth = minWidth
		}
		infoBar.AddItem(timeText, timeWidth, 0, false)
	}

	totalWidth := statusTextSize + sizeWidth + durationWidth + timeSpacerWidth + timeWidth
	if resp != nil && copyCallback != nil {
		totalWidth = copyButtonSize + statusTextSize + sizeWidth + durationWidth + timeSpacerWidth + timeWidth
	}
	if resp != nil && saveCallback != nil {
		totalWidth = totalWidth + saveButtonSize
	}

	return infoBar, timeText, totalWidth, historyDropdown
}

// historyDropdownContentWidth returns a fixed width for the history dropdown
// based on the longest label plus the chevron suffix (" ▾") drawn after the
// selected option when the list is closed.
func historyDropdownContentWidth(labels []string) int {
	maxLen := 0
	for _, l := range labels {
		if n := utf8.RuneCountInString(l); n > maxLen {
			maxLen = n
		}
	}
	// Chevron suffix is a leading space plus the glyph.
	return maxLen + utf8.RuneCountInString(" ▾")
}

// createRequestDataTabs creates the request data tabs interface
func createRequestDataTabs(bodyViewPanel *tview.TextView, bodyEditPanel *tview.TextArea, colors *ColorManager, saveCallback func(), focusSetter func(tview.Primitive), tabIndexSetter func(int), panelFocusSetter func(tview.Primitive), footerUpdater func(), app *tview.Application, pages *tview.Pages, currentRequest *workspace.Request) (*tview.Flex, *tview.Pages, *tview.Flex, *tview.Flex, *tview.TextView, *tview.TextView, *tview.Flex, *tview.Flex, *tview.DropDown, *tview.Flex, func()) {
	// Create main request data container
	requestDataTabs := tview.NewFlex().SetDirection(tview.FlexRow)
	requestDataTabs.SetBackgroundColor(colors.Background)
	requestDataTabs.SetBorder(true)
	requestDataTabs.SetBorderColor(colors.Border)
	requestDataTabs.SetTitle(" Request ")
	requestDataTabs.SetTitleColor(colors.Title)

	// Create content type dropdown
	contentTypeDropdown := createDropDown(
		"Content Type:",
		requestContentTypes,
		colors,
	)
	contentTypeDropdown.SetBorder(false)
	contentTypeDropdown.SetCurrentOption(0)

	// Create tab pages
	tabPages := tview.NewPages()
	tabPages.SetBackgroundColor(colors.Background)

	// Create body container (switch between view and edit)
	bodyContainer := tview.NewFlex().SetDirection(tview.FlexRow)
	bodyContainer.SetBackgroundColor(colors.Background)
	bodyContainer.AddItem(bodyViewPanel, 0, 1, false)

	// Create multipart fields tab
	var initialBody string
	if currentRequest != nil {
		initialBody = currentRequest.Body
	}
	multipartFieldsTab, refreshMultipartFieldsUI := createMultipartFieldsTab(colors, initialBody, saveCallback, focusSetter, app, pages, footerUpdater)

	// Create auth tab
	authTab := createAuthTab(colors)

	var initialQueryParams map[string]workspace.Entry
	if currentRequest != nil {
		initialQueryParams = currentRequest.QueryParams
	}
	queryTab := createQueryParamsTabWithData(colors, initialQueryParams, saveCallback, focusSetter, app, pages, footerUpdater)

	// Create headers tab
	headersTab := createHeadersTabWithData(colors, nil, saveCallback, focusSetter, app, pages, footerUpdater)

	tabPages.AddPage(RequestTabInternalNames[0], bodyContainer, true, true)
	// tabPages.AddPage(RequestTabInternalNames[1], authTab, true, false)
	tabPages.AddPage(RequestTabInternalNames[1], queryTab, true, false)
	tabPages.AddPage(RequestTabInternalNames[2], headersTab, true, false)

	callback := func(index int) {
		if tabIndexSetter != nil {
			tabIndexSetter(index)
		}
		if footerUpdater != nil {
			footerUpdater()
		}
	}

	tabHeader := createTabHeader(RequestTabDisplayNames, colors, callback)

	topRow := tview.NewFlex().SetDirection(tview.FlexColumn)
	topRow.AddItem(tabHeader, 0, 1, false)
	spacer := tview.NewBox().SetBackgroundColor(colors.Background)
	topRow.AddItem(spacer, 0, 1, false)

	// Add to main container
	requestDataTabs.AddItem(topRow, 1, 0, false)
	requestDataTabs.AddItem(tabPages, 0, 1, true)

	return requestDataTabs, tabPages, bodyContainer, tabHeader, bodyViewPanel, authTab, queryTab, headersTab, contentTypeDropdown, multipartFieldsTab, refreshMultipartFieldsUI
}

// createResponseTabs creates the response tabs interface
func createResponseTabs(colors *ColorManager, resp *HTTPResponse, lastTime *time.Time, tabCallback func(int), copyCallback func()) (*tview.Flex, *tview.Pages, *tview.Flex, *tview.Flex, *tview.Flex, *tview.TextView, tview.Primitive, *tview.Table, *tview.Table, *tview.TextView) {
	// Create main response container
	response := tview.NewFlex().SetDirection(tview.FlexRow)
	response.SetBackgroundColor(colors.Background)
	response.SetBorder(true)
	response.SetBorderColor(colors.Border)
	response.SetTitle(" Response ")
	response.SetTitleColor(colors.Title)

	// Create tab pages first
	responsePages := tview.NewPages()
	responsePages.SetBackgroundColor(colors.Background)

	// Create tab header
	var responseTabHeader *tview.Flex
	responseTabHeader = createTabHeader([]string{"Preview", "Headers", "Cookies", "Timeline"}, colors, func(index int) {
		// Switch to the selected response tab
		pageNames := []string{"preview", "headers", "cookies", "timeline"}
		if index >= 0 && index < len(pageNames) {
			responsePages.SwitchToPage(pageNames[index])
		}
		updateResponseTabHeader(responseTabHeader, index, colors)
		if tabCallback != nil {
			tabCallback(index)
		}
	})

	// Create info bar
	responseInfoBar, responseTimeText, infoBarWidth, _ := createResponseInfoBar(colors, resp, lastTime, copyCallback, nil, nil)

	// Create top row with tab header and info bar
	topRow := tview.NewFlex().SetDirection(tview.FlexColumn)
	topRow.SetBackgroundColor(colors.Background)
	topRow.AddItem(responseTabHeader, 0, 1, false)
	spacer := tview.NewBox().SetBackgroundColor(colors.Background)
	topRow.AddItem(spacer, 0, 1, false)
	topRow.AddItem(responseInfoBar, infoBarWidth, 0, false)

	// Create individual tab panels
	responsePreviewPanel := createPanel(" Response Body ", colors, &PanelOptions{
		HasBorder: &[]bool{false}[0],
	})

	responseHeadersPanel := tview.NewTable()
	responseHeadersPanel.SetBorders(false)
	responseHeadersPanel.SetBackgroundColor(colors.Background)
	responseHeadersPanel.SetBorderColor(colors.Background)
	responseHeadersPanel.SetFixed(1, 0)
	responseHeadersPanel.SetSelectable(true, false)
	responseHeadersPanel.SetBorderPadding(1, 0, 1, 0)
	responseHeadersPanel.SetTitleColor(colors.Title)
	responseHeadersPanel.SetSelectedStyle(tcell.StyleDefault.Background(colors.Selection).Foreground(colors.Foreground))

	responseCookiesPanel := tview.NewTable()
	responseCookiesPanel.SetBorders(false)
	responseCookiesPanel.SetBackgroundColor(colors.Background)
	responseCookiesPanel.SetBorderColor(colors.Background)
	responseCookiesPanel.SetFixed(1, 0)
	responseCookiesPanel.SetSelectable(true, false)
	responseCookiesPanel.SetBorderPadding(1, 0, 1, 0)
	responseCookiesPanel.SetTitleColor(colors.Title)
	responseCookiesPanel.SetSelectedStyle(tcell.StyleDefault.Background(colors.Selection).Foreground(colors.Foreground))

	responseTimelinePanel := tview.NewTable()
	responseTimelinePanel.SetBorders(false)
	responseTimelinePanel.SetBackgroundColor(colors.Background)
	responseTimelinePanel.SetBorderColor(colors.Background)
	responseTimelinePanel.SetFixed(1, 0)
	responseTimelinePanel.SetSelectable(true, false)
	responseTimelinePanel.SetBorderPadding(1, 0, 1, 0)
	responseTimelinePanel.SetTitleColor(colors.Title)
	responseTimelinePanel.SetSelectedStyle(tcell.StyleDefault.Background(colors.Selection).Foreground(colors.Foreground))

	// Add pages
	responsePages.AddPage(responseTabInternalNames[0], responsePreviewPanel, true, true)
	responsePages.AddPage(responseTabInternalNames[1], responseHeadersPanel, true, false)
	responsePages.AddPage(responseTabInternalNames[2], responseCookiesPanel, true, false)
	responsePages.AddPage(responseTabInternalNames[3], responseTimelinePanel, true, false)

	// Add to main container
	response.AddItem(topRow, 1, 0, false)
	response.AddItem(responsePages, 0, 1, true)

	// Initialize response tabs with initial data
	updateResponseTabs(resp, lastTime, nil, response, responseTabHeader, &responseInfoBar, &responseTimeText, nil, &lastTime, responsePreviewPanel, responseHeadersPanel, responseCookiesPanel, responseTimelinePanel, colors, nil, nil)

	return response, responsePages, responseTabHeader, responseInfoBar, responseInfoBar, responsePreviewPanel, responseHeadersPanel, responseCookiesPanel, responseTimelinePanel, responseTimeText
}

// createModal creates a centered modal dialog
func createModal(p tview.Primitive, width, height int, backgroundColor tcell.Color) tview.Primitive {
	// Create a background box for the content area to ensure solid coverage
	contentBackground := tview.NewBox().SetBackgroundColor(backgroundColor)

	// Stack the content on top of the background box
	contentArea := tview.NewFlex().SetDirection(tview.FlexRow)
	contentArea.AddItem(contentBackground, 0, 1, false)
	contentArea.AddItem(p, height, 1, true)

	modal := tview.NewFlex().
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexRow).
			AddItem(nil, 0, 1, false).
			AddItem(contentArea, height, 1, true).
			AddItem(nil, 0, 1, false), width, 1, false).
		AddItem(nil, 0, 1, false)
	modal.SetBackgroundColor(backgroundColor)
	return modal
}

// URLVariableInput is a dual-mode input component for URLs with environment variables
type URLVariableInput struct {
	*tview.Pages
	viewMode         *tview.TextView
	editMode         *tview.InputField
	currentMode      string // "view" or "edit"
	rawText          string // The actual {{variable}} text
	variables        map[string]string
	onChanged        func(string)
	onEnterPressed   func()
	onModeChange     func()
	onExternalEditor func()
	colors           *ColorManager
	variableRegex    *regexp.Regexp
	app              *tview.Application
	lastWidth        int
}

// NewURLVariableInput creates a new dual-mode URL input component
func NewURLVariableInput(colors *ColorManager, app *tview.Application) *URLVariableInput {
	variableRegex := regexp.MustCompile(`\{\{[^}]+\}\}`)

	// Create view mode component (TextView)
	viewMode := tview.NewTextView().
		SetDynamicColors(true).
		SetWordWrap(false).
		SetScrollable(false)

	viewMode.SetBackgroundColor(colors.Background)
	viewMode.SetTextColor(colors.Foreground)
	viewMode.SetBorderPadding(0, 0, 1, 1)

	// Create edit mode component (InputField)
	editMode := tview.NewInputField()
	editMode.SetBackgroundColor(colors.Background)
	editMode.SetFieldBackgroundColor(colors.Background)
	editMode.SetFieldTextColor(colors.Foreground)
	editMode.SetBorder(false)

	// Ensure edit mode is properly focusable
	editMode.SetFocusFunc(func() {
		editMode.SetFieldBackgroundColor(colors.Selection)
	})

	editMode.SetBlurFunc(func() {
		editMode.SetFieldBackgroundColor(colors.Background)
	})

	// Create Pages container
	pages := tview.NewPages()
	pages.SetBackgroundColor(colors.Background)
	pages.AddPage("view", viewMode, true, true)
	pages.AddPage("edit", editMode, true, false)

	input := &URLVariableInput{
		Pages:         pages,
		viewMode:      viewMode,
		editMode:      editMode,
		currentMode:   "view",
		rawText:       "",
		variables:     make(map[string]string),
		colors:        colors,
		variableRegex: variableRegex,
		app:           app,
	}

	// Set up event handlers
	editMode.SetChangedFunc(func(text string) {
		input.rawText = text
		if input.onChanged != nil {
			input.onChanged(text)
		}
	})

	editMode.SetDoneFunc(func(key tcell.Key) {
		if key == tcell.KeyEnter && input.onEnterPressed != nil {
			input.onEnterPressed()
		} else if key == tcell.KeyEsc {
			input.switchToViewMode()
		}
	})

	// Set up view mode 'i' key to enter edit mode (vim-style) and F4 for external editor
	viewMode.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Rune() == 'i' {
			input.switchToEditMode()
			return nil
		}
		if event.Key() == tcell.KeyF4 && input.onExternalEditor != nil {
			input.onExternalEditor()
			return nil
		}
		return event
	})

	// Set up edit mode F4 key for external editor
	editMode.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyF4 && input.onExternalEditor != nil {
			input.onExternalEditor()
			return nil
		}
		return event
	})

	// Make view mode focusable and handle focus properly
	viewMode.SetFocusFunc(func() {
		// When view mode gets focus, ensure it's properly highlighted
		viewMode.SetBackgroundColor(colors.Selection)
	})

	viewMode.SetBlurFunc(func() {
		// When view mode loses focus, reset background
		viewMode.SetBackgroundColor(colors.Background)
	})

	return input
}

// switchToViewMode switches to view mode, showing rendered variables
func (u *URLVariableInput) switchToViewMode() {
	u.currentMode = "view"
	u.viewMode.SetBackgroundColor(u.colors.Background)
	u.Pages.SwitchToPage("view")
	u.updateViewMode()
	if u.onModeChange != nil {
		u.onModeChange()
	}
}

// switchToEditMode switches to edit mode, showing raw text
func (u *URLVariableInput) switchToEditMode() {
	u.currentMode = "edit"
	u.editMode.SetBackgroundColor(u.colors.Background)
	u.editMode.SetFieldBackgroundColor(u.colors.Background)
	u.editMode.SetText(u.rawText)
	u.Pages.SwitchToPage("edit")
	if u.onModeChange != nil {
		u.onModeChange()
	}
}

// Focus delegates focus to the appropriate child component
func (u *URLVariableInput) Focus(delegate func(p tview.Primitive)) {
	// Let the Pages container handle focus for the visible page
	u.Pages.Focus(delegate)
}

// Draw overrides the default Draw method to handle truncation in view mode
func (u *URLVariableInput) Draw(screen tcell.Screen) {
	if u.currentMode == "view" {
		_, _, width, _ := u.viewMode.GetInnerRect()
		if width > 0 && width != u.lastWidth {
			u.lastWidth = width
			u.updateViewModeWithWidth(width)
		}
	}
	u.Pages.Draw(screen)
}

// HasFocus returns whether the component or its children have focus

func (u *URLVariableInput) HasFocus() bool {
	if u.currentMode == "edit" {
		return u.editMode.HasFocus()
	}
	return u.viewMode.HasFocus()
}

// InputHandler delegates to the Pages container
func (u *URLVariableInput) InputHandler() func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
	return u.Pages.InputHandler()
}

// MouseHandler delegates to the Pages container
func (u *URLVariableInput) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
	return u.Pages.MouseHandler()
}

// updateViewMode renders the text with variables highlighted in view mode
func (u *URLVariableInput) updateViewMode() {
	u.lastWidth = 0
	u.updateViewModeWithWidth(0)
}

// updateViewModeWithWidth renders the text with variables highlighted and optional truncation
func (u *URLVariableInput) updateViewModeWithWidth(width int) {
	if u.rawText == "" {
		u.viewMode.SetText("")
		return
	}

	// Find all variable positions
	matches := u.variableRegex.FindAllStringIndex(u.rawText, -1)
	if len(matches) == 0 {
		text := u.rawText
		if width > 0 {
			// URLVariableInput has padding (1 left, 1 right)
			availableWidth := width - 2
			if availableWidth > 0 {
				text = TruncateTaggedString(text, availableWidth)
			}
		}
		u.viewMode.SetText(text)
		return
	}

	// Build result with proper spacing
	var result strings.Builder
	lastEnd := 0

	for i, match := range matches {
		start, end := match[0], match[1]

		// Add text before this variable
		result.WriteString(u.rawText[lastEnd:start])

		// Extract variable name (remove {{ and }})
		varName := u.rawText[start+2 : end-2]

		// Render variable with background color
		result.WriteString(fmt.Sprintf("[%s:%s:-]%s[-:-:-]",
			config.C.Theme.DropdownFocusedBackground,
			config.C.Theme.BorderFocusColor,
			getVariableDisplayLabel(varName)))

		// Add space only if next character is another variable (no text between)
		if i < len(matches)-1 && end == matches[i+1][0] {
			result.WriteString(" ")
		}

		lastEnd = end
	}

	// Add remaining text after last variable
	result.WriteString(u.rawText[lastEnd:])

	renderedText := result.String()
	if width > 0 {
		// URLVariableInput has padding (1 left, 1 right)
		availableWidth := width - 2
		if availableWidth > 0 {
			renderedText = TruncateTaggedString(renderedText, availableWidth)
		}
	}

	u.viewMode.SetText(renderedText)
}

// SetText sets the raw text and updates both modes
func (u *URLVariableInput) SetText(text string) {
	u.rawText = text
	if u.currentMode == "view" {
		u.updateViewMode()
	} else {
		u.editMode.SetText(text)
	}
	if u.onChanged != nil {
		u.onChanged(text)
	}
}

// GetText returns the current raw text
func (u *URLVariableInput) GetText() string {
	return u.rawText
}

// SetChangedFunc sets the callback for when text changes
func (u *URLVariableInput) SetChangedFunc(callback func(string)) {
	u.onChanged = callback
}

// SetDoneFunc sets the callback for when Enter is pressed
func (u *URLVariableInput) SetDoneFunc(callback func()) {
	u.onEnterPressed = callback
}

// SetExternalEditorFunc sets the callback for when F4 is pressed in either mode
func (u *URLVariableInput) SetExternalEditorFunc(callback func()) {
	u.onExternalEditor = callback
}

// HeaderValueInput is a dual-mode input component for header values with environment variables
type HeaderValueInput struct {
	*tview.Pages
	viewMode      *tview.TextView
	editMode      *tview.InputField
	currentMode   string // "view" or "edit"
	rawText       string // The actual {{variable}} text
	onChanged     func(string)
	onModeChange  func()
	colors        *ColorManager
	variableRegex *regexp.Regexp
	lastWidth     int
}

// NewHeaderValueInput creates a new dual-mode header value input component
func NewHeaderValueInput(colors *ColorManager) *HeaderValueInput {
	variableRegex := regexp.MustCompile(`\{\{[^}]+\}\}`)

	viewMode := tview.NewTextView().
		SetDynamicColors(true).
		SetWordWrap(false).
		SetScrollable(false)

	viewMode.SetBackgroundColor(colors.InputBackground)
	viewMode.SetTextColor(colors.Foreground)
	viewMode.SetBorderPadding(0, 0, 0, 0)

	editMode := tview.NewInputField()
	editMode.SetBackgroundColor(colors.Background)
	editMode.SetFieldBackgroundColor(colors.InputBackground)
	editMode.SetFieldTextColor(colors.Foreground)
	editMode.SetBorder(false)

	editMode.SetFocusFunc(func() {
		editMode.SetFieldBackgroundColor(colors.Error)
	})

	editMode.SetBlurFunc(func() {
		editMode.SetFieldBackgroundColor(colors.InputBackground)
	})

	pages := tview.NewPages()
	pages.SetBackgroundColor(colors.Background)
	pages.AddPage("view", viewMode, true, true)
	pages.AddPage("edit", editMode, true, false)

	input := &HeaderValueInput{
		Pages:         pages,
		viewMode:      viewMode,
		editMode:      editMode,
		currentMode:   "view",
		rawText:       "",
		colors:        colors,
		variableRegex: variableRegex,
	}

	editMode.SetChangedFunc(func(text string) {
		input.rawText = text
		if input.onChanged != nil {
			input.onChanged(text)
		}
	})

	editMode.SetDoneFunc(func(key tcell.Key) {
		if key == tcell.KeyEsc {
			input.switchToViewMode()
		}
	})

	viewMode.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Rune() == 'i' {
			input.switchToEditMode()
			return nil
		}
		return event
	})

	viewMode.SetFocusFunc(func() {
		viewMode.SetBackgroundColor(colors.SelectedBackground)
		viewMode.SetTextColor(colors.SelectedForeground)
	})

	viewMode.SetBlurFunc(func() {
		viewMode.SetBackgroundColor(colors.InputBackground)
		viewMode.SetTextColor(colors.Foreground)
	})

	return input
}

// switchToViewMode switches to view mode, showing rendered variables
func (h *HeaderValueInput) switchToViewMode() {
	h.currentMode = "view"
	h.viewMode.SetBackgroundColor(h.colors.InputBackground)
	h.Pages.SwitchToPage("view")
	h.updateViewMode()
	if h.onModeChange != nil {
		h.onModeChange()
	}
}

// switchToEditMode switches to edit mode, showing raw text
func (h *HeaderValueInput) switchToEditMode() {
	h.currentMode = "edit"
	h.editMode.SetBackgroundColor(h.colors.Background)
	h.editMode.SetFieldBackgroundColor(h.colors.InputBackground)
	h.editMode.SetText(h.rawText)
	h.Pages.SwitchToPage("edit")
	if h.onModeChange != nil {
		h.onModeChange()
	}
}

// Focus delegates focus to the appropriate child component
func (h *HeaderValueInput) Focus(delegate func(p tview.Primitive)) {
	// Let the Pages container handle focus for the visible page
	h.Pages.Focus(delegate)
}

// Draw overrides the default Draw method to handle truncation in view mode
func (h *HeaderValueInput) Draw(screen tcell.Screen) {
	if h.currentMode == "view" {
		_, _, width, _ := h.viewMode.GetInnerRect()
		if width > 0 && width != h.lastWidth {
			h.lastWidth = width
			h.updateViewModeWithWidth(width)
		}
	}
	h.Pages.Draw(screen)
}

// HasFocus returns whether the component or its children have focus

func (h *HeaderValueInput) HasFocus() bool {
	if h.currentMode == "edit" {
		return h.editMode.HasFocus()
	}
	return h.viewMode.HasFocus()
}

// InputHandler handles input for the component
func (h *HeaderValueInput) InputHandler() func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
	return func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
		// Handle 'i' key to switch to edit mode when in view mode
		if event.Rune() == 'i' && h.currentMode == "view" {
			h.switchToEditMode()
			// Focus the edit field
			setFocus(h.editMode)
			return
		}

		// For Tab/Backtab events, let them bubble up to parent navigation
		if event.Key() == tcell.KeyTab || event.Key() == tcell.KeyBacktab {
			// Return to let parent handle it
			return
		}
		// For other events, delegate to the Pages component
		if h.Pages.InputHandler() != nil {
			h.Pages.InputHandler()(event, setFocus)
		}
	}
}

// MouseHandler delegates to the Pages container
func (h *HeaderValueInput) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
	return h.Pages.MouseHandler()
}

// updateViewMode renders the text with variables highlighted in view mode
func (h *HeaderValueInput) updateViewMode() {
	h.lastWidth = 0
	h.updateViewModeWithWidth(0)
}

// updateViewModeWithWidth renders the text with variables highlighted and optional truncation
func (h *HeaderValueInput) updateViewModeWithWidth(width int) {
	if h.rawText == "" {
		h.viewMode.SetText("")
		return
	}

	// Find all variable positions
	matches := h.variableRegex.FindAllStringIndex(h.rawText, -1)
	if len(matches) == 0 {
		text := h.rawText
		if width > 0 {
			text = TruncateTaggedString(text, width)
		}
		h.viewMode.SetText(text)
		return
	}

	// Build result with proper spacing
	var result strings.Builder
	lastEnd := 0

	for i, match := range matches {
		start, end := match[0], match[1]

		// Add text before this variable
		result.WriteString(h.rawText[lastEnd:start])

		// Extract variable name (remove {{ and }})
		varName := h.rawText[start+2 : end-2]

		// Render variable with background color (same as URL component)
		result.WriteString(fmt.Sprintf("[%s:%s:-]%s[-:-:-]",
			config.C.Theme.DropdownFocusedBackground,
			config.C.Theme.BorderFocusColor,
			getVariableDisplayLabel(varName)))

		// Add space only if next character is another variable (no text between)
		if i < len(matches)-1 && end == matches[i+1][0] {
			result.WriteString(" ")
		}

		lastEnd = end
	}

	// Add remaining text after last variable
	result.WriteString(h.rawText[lastEnd:])

	renderedText := result.String()
	if width > 0 {
		renderedText = TruncateTaggedString(renderedText, width)
	}

	h.viewMode.SetText(renderedText)
}

// SetText sets the raw text and updates both modes
func (h *HeaderValueInput) SetText(text string) {
	h.rawText = text
	if h.currentMode == "view" {
		h.updateViewMode()
	} else {
		h.editMode.SetText(text)
	}
	if h.onChanged != nil {
		h.onChanged(text)
	}
}

// GetText returns the current raw text
func (h *HeaderValueInput) GetText() string {
	return h.rawText
}

// SetChangedFunc sets the callback for when text changes
func (h *HeaderValueInput) SetChangedFunc(callback func(string)) {
	h.onChanged = callback
}

// SetInputCapture sets input capture for the component
func (h *HeaderValueInput) SetInputCapture(capture func(*tcell.EventKey) *tcell.EventKey) {
	// Set input capture on both view and edit modes
	h.viewMode.SetInputCapture(capture)
	h.editMode.SetInputCapture(capture)
}

// IsEditMode returns true if the component is in edit mode
func (h *HeaderValueInput) IsEditMode() bool {
	return h.currentMode == "edit"
}

// MultipartFieldRow represents a single multipart field row in the UI.
// Name and Value use dual-mode inputs (with environment-variable rendering and
// view/edit modes) like Headers/Queries, while Type keeps its label + dropdown
// layout. An optional file picker is shown when Type == "file", and an
// enable/disable checkbox controls whether the row is sent.
type MultipartFieldRow struct {
	NameLabel        *tview.TextView
	NameInput        *HeaderKeyInput
	TypeLabel        *tview.TextView
	TypeDropdown     *tview.DropDown
	ValueLabel       *tview.TextView
	ValueInput       *HeaderValueInput
	FilePickerButton *CustomButton
	Checkbox         *CheckboxPrimitive
	DeleteButton     *CustomButton
	Row              *tview.Flex
}

// Global variables for multipart fields management
var currentMultipartFieldsTab *tview.Flex

var currentMultipartFieldsList *tview.Flex

var currentMultipartFieldsListWrapper *clipBox

var currentMultipartFieldRows []*MultipartFieldRow

// Multipart field configuration
var multipartFieldWidth = 18

var multipartRemoveButtonWidth = 5

var currentMultipartAddButton *CustomButton

var currentMultipartDeleteAllButton *CustomButton

// createMultipartFieldsTab creates the multipart fields management UI
func createMultipartFieldsTab(colors *ColorManager, initialBody string, saveCallback func(), focusSetter func(tview.Primitive), app *tview.Application, pages *tview.Pages, footerUpdater func()) (*tview.Flex, func()) {
	multipartContainer := tview.NewFlex().SetDirection(tview.FlexRow)
	multipartContainer.SetBackgroundColor(colors.Background)
	multipartContainer.SetBorder(true)
	multipartContainer.SetBorderColor(colors.Background)
	multipartContainer.SetTitleColor(colors.Title)
	multipartContainer.SetBackgroundColor(colors.Background)

	// Scrollable area for multipart field entries
	fieldsList := tview.NewFlex().SetDirection(tview.FlexRow)
	fieldsList.SetBackgroundColor(colors.Background)
	fieldsListWrapper := newClipBox(fieldsList, colors.Background)
	fieldsListWrapper.SetRowStride(1)

	// Store references for global access
	currentMultipartFieldsTab = multipartContainer
	currentMultipartFieldsList = fieldsList
	currentMultipartFieldsListWrapper = fieldsListWrapper

	// Initialize global multipart field rows
	currentMultipartFieldRows = []*MultipartFieldRow{}

	// Function to refresh the UI
	var refreshMultipartFieldsUI func()
	refreshMultipartFieldsUI = func() {
		fieldsList.Clear()
		for _, row := range currentMultipartFieldRows {
			fieldsList.AddItem(row.Row, 1, 0, false)
		}
		// Always add at least one empty row if no fields were parsed
		if len(currentMultipartFieldRows) == 0 {
			addMultipartFieldRow(fieldsList, colors, refreshMultipartFieldsUI, saveCallback, focusSetter, footerUpdater, app, pages)
		}
	}

	// Parse initial body content into fields if it exists
	if initialBody != "" {
		parsedFields := parseMultipartBody(initialBody)
		for _, field := range parsedFields {
			addMultipartFieldRowWithData(fieldsList, colors, field.Name, field.Type, field.Value, field.Enabled, refreshMultipartFieldsUI, saveCallback, focusSetter, footerUpdater, app, pages)
		}
	}

	// Always add at least one empty row if no fields were parsed
	if len(currentMultipartFieldRows) == 0 {
		addMultipartFieldRow(fieldsList, colors, refreshMultipartFieldsUI, saveCallback, focusSetter, footerUpdater, app, pages)
	}

	// Add button row at the top
	buttonRow := tview.NewFlex().SetDirection(tview.FlexColumn)
	buttonRow.SetBackgroundColor(colors.Background)

	addButton := createThemedButton(" Add Field ", colors)
	currentMultipartAddButton = addButton
	addButton.SetSelectedFunc(func() {
		addMultipartFieldRow(fieldsList, colors, refreshMultipartFieldsUI, saveCallback, focusSetter, footerUpdater, app, pages)
	})

	// Delete all button
	deleteAllButton := createThemedButton(" Delete All ", colors)
	currentMultipartDeleteAllButton = deleteAllButton
	deleteAllButton.SetSelectedFunc(func() {
		deleteCallback := func() {
			// Clear all multipart field rows
			currentMultipartFieldRows = []*MultipartFieldRow{}
			refreshMultipartFieldsUI()
			if saveCallback != nil {
				saveCallback()
			}
		}
		form := createDeleteAllMultipartFieldsConfirm(app, pages, colors, deleteCallback)
		modal := createSizedModal(form, modalSizeForm, tcell.ColorDefault)
		pages.AddPage("deleteAllMultipartFields", modal, true, true)
		app.SetFocus(form)
	})

	buttonRow.AddItem(addButton, 15, 0, false)
	buttonRow.AddItem(deleteAllButton, 15, 0, false)
	buttonRow.AddItem(tview.NewBox().SetBackgroundColor(colors.Background), 0, 1, false)

	multipartContainer.AddItem(buttonRow, 1, 0, false)

	// Add visual spacing between buttons and fields
	spacer := tview.NewBox().SetBackgroundColor(colors.Background)
	multipartContainer.AddItem(spacer, 1, 0, false)

	multipartContainer.AddItem(fieldsListWrapper, 0, 1, false)

	return multipartContainer, refreshMultipartFieldsUI
}

// addMultipartFieldRow adds a new multipart field input row to the fields list.
// The row uses dual-mode inputs (with variable rendering) like the Headers/Queries
// sections, plus a Type dropdown (text/text_multiline/file), an optional file picker,
// an enable/disable checkbox, and a delete button that opens a confirmation modal.
func addMultipartFieldRow(fieldsList *tview.Flex, colors *ColorManager, refreshUI func(), saveCallback func(), focusSetter func(tview.Primitive), footerUpdater func(), app *tview.Application, pages *tview.Pages) {
	addMultipartFieldRowWithData(fieldsList, colors, "", "text", "", true, refreshUI, saveCallback, focusSetter, footerUpdater, app, pages)
}

// addMultipartFieldRowWithData adds a multipart field row with pre-filled data.
// Name and Value use dual-mode inputs (environment-variable rendering, view/edit modes),
// matching Headers/Queries. Type keeps its label + dropdown layout. An optional file
// picker is shown when Type == "file", an enable/disable checkbox controls whether the
// row is sent, and the delete button opens a confirmation modal.
func addMultipartFieldRowWithData(fieldsList *tview.Flex, colors *ColorManager, name, fieldType, value string, enabled bool, refreshUI func(), saveCallback func(), focusSetter func(tview.Primitive), footerUpdater func(), app *tview.Application, pages *tview.Pages) {
	row := tview.NewFlex().SetDirection(tview.FlexColumn)
	row.SetBackgroundColor(colors.Background)

	// Name: label + dual-mode input (renders env variables like Headers/Queries)
	nameLabel := tview.NewTextView().SetText("Name: ")
	nameLabel.SetTextColor(colors.LabelColor)
	nameLabel.SetBackgroundColor(colors.Background)
	nameLabel.SetTextAlign(tview.AlignRight)

	nameInput := AppInputDualMode(colors)
	nameInput.SetText(name)
	nameInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	nameInput.onModeChange = footerUpdater

	// Type: label + dropdown
	typeOptions := []string{"text", "text_multiline", "file"}
	typeIndex := 0
	for i, opt := range typeOptions {
		if opt == fieldType {
			typeIndex = i
			break
		}
	}

	typeLabel := tview.NewTextView().SetText("Type: ")
	typeLabel.SetTextColor(colors.LabelColor)
	typeLabel.SetBackgroundColor(colors.Background)
	typeLabel.SetTextAlign(tview.AlignRight)

	typeDropdown := tview.NewDropDown().
		SetOptions(typeOptions, nil).
		SetCurrentOption(typeIndex).
		SetFieldBackgroundColor(colors.Background).
		SetFieldTextColor(colors.ValueColor)
	typeDropdown.SetBackgroundColor(colors.Background)

	// Value: label + dual-mode input
	valueLabel := tview.NewTextView().SetText("Value: ")
	valueLabel.SetTextColor(colors.LabelColor)
	valueLabel.SetBackgroundColor(colors.Background)
	valueLabel.SetTextAlign(tview.AlignRight)

	valueInput := NewHeaderValueInput(colors)
	valueInput.SetText(value)
	valueInput.SetChangedFunc(func(text string) {
		if saveCallback != nil {
			saveCallback()
		}
	})
	valueInput.onModeChange = footerUpdater

	// File picker button (only shown when type == "file")
	filePickerButton := createThemedButton("Browse", colors)
	filePickerButton.SetSelectedFunc(func() {
		openFilePickerModal(app, pages,
			func() string { return valueInput.GetText() },
			func(s string) { valueInput.SetText(s) },
			colors, saveCallback, filePickerButton)
	})

	checkbox := AppCheckbox(config.C.UI.CheckboxOn, config.C.UI.CheckboxOff, enabled, colors)
	checkbox.SetChangedFunc(func(enabled bool) {
		if enabled {
			nameInput.SetBackgroundColor(colors.InputBackground)
			valueInput.SetBackgroundColor(colors.InputBackground)
		} else {
			nameInput.SetBackgroundColor(colors.Selection)
			valueInput.SetBackgroundColor(colors.Selection)
		}
		if saveCallback != nil {
			saveCallback()
		}
	})
	if !enabled {
		nameInput.SetBackgroundColor(colors.Selection)
		valueInput.SetBackgroundColor(colors.Selection)
	}

	removeButton := createThemedButton(config.C.UI.MultipartRemoveIcon, colors)
	removeButton.SetBackgroundColor(colors.Background)

	fieldRow := &MultipartFieldRow{
		NameLabel:        nameLabel,
		NameInput:        nameInput,
		TypeLabel:        typeLabel,
		TypeDropdown:     typeDropdown,
		ValueLabel:       valueLabel,
		ValueInput:       valueInput,
		FilePickerButton: filePickerButton,
		Checkbox:         checkbox,
		DeleteButton:     removeButton,
		Row:              row,
	}

	// Function to rebuild row layout based on current type
	rebuildRowLayout := func() {
		row.Clear()
		bgBox := func() *tview.Box {
			return tview.NewBox().SetBackgroundColor(colors.Background)
		}
		// Name label + input
		row.AddItem(nameLabel, 6, 0, false)
		row.AddItem(nameInput, multipartFieldWidth, 0, false)
		row.AddItem(bgBox(), 1, 0, false)
		// Type label + dropdown
		row.AddItem(typeLabel, 6, 0, false)
		row.AddItem(typeDropdown, multipartFieldWidth, 0, false)
		row.AddItem(bgBox(), 1, 0, false)
		// Value label + dual-mode input
		row.AddItem(valueLabel, 7, 0, false)
		row.AddItem(valueInput, multipartFieldWidth, 0, false)
		row.AddItem(bgBox(), 1, 0, false)

		selectedType, _ := typeDropdown.GetCurrentOption()
		if selectedType == 2 { // "file" is option 2
			row.AddItem(filePickerButton, multipartFieldWidth, 0, false)
		} else {
			row.AddItem(bgBox(), multipartFieldWidth, 0, false)
		}
		row.AddItem(bgBox(), 1, 0, false)

		// Enable/disable checkbox
		row.AddItem(checkbox, 3, 0, false)
		row.AddItem(bgBox(), 1, 0, false)

		// Delete button
		row.AddItem(removeButton, multipartRemoveButtonWidth, 0, false)
	}

	typeDropdown.SetSelectedFunc(func(text string, index int) {
		rebuildRowLayout()
		if saveCallback != nil {
			saveCallback()
		}
	})

	// Per-row delete confirmation modal (mirrors delete-all confirm pattern).
	removeButton.SetSelectedFunc(func() {
		previousFocus := app.GetFocus()
		deleteCallback := func() {
			for i, r := range currentMultipartFieldRows {
				if r == fieldRow {
					currentMultipartFieldRows = append(currentMultipartFieldRows[:i], currentMultipartFieldRows[i+1:]...)
					break
				}
			}
			refreshUI()
			if multipartFieldsCycle != nil {
				multipartFieldsCycle.UpdateInputs()
			}
			if saveCallback != nil {
				saveCallback()
			}
		}
		form := createDeleteMultipartFieldConfirm(app, pages, colors, deleteCallback, previousFocus)
		modal := createSizedModal(form, modalSizeForm, tcell.ColorDefault)
		pages.AddPage("deleteMultipartField", modal, true, true)
		app.SetFocus(form)
	})

	// Handle Tab navigation for delete button (cycle to first row's name input).
	removeButton.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyTab {
			if len(currentMultipartFieldRows) > 0 && focusSetter != nil {
				focusSetter(currentMultipartFieldRows[0].NameInput)
			}
			return nil
		}
		return event
	})

	// Build initial layout
	rebuildRowLayout()

	currentMultipartFieldRows = append(currentMultipartFieldRows, fieldRow)
	refreshUI()

	if multipartFieldsCycle != nil {
		multipartFieldsCycle.UpdateInputs()
	}
}

// MultipartParsedField represents a single parsed multipart field, including its enabled state.
type MultipartParsedField struct {
	Name    string
	Type    string
	Value   string
	Enabled bool
}

// parseMultipartBody parses the multipart body string into structured fields.
// A leading '!' on the name part marks the field as disabled (see todo.md for the
// future structured migration). Disabled fields round-trip through save/load but are
// excluded from the wire body at send time (collectMultipartFieldsForSend).
func parseMultipartBody(body string) []MultipartParsedField {
	var fields []MultipartParsedField

	lines := strings.Split(body, "&")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// Parse format: [!]name=type:value or [!]name=value (defaults to text)
		if strings.Contains(line, "=") {
			parts := strings.SplitN(line, "=", 2)
			if len(parts) == 2 {
				name := strings.TrimSpace(parts[0])
				valuePart := strings.TrimSpace(parts[1])

				enabled := true
				if strings.HasPrefix(name, "!") {
					enabled = false
					name = strings.TrimPrefix(name, "!")
				}

				// Check if it's a file field
				if strings.HasPrefix(valuePart, "file:") {
					value := strings.TrimPrefix(valuePart, "file:")
					fields = append(fields, MultipartParsedField{Name: name, Type: "file", Value: value, Enabled: enabled})
				} else {
					fields = append(fields, MultipartParsedField{Name: name, Type: "text", Value: valuePart, Enabled: enabled})
				}
			}
		}
	}

	return fields
}

// collectMultipartFieldsFromUI collects all multipart fields from the UI and formats them as a string
// for persistence. Disabled rows are emitted with a leading '!' on the name part so the disabled
// state round-trips through save/load (see todo.md for the future structured migration).
func collectMultipartFieldsFromUI() string {
	var fields []string
	for _, row := range currentMultipartFieldRows {
		name := strings.TrimSpace(row.NameInput.GetText())
		fieldTypeIndex, _ := row.TypeDropdown.GetCurrentOption()
		value := strings.TrimSpace(row.ValueInput.GetText())

		prefix := ""
		if row.Checkbox != nil && !row.Checkbox.IsEnabled() {
			prefix = "!"
		}

		if fieldTypeIndex == 2 { // file
			fields = append(fields, prefix+name+"=file:"+value)
		} else {
			fields = append(fields, prefix+name+"="+value)
		}
	}
	return strings.Join(fields, "&")
}

// collectMultipartFieldsForSend collects only enabled multipart fields and formats them as a string
// suitable for the wire body (no disabled markers). Disabled rows are excluded entirely.
func collectMultipartFieldsForSend() string {
	var fields []string
	for _, row := range currentMultipartFieldRows {
		if row.Checkbox != nil && !row.Checkbox.IsEnabled() {
			continue
		}
		name := strings.TrimSpace(row.NameInput.GetText())
		fieldTypeIndex, _ := row.TypeDropdown.GetCurrentOption()
		value := strings.TrimSpace(row.ValueInput.GetText())

		if fieldTypeIndex == 2 { // file
			fields = append(fields, name+"=file:"+value)
		} else {
			fields = append(fields, name+"="+value)
		}
	}
	return strings.Join(fields, "&")
}

// updateMultipartFieldsFromBody updates the multipart fields UI from body text
func updateMultipartFieldsFromBody(body string, ui *UIOrchestrator) {
	// Only clear and rebuild if body actually contains multipart data
	parsedFields := parseMultipartBody(body)

	if len(parsedFields) > 0 {
		// Body contains multipart data, clear and rebuild
		currentMultipartFieldRows = []*MultipartFieldRow{}
		if currentMultipartFieldsListWrapper != nil {
			currentMultipartFieldsListWrapper.SetScrollRow(0)
		}
		if currentMultipartFieldsList != nil {
			// Use the real refresh function from UI orchestrator
			refreshFunc := ui.RefreshMultipartFieldsUI

			// Create callbacks
			saveCallback := func() {
				saveCurrentRequest(ui.CurrentRequest, ui.WorkspaceData)
			}
			focusSetter := func(p tview.Primitive) {
				ui.App.SetFocus(p)
			}

			for _, field := range parsedFields {
				addMultipartFieldRowWithData(currentMultipartFieldsList, ui.Colors, field.Name, field.Type, field.Value, field.Enabled, refreshFunc, saveCallback, focusSetter, ui.UpdateFooter, ui.App, ui.Pages)
			}

			// Refresh the UI after adding all fields - using the real refresh function
			if refreshFunc != nil {
				refreshFunc()
			}
		}
	} else if len(currentMultipartFieldRows) == 0 {
		// No multipart data in body AND no existing rows, add one empty row
		if currentMultipartFieldsList != nil {
			// Use the real refresh function
			refreshFunc := ui.RefreshMultipartFieldsUI

			// Create callbacks
			saveCallback := func() {
				saveCurrentRequest(ui.CurrentRequest, ui.WorkspaceData)
			}
			focusSetter := func(p tview.Primitive) {
				ui.App.SetFocus(p)
			}

			addMultipartFieldRow(currentMultipartFieldsList, ui.Colors, refreshFunc, saveCallback, focusSetter, ui.UpdateFooter, ui.App, ui.Pages)

			// Refresh the UI after adding the empty row
			if refreshFunc != nil {
				refreshFunc()
			}
		}
	}
	// If body is empty/not multipart but we have existing rows, keep them
}

// openFilePickerModal opens a modal for selecting a file. The current value is read via
// getText and the selected path is written via setText, allowing callers to pass dual-mode
// inputs (e.g. *HeaderValueInput) as well as plain *tview.InputField instances.
func openFilePickerModal(app *tview.Application, pages *tview.Pages, getText func() string, setText func(string), colors *ColorManager, callback func(), triggerPrimitive tview.Primitive) {
	currentPath := getText()

	// Callback when a file is selected
	onSelect := func(path string) {
		setText(path)
		if callback != nil {
			callback()
		}
		pages.RemovePage("filePickerModal")
		if triggerPrimitive != nil {
			app.SetFocus(triggerPrimitive)
		}
	}

	fb, err := createFileBrowser(currentPath, colors, onSelect)
	if err != nil {
		// Fallback if creation fails (e.g. permission error on WD), though createFileBrowser tries to handle it.
		// We could show an error modal here.
		return
	}

	// Container for the browser and buttons
	flex := tview.NewFlex().SetDirection(tview.FlexRow)
	flex.AddItem(fb.tree, 0, 1, true)

	// Button bar
	btnBar := tview.NewForm()
	btnBar.SetBackgroundColor(colors.Background)
	btnBar.SetButtonBackgroundColor(colors.ButtonBackground)
	btnBar.SetButtonTextColor(colors.Foreground)
	btnBar.SetButtonsAlign(tview.AlignCenter)

	btnBar.AddButton("Cancel", func() {
		pages.RemovePage("filePickerModal")
		if triggerPrimitive != nil {
			app.SetFocus(triggerPrimitive)
		}
	})

	flex.AddItem(btnBar, 3, 0, false)

	// Handle focus between tree and buttons
	flex.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyTab {
			if app.GetFocus() == fb.tree {
				app.SetFocus(btnBar)
			} else {
				app.SetFocus(fb.tree)
			}
			return nil
		}
		if event.Key() == tcell.KeyEscape {
			pages.RemovePage("filePickerModal")
			if triggerPrimitive != nil {
				app.SetFocus(triggerPrimitive)
			}
			return nil
		}
		return event
	})

	modal := createSizedModal(flex, modalSizeLarge, colors.Background)
	pages.AddPage("filePickerModal", modal, true, true)
	app.SetFocus(fb.tree)
}

// createDeleteAllMultipartFieldsConfirm creates a confirmation dialog for deleting all multipart fields
func createDeleteAllMultipartFieldsConfirm(app *tview.Application, pages *tview.Pages, colors *ColorManager, deleteCallback func()) *tview.Form {
	form := tview.NewForm()
	form.SetBackgroundColor(colors.Background)
	form.SetBorderColor(colors.BorderFocus)
	form.SetTitleColor(colors.Title)
	form.SetLabelColor(colors.Foreground)
	form.SetButtonBackgroundColor(colors.Background)
	form.SetButtonTextColor(colors.Foreground)

	form.AddTextView("", "Are you sure you want to delete all multipart fields?", 0, 1, false, false)

	form.AddButton("Delete", func() {
		deleteCallback()
		pages.RemovePage("deleteAllMultipartFields")
	})

	cancelFunc := func() {
		pages.RemovePage("deleteAllMultipartFields")
	}

	form.AddButton("Cancel", cancelFunc)

	form.SetCancelFunc(cancelFunc)

	form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			cancelFunc()
			return nil
		}
		return event
	})

	form.SetBorder(true).SetTitle(" Delete All Multipart Fields ")
	return form
}

// openSaveFileModal opens a modal for saving a file with directory browser and filename input
func openSaveFileModal(app *tview.Application, pages *tview.Pages, colors *ColorManager, suggestedPath string, onSave func(string), onCancel func()) {
	dir := filepath.Dir(suggestedPath)
	filename := filepath.Base(suggestedPath)

	fb, err := createFileBrowser(dir, colors, nil)
	if err != nil {
		showErrorModal(pages, fmt.Sprintf("Failed to open file browser: %v", err), colors)
		return
	}

	filenameInput := tview.NewInputField()
	filenameInput.SetLabel("Filename: ")
	filenameInput.SetText(filename)
	filenameInput.SetBackgroundColor(colors.InputBackground)
	filenameInput.SetLabelColor(colors.Foreground)
	filenameInput.SetBorder(true)
	filenameInput.SetBorderColor(colors.BorderFocus)

	// cancelBtn := tview.NewButton("Cancel")
	// cancelBtn.SetBackgroundColor(colors.ButtonBackground)
	// cancelBtn.SetLabelColor(colors.Foreground)
	// cancelBtn.SetSelectedFunc(func() {
	// 	pages.RemovePage("saveResponseModal")
	// 	if onCancel != nil {
	// 		onCancel()
	// 	}
	// })

	btnBar := tview.NewFlex().SetDirection(tview.FlexColumn)
	btnBar.SetBackgroundColor(colors.Background)
	spacer := tview.NewBox().SetBackgroundColor(colors.Background)
	btnBar.AddItem(spacer, 1, 0, false)
	// btnBar.AddItem(cancelBtn, 8, 0, true)
	// btnBar.AddItem(spacer, 1, 0, false)

	flex := tview.NewFlex().SetDirection(tview.FlexRow)
	flex.AddItem(fb.tree, 0, 1, true)
	// flex.AddItem(filenameInput, 3, 0, true)
	// flex.AddItem(btnBar, 3, 0, false)

	fb.onEnter = func() {
		newFilename := strings.TrimSpace(filenameInput.GetText())
		if newFilename == "" {
			showErrorModal(pages, "Filename cannot be empty", colors)
			return
		}
		savePath := filepath.Join(fb.GetCurrentPath(), newFilename)
		pages.RemovePage("saveResponseModal")
		if onSave != nil {
			onSave(savePath)
		}
	}

	flex.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			pages.RemovePage("saveResponseModal")
			if onCancel != nil {
				onCancel()
			}
			return nil
		}
		return event
	})

	modal := createSizedModal(flex, modalSizeLarge, colors.Background)
	pages.AddPage("saveResponseModal", modal, true, true)
	app.SetFocus(fb.tree)
}

func createCollectionSearchPanel(colors *ColorManager) (*tview.Flex, *tview.InputField, *tview.List) {
	container := tview.NewFlex().SetDirection(tview.FlexRow)
	container.SetBackgroundColor(colors.Background)
	container.SetBorder(true)
	container.SetBorderColor(colors.BorderFocus)

	input := createSearchField("/ ", "Search requests...", colors)
	input.SetBorder(false)
	input.SetBorderPadding(0, 0, 1, 1)

	results := tview.NewList()
	results.SetBackgroundColor(colors.Background)
	results.SetBorder(false)
	results.SetMainTextColor(colors.Foreground)
	results.SetSecondaryTextColor(colors.Foreground)
	results.SetSelectedBackgroundColor(colors.Selection)
	results.SetSelectedTextColor(colors.Foreground)

	container.AddItem(input, 1, 0, false)
	container.AddItem(results, 0, 1, false)

	return container, input, results
}
