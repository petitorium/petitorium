package cmd

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dustin/go-humanize"
	"github.com/rivo/tview"

	"github.com/petitorium/petitorium/plugins"
	"github.com/petitorium/petitorium/workspace"
)

// PanelIndices defines the indices for main UI panels
type PanelIndices struct {
	Workspace   int
	Environment int
	Cookies     int
	Collections int
	URLBar      int
	Request     int
	Response    int
	Git         int
}

type Workspace struct {
	WorkspaceSelector int
	WorkspaceMenu     int
}

type Environment struct {
	EnvironmentSelector int
	EnvironmentMenu     int
}

type Collections struct {
	TreeView int
}

type Cookies struct {
	ConfigButton int
}

type Git struct {
	ConfigButton int
}

type URLBar struct {
	MethodDropdown int
	URLInput       int
	SendButton     int
	CurlButton     int
}

type BodyTab struct {
	ContentTypeSelector int
	BodyEditor          int
	MultipartFields     int
	NoBody              int
}

type Request struct {
	BodyTab    BodyTab
	AuthTab    int
	QueryTab   int
	HeadersTab int
}

type Response struct {
	PreviewTab  int
	HeadersTab  int
	CookiesTab  int
	TimelineTab int
}

type NavIndices struct {
	Workspace   Workspace
	Environment Environment
	Cookies     Cookies
	Git         Git
	Collections Collections
	URLBar      URLBar
	Request     Request
	Response    Response
}

// UIOrchestrator holds all UI components and state
type UIOrchestrator struct {
	App                        *tview.Application
	WorkspaceData              *workspace.Workspace
	DataManager                *DataManager
	EnvironmentsData           *[]workspace.Environment
	Colors                     *ColorManager
	PluginManager              *plugins.PluginManager
	RootNode                   *tview.TreeNode
	MethodURLBar               *tview.Flex
	MethodDropdown             *tview.DropDown
	ContentTypeDropdown        *tview.DropDown
	URLInput                   *URLVariableInput
	SendButton                 *CustomButton
	CurlButton                 *CustomButton
	BodyViewPanel              *tview.TextView
	BodyEditPanel              *tview.TextArea
	BodyContainer              *tview.Flex
	AuthTab                    *tview.TextView
	QueryTab                   *tview.Flex
	HeadersTab                 *tview.Flex
	CookiesPanel               *tview.Flex
	CookiesConfigButton        *CustomButton
	CookiesSummary             *tview.TextView
	GitPanel                   *tview.Flex
	GitConfigButton            *CustomButton
	GitSummary                 *tview.TextView
	MultipartFieldsTab         *tview.Flex
	MultipartAddButton         *CustomButton
	MultipartDeleteAllButton   *CustomButton
	AddHeaderButton            *CustomButton
	DeleteAllHeadersButton     *CustomButton
	AddQueryParamButton        *CustomButton
	DeleteAllQueryParamsButton *CustomButton
	Response                   *tview.Flex
	Footer                     *tview.Flex
	FooterLeft                 *tview.TextView
	FooterRight                *tview.TextView
	CollectionsTreeView        *tview.TreeView
	TreeSelectionHandler       func(*tview.TreeNode)
	TreeHighlightHandler       func(*tview.TreeNode)
	ResponsePages              *tview.Pages
	ResponseTabHeader          *tview.Flex
	ResponseInfoBar            *tview.Flex
	ResponseTimeText           *tview.TextView
	ResponseHistoryDropdown    *tview.DropDown
	ResponsePreviewPanel       *tview.TextView
	ResponseHeadersPanel       tview.Primitive
	ResponseCookiesPanel       *tview.Table
	ResponseTimelinePanel      *tview.Table
	EnvironmentPanel           *tview.Flex
	EnvDropdown                *tview.DropDown
	EnvConfigButton            *CustomButton
	WorkspacePanel             *tview.Flex
	WorkspaceSelector          *tview.DropDown
	WorkspaceNames             []string
	WorkspaceConfigButton      *CustomButton
	Pages                      *tview.Pages
	Grid                       *tview.Grid
	KeyManager                 *KeyBindingManager
	LastResponse               *HTTPResponse
	LastResponseTime           *time.Time
	// CurrentHistoryIndex is the index into CurrentRequest.ResponseHistory of
	// the response currently rendered in the response panel (defaults to the
	// newest entry). It drives the response-history dropdown selection.
	CurrentHistoryIndex int
	// lastHistoryLabelRefresh throttles the realtime relabeling of the history
	// dropdown to once per second.
	lastHistoryLabelRefresh time.Time

	// State variables
	CurrentSelectedNode *tview.TreeNode
	CurrentRequest      *workspace.Request
	// CurrentRequestID is the stable ID of CurrentRequest. It survives slice
	// shifts that invalidate the CurrentRequest pointer, allowing
	// refreshCurrentRequest to re-resolve the live request by ID.
	CurrentRequestID                    string
	Navigating                          bool
	ProgrammaticallyUpdatingMethod      bool
	ProgrammaticallyUpdatingURL         bool
	ProgrammaticallyUpdatingContentType bool
	ProgrammaticallyUpdatingEnv         bool
	ProgrammaticallyUpdatingWorkspace   bool
	RequestInProgress                   bool
	TabPages                            *tview.Pages
	TabHeader                           *tview.Flex
	CurrentTabIndex                     int
	dropdownAdded                       bool
	CurrentResponseTabIndex             int
	PanelIndices                        PanelIndices
	NavIndices                          NavIndices
	NavCurrentContainer                 int
	NavCurrentChild                     int
	NavCurrentSubchild                  int
	NavCurrentMultipartElement          int // For navigation within multipart fields (0: Add Field, 1: Delete All, 2+: field rows)
	NavCurrentFieldRowElement           int // For navigation within a field row (0: Name, 1: Type, 2: Value, 3: Browse, 4: Checkbox, 5: X)
	NavCurrentHeaderRowElement          int // For navigation within headers (0: Add Header, 1: Delete All, 2+: header rows)
	NavCurrentHeaderElement             int // For navigation within a header row (0: Key input, 1: Value input, 2: Delete button)
	NavCurrentQueryParamRowElement      int // For navigation within query params (0: Add Param, 1: Delete All, 2+: param rows)
	NavCurrentQueryParamElement         int // For navigation within a query param row (0: Key input, 1: Value input, 2: Delete button)

	// Modal state (nil when no modal is open)
	EnvModalEditor               *tview.TextArea
	EnvModalViewPanel            *tview.TextView
	EnvModalContainer            *tview.Flex
	EnvModalEditMode             bool
	EnvModalCurrentContent       string
	SyncEnvModalContent          func(content string)
	SwitchEnvModalMode           func()
	NavCurrentCookieRowElement   int // For navigation within cookies (0: Add Cookie, 1: Delete All, 2+: cookie rows)
	NavCurrentCookieElement      int // For navigation within a cookie row (0: Domain, 1: Name, 2: Value, 3: Path, 4: Secure, 5: HttpOnly, 6: Checkbox, 7: Delete button)
	NavPreviousContainer         int
	NavRequestInTabHeaders       bool // True when in Request panel tab headers
	NavResponseInTabHeaders      bool // True when in Response panel tab headers
	RequestDataTabs              *tview.Flex
	MainCycle                    *MainCycle
	HeadersCycle                 *HeadersCycle
	QueryParamsCycle             *QueryParamsCycle
	URLBarCycle                  *URLBarCycle
	EnvironmentsCycle            *EnvironmentsCycle
	WorkspaceCycle               *WorkspaceCycle
	LastSelectedRequestNode      *tview.TreeNode
	BodyEditMode                 bool
	CurrentBodyContent           string
	LastJSONBodyContent          string // Store last JSON body when switching to No Body
	JSONBodyContent              string // Store JSON body when switching away from JSON
	LastXMLBodyContent           string // Store last XML body when switching to No Body
	XMLBodyContent               string // Store XML body when switching away from XML
	LastRawBodyContent           string // Store last raw body when switching to No Body
	RawBodyContent               string // Store raw body when switching away from Raw
	MultipartBodyContent         string // Store multipart fields when switching away from Multipart
	RequestPanel                 *tview.Flex
	RightSide                    *tview.Flex
	LeftSide                     *tview.Flex
	CurrentFocus                 int
	SetPanelFocus                func(int, bool)
	SetActiveBorder              func(element tview.Primitive)
	SetInactiveBorder            func(element tview.Primitive)
	SyncBodyContent              func(content string)
	SwitchBodyMode               func()
	SwitchWorkspace              func(string)
	RefreshMultipartFieldsUI     func()
	UpdateFooter                 func()
	RefreshCookiesSummary        func()
	CopyResponse                 func()
	SaveResponse                 func()
	Suspend                      func(func()) bool
	WorkspaceSelectorIndex       int
	WorkspaceConfigButtonIndex   int
	EnvironmentSelectorIndex     int
	EnvironmentConfigButtonIndex int
	URLBarSelectorIndex          int
	URLBarInputIndex             int
	URLBarSendButtonIndex        int
	URLBarCurlButtonIndex        int
	RPBodyTabIndex               int
	RPQueryTabIndex              int
	RPHeadersTabIndex            int
	EnterModal                   func()
	ExitModal                    func()
}

// clearSelectionState resets all cached selection pointers and nodes.
//
// It MUST be called after any structural mutation (move/delete/rename) that
// rebuilds the collections tree. The cached *Request points into a Requests
// backing array that gets shifted by append(s[:i], s[i+1:]...) removals, and
// the cached *tview.TreeNode values become detached once rootNode.ClearChildren
// runs. Leaving them stale causes subsequent handleTreeSelection / saveCurrentRequest
// calls to read or write the wrong request (data loss / duplication).
func (ui *UIOrchestrator) clearSelectionState() {
	ui.CurrentRequest = nil
	ui.CurrentRequestID = ""
	ui.CurrentSelectedNode = nil
	ui.LastSelectedRequestNode = nil
	if ui.WorkspaceData != nil {
		ui.WorkspaceData.SelectedRequest = nil
	}
}

// refreshCurrentRequest re-resolves ui.CurrentRequest from its stable ID. This
// must be called after any structural mutation (move/delete) that may have
// shifted the Requests backing array, since the cached *Request pointer would
// otherwise dangle. If the ID is empty or no longer present, CurrentRequest is
// set to nil.
func (ui *UIOrchestrator) refreshCurrentRequest() {
	if ui.CurrentRequestID == "" {
		ui.CurrentRequest = nil
		return
	}
	ui.CurrentRequest = ui.DataManager.GetRequestByID(ui.CurrentRequestID)
}

// historyState builds the response-history dropdown state for the currently
// selected request. It returns nil when there are fewer than two stored
// responses (nothing to switch between).
func (ui *UIOrchestrator) historyState() *responseHistoryState {
	if ui.CurrentRequest == nil {
		return nil
	}
	history := ui.CurrentRequest.ResponseHistory
	if len(history) < 2 {
		return nil
	}
	return buildResponseHistoryState(history, ui.CurrentHistoryIndex, func(historyIndex int) {
		ui.displayHistoryResponse(historyIndex)
	})
}

// displayHistoryResponse renders the stored response at the given index into
// ResponseHistory, updating CurrentHistoryIndex accordingly.
func (ui *UIOrchestrator) displayHistoryResponse(historyIndex int) {
	if ui.CurrentRequest == nil || historyIndex < 0 || historyIndex >= len(ui.CurrentRequest.ResponseHistory) {
		return
	}
	// No-op when the requested response is already the one being displayed. This
	// also guards against redundant selected-callback firings during re-render.
	if historyIndex == ui.CurrentHistoryIndex {
		return
	}
	ui.CurrentHistoryIndex = historyIndex
	wr := ui.CurrentRequest.ResponseHistory[historyIndex]
	cmdResp := workspaceResponseToCmd(wr)
	ui.LastResponse = cmdResp
	ui.LastResponseTime = &wr.Timestamp
	updateResponseTabs(cmdResp, &wr.Timestamp, ui.historyState(), ui.Response, ui.ResponseTabHeader, &ui.ResponseInfoBar, &ui.ResponseTimeText, &ui.ResponseHistoryDropdown, &ui.LastResponseTime, ui.ResponsePreviewPanel, ui.ResponseHeadersPanel, ui.ResponseCookiesPanel, ui.ResponseTimelinePanel, ui.Colors, ui.CopyResponse, ui.SaveResponse)
}

// refreshHistoryDropdownLabels rebuilds the dropdown's option labels so the
// "…ago" captions stay current in realtime, preserving the selected option.
// It is a no-op when no dropdown (or fewer than two responses) is present, and
// when the list is currently open (to avoid disturbing the user's selection).
func (ui *UIOrchestrator) refreshHistoryDropdownLabels() {
	if ui.ResponseHistoryDropdown == nil || ui.CurrentRequest == nil {
		return
	}
	history := ui.CurrentRequest.ResponseHistory
	if len(history) < 2 {
		return
	}
	// Throttle relabeling to once per second so the counter matches the "…ago"
	// granularity without churning the dropdown every tick.
	if time.Since(ui.lastHistoryLabelRefresh) < time.Second {
		return
	}
	ui.lastHistoryLabelRefresh = time.Now()
	// Preserve the currently selected label position while relabeling.
	current, _ := ui.ResponseHistoryDropdown.GetCurrentOption()
	state := buildResponseHistoryState(history, ui.CurrentHistoryIndex, func(historyIndex int) {
		ui.displayHistoryResponse(historyIndex)
	})
	if state == nil {
		return
	}
	if current < 0 || current >= len(state.labels) {
		current = len(state.labels) - 1
	}
	ui.ResponseHistoryDropdown.SetOptions(state.labels, nil)
	ui.ResponseHistoryDropdown.SetSelectedFunc(func(_ string, index int) {
		if index >= 0 && index < len(state.indexes) {
			state.onSelect(state.indexes[index])
		}
	})
	ui.ResponseHistoryDropdown.SetCurrentOption(current)
}

// clearResponseHistoryRendering resets the response panel to the empty state,
// dismissing any history dropdown.
func (ui *UIOrchestrator) clearResponseHistoryRendering() {
	ui.CurrentHistoryIndex = 0
	ui.LastResponse = nil
	ui.LastResponseTime = nil
	updateResponseTabs(nil, nil, nil, ui.Response, ui.ResponseTabHeader, &ui.ResponseInfoBar, &ui.ResponseTimeText, &ui.ResponseHistoryDropdown, &ui.LastResponseTime, ui.ResponsePreviewPanel, ui.ResponseHeadersPanel, ui.ResponseCookiesPanel, ui.ResponseTimelinePanel, ui.Colors, ui.CopyResponse, ui.SaveResponse)
}

// syncCurrentBodyFromUI copies the body currently shown in the editor (edit
// mode) or the cached view content (view mode) into CurrentRequest.Body and
// CurrentBodyContent.
func (ui *UIOrchestrator) syncCurrentBodyFromUI() {
	if ui.CurrentRequest == nil {
		return
	}
	if ui.BodyEditMode {
		ui.CurrentRequest.Body = ui.BodyEditPanel.GetText()
	} else {
		ui.CurrentRequest.Body = ui.CurrentBodyContent
	}
	ui.CurrentBodyContent = ui.CurrentRequest.Body
}

// savedTextBody returns the cached body for a free-form content type.
func (ui *UIOrchestrator) savedTextBody(ct string) string {
	switch ct {
	case ContentTypeJSON:
		return ui.JSONBodyContent
	case ContentTypeXML:
		return ui.XMLBodyContent
	case ContentTypeRaw:
		return ui.RawBodyContent
	default:
		return ""
	}
}

// setSavedTextBody stores the cached body for a free-form content type.
func (ui *UIOrchestrator) setSavedTextBody(ct, value string) {
	switch ct {
	case ContentTypeJSON:
		ui.JSONBodyContent = value
	case ContentTypeXML:
		ui.XMLBodyContent = value
	case ContentTypeRaw:
		ui.RawBodyContent = value
	}
}

// lastTextBody returns the last body shown before switching to No Body.
func (ui *UIOrchestrator) lastTextBody(ct string) string {
	switch ct {
	case ContentTypeJSON:
		return ui.LastJSONBodyContent
	case ContentTypeXML:
		return ui.LastXMLBodyContent
	case ContentTypeRaw:
		return ui.LastRawBodyContent
	default:
		return ""
	}
}

// setLastTextBody stores the last body shown before switching to No Body.
func (ui *UIOrchestrator) setLastTextBody(ct, value string) {
	switch ct {
	case ContentTypeJSON:
		ui.LastJSONBodyContent = value
	case ContentTypeXML:
		ui.LastXMLBodyContent = value
	case ContentTypeRaw:
		ui.LastRawBodyContent = value
	}
}

// cacheTextBodyForRequest caches the given body for a free-form content type
// in both the "saved" and "last" slots when a request is loaded.
func (ui *UIOrchestrator) cacheTextBodyForRequest(ct, body string) {
	if !isTextBodyContentType(ct) {
		return
	}
	ui.setSavedTextBody(ct, body)
	ui.setLastTextBody(ct, body)
}

// switchBodyContent switches the body container content based on content type
func (ui *UIOrchestrator) switchBodyContent(newContentType, oldContentType string) {
	if ui.CurrentRequest != nil {
		switch {
		case oldContentType == newContentType:
			// Initial load or no change - initialize saved content.
			ui.CurrentBodyContent = ui.CurrentRequest.Body
			if isTextBodyContentType(newContentType) {
				ui.setSavedTextBody(newContentType, ui.CurrentBodyContent)
			} else if newContentType == ContentTypeMultipart {
				ui.MultipartBodyContent = ui.CurrentBodyContent
			}

		case isTextBodyContentType(oldContentType) && newContentType == ContentTypeMultipart:
			// Text (JSON/XML/Raw) -> Multipart: save the text body, restore multipart fields.
			ui.syncCurrentBodyFromUI()
			ui.setSavedTextBody(oldContentType, ui.CurrentBodyContent)
			if ui.MultipartBodyContent != "" {
				ui.CurrentBodyContent = ui.MultipartBodyContent
				ui.CurrentRequest.Body = ui.MultipartBodyContent
			}

		case oldContentType == ContentTypeMultipart && isTextBodyContentType(newContentType):
			// Multipart -> Text: save multipart fields, restore saved text body.
			multipartBody := collectMultipartFieldsFromUI()
			ui.CurrentRequest.Body = multipartBody
			ui.CurrentBodyContent = multipartBody
			ui.MultipartBodyContent = multipartBody
			if saved := ui.savedTextBody(newContentType); saved != "" {
				ui.CurrentBodyContent = saved
				ui.CurrentRequest.Body = saved
			}

		case isTextBodyContentType(oldContentType) && isTextBodyContentType(newContentType):
			// Text -> Text (e.g. JSON -> XML): save the current body and
			// restore the target content type's cached body if available.
			ui.syncCurrentBodyFromUI()
			ui.setSavedTextBody(oldContentType, ui.CurrentBodyContent)
			if saved := ui.savedTextBody(newContentType); saved != "" {
				ui.CurrentBodyContent = saved
				ui.CurrentRequest.Body = saved
			}

		case oldContentType == ContentTypeNoBody && isTextBodyContentType(newContentType):
			// No Body -> Text: restore the last body shown for that content type.
			ui.CurrentBodyContent = ui.lastTextBody(newContentType)
			ui.CurrentRequest.Body = ui.CurrentBodyContent

		case isTextBodyContentType(oldContentType) && newContentType == ContentTypeNoBody:
			// Text -> No Body: save the current body and remember it for restore.
			ui.syncCurrentBodyFromUI()
			ui.setSavedTextBody(oldContentType, ui.CurrentBodyContent)
			ui.setLastTextBody(oldContentType, ui.CurrentBodyContent)

		case oldContentType == ContentTypeMultipart && newContentType != ContentTypeMultipart:
			// Multipart -> other: collect fields into body text.
			multipartBody := collectMultipartFieldsFromUI()
			ui.CurrentRequest.Body = multipartBody
			ui.CurrentBodyContent = multipartBody
			ui.MultipartBodyContent = multipartBody
		}
	}

	// Exit edit mode if switching to No Body or Multipart
	if newContentType == ContentTypeNoBody || newContentType == ContentTypeMultipart {
		ui.BodyEditMode = false
	}

	ui.BodyContainer.Clear()

	switch {
	case isTextBodyContentType(newContentType):
		// Use the standard body view/edit panels
		ui.BodyContainer.SetTitle("")
		if ui.BodyEditMode {
			ui.BodyContainer.AddItem(ui.BodyEditPanel, 0, 1, false)
			ui.BodyEditPanel.SetText(ui.CurrentBodyContent, false)
		} else {
			ui.BodyContainer.AddItem(ui.BodyViewPanel, 0, 1, false)
			ui.SyncBodyContent(ui.CurrentBodyContent)
		}
	case newContentType == ContentTypeNoBody:
		// Show empty state for no body
		ui.BodyContainer.SetTitle("")
		ui.BodyContainer.AddItem(ui.BodyViewPanel, 0, 1, false)
		ui.BodyViewPanel.SetText("(No body for this request)")
		ui.BodyViewPanel.SetTextAlign(tview.AlignCenter)
	case newContentType == ContentTypeMultipart:
		// Use the multipart fields UI
		ui.BodyContainer.SetTitle(" Multipart Fields ")
		ui.BodyContainer.AddItem(ui.MultipartFieldsTab, 0, 1, false)
	}
}

// SetupUI initializes all UI components and layout
func SetupUI(workspaceData *workspace.Workspace, dataManager *DataManager, environmentsData *[]workspace.Environment) (*UIOrchestrator, error) {
	// Initialize centralized color management with theme manager
	tm := GetThemeManager()
	colors := tm.GetColorManager()

	app := tview.NewApplication().EnableMouse(true)
	globalAppPtr = app

	// Create all UI components
	ui := setupUIComponents(colors, app)

	workspacePanel := ui.WorkspacePanel
	workspaceSelector := ui.WorkspaceSelector
	workspaceConfigButton := ui.WorkspaceConfigButton
	rootNode := ui.RootNode
	methodURLBar := ui.MethodURLBar
	methodDropdown := ui.MethodDropdown
	urlInput := ui.URLInput
	sendButton := ui.SendButton
	curlButton := ui.CurlButton
	bodyViewPanel := ui.BodyViewPanel
	bodyEditPanel := ui.BodyEditPanel
	responsePanel := ui.Response
	footer := ui.Footer
	footerLeft := ui.FooterLeft
	footerRight := ui.FooterRight
	collectionsTreeView := ui.CollectionsTreeView
	responsePages := ui.ResponsePages
	responseTabHeader := ui.ResponseTabHeader
	responseInfoBar := ui.ResponseInfoBar
	responseTimeText := ui.ResponseTimeText
	responsePreviewPanel := ui.ResponsePreviewPanel
	responseHeadersPanel := ui.ResponseHeadersPanel
	responseCookiesPanel := ui.ResponseCookiesPanel
	responseTimelinePanel := ui.ResponseTimelinePanel
	environmentPanel := ui.EnvironmentPanel
	envDropdown := ui.EnvDropdown
	envConfigButton := ui.EnvConfigButton

	// Update environment dropdown with loaded environments
	updateEnvironmentDropdown(envDropdown, *environmentsData)

	// Set initial environment selection based on workspace
	selectedEnv := workspaceData.SelectedEnvironment
	if selectedEnv == "" {
		// Default to first environment or "Base" if no environments exist
		if len(*environmentsData) > 0 {
			envDropdown.SetCurrentOption(0)
		} else {
			envDropdown.SetCurrentOption(0) // "Base Environment"
		}
	} else {
		// Find the environment by name
		found := false
		for i, env := range *environmentsData {
			if env.Name == selectedEnv {
				envDropdown.SetCurrentOption(i + 1) // +1 because 0 is "Base Environment"
				found = true
				break
			}
		}
		if !found {
			// Selected environment not found, default to first option
			envDropdown.SetCurrentOption(0)
		}
	}

	// Initialize workspace selector
	workspaceNames, err := workspace.ListWorkspaces()
	if err != nil {
		// If there's an error, just use default
		workspaceNames = []string{"Default"}
	}
	workspaceSelector.SetOptions(workspaceNames, nil)

	// Set current workspace
	manager, err := workspace.LoadWorkspaceManager()
	if err == nil && manager.CurrentWorkspace != "" {
		for i, name := range workspaceNames {
			if name == manager.CurrentWorkspace {
				workspaceSelector.SetCurrentOption(i)
				break
			}
		}
	} else {
		workspaceSelector.SetCurrentOption(0)
	}

	// Set initial workspace name in right footer
	// currentWorkspaceIndex, _ := workspaceSelector.GetCurrentOption()
	// if currentWorkspaceIndex >= 0 && currentWorkspaceIndex < len(workspaceNames) {
	// 	footerRight.SetText(fmt.Sprintf("the Workspace: %s", workspaceNames[currentWorkspaceIndex]))
	// }

	// Variable declarations
	var currentSelectedNode *tview.TreeNode
	var currentRequest *workspace.Request
	var programmaticallyUpdatingMethod bool // Track programmatic updates
	var programmaticallyUpdatingURL bool    // Track programmatic URL updates
	var tabPages *tview.Pages
	var tabHeader *tview.Flex

	// Track current tab index (0=body, 1=auth, 2=query, 3=headers)
	currentTabIndex := 0

	// Panel indices
	panelIndices := PanelIndices{
		Workspace:   containerWorkspace,
		Environment: containerEnvironment,
		Cookies:     containerCookies,
		Collections: containerCollections,
		Git:         containerGit,
		URLBar:      containerURLBar,
		Request:     containerRequest,
		Response:    containerResponse,
	}

	workspace := Workspace{
		WorkspaceSelector: 0,
		WorkspaceMenu:     1,
	}

	environment := Environment{
		EnvironmentSelector: 0,
		EnvironmentMenu:     1,
	}

	collections := Collections{
		TreeView: 0,
	}

	cookies := Cookies{
		ConfigButton: 0,
	}

	git := Git{
		ConfigButton: 0,
	}

	urlBar := URLBar{
		MethodDropdown: 0,
		URLInput:       1,
		SendButton:     2,
		CurlButton:     3,
	}

	bodyTab := BodyTab{
		ContentTypeSelector: 0,
		BodyEditor:          1,
		MultipartFields:     2,
		NoBody:              3,
	}

	request := Request{
		BodyTab:    bodyTab,
		AuthTab:    1,
		QueryTab:   2,
		HeadersTab: 3,
	}

	response := Response{
		PreviewTab:  0,
		HeadersTab:  1,
		CookiesTab:  2,
		TimelineTab: 3,
	}

	experimental := NavIndices{
		Workspace:   workspace,
		Environment: environment,
		Cookies:     cookies,
		Git:         git,
		Collections: collections,
		URLBar:      urlBar,
		Request:     request,
		Response:    response,
	}

	workspaceSelectorIndex := 0
	workspaceConfigButtonIndex := 1

	environmentSelectorIndex := 0
	environmentConfigButtonIndex := 1

	urlBarSelectorIndex := 0
	urlBarInputIndex := 1
	urlBarSendButtonIndex := 2
	urlBarCurlButtonIndex := 3

	RPBodyTabIndex := 0
	RPQueryTabIndex := 1
	RPHeadersTabIndex := 2

	// Additional UI variables
	var requestDataTabs *tview.Flex
	var bodyContainer *tview.Flex

	urlBarCycle = &URLBarCycle{
		elements: []tview.Primitive{methodDropdown, urlInput, sendButton, curlButton},
		current:  0,
		parent:   nil, // Will be set later
	}

	// Create pages for modals (created before the left sidebar so the cookies
	// panel can attach delete-confirmation modals to it).
	pages := tview.NewPages()

	// Create the standalone cookies panel between environment and collections.
	cookiesPanel, cookiesConfigButton, cookiesSummary := createCookiesPanel(colors)

	// Create the standalone git sync panel.
	gitPanel, gitConfigButton, gitSummary := createGitPanel(colors)

	// Create left side layout
	leftSide := tview.NewFlex().SetDirection(tview.FlexRow)
	leftSide.AddItem(workspacePanel, 3, 1, false)
	leftSide.AddItem(environmentPanel, 3, 1, false)
	leftSide.AddItem(cookiesPanel, 3, 1, false)
	leftSide.AddItem(collectionsTreeView, 0, 1, false)
	leftSide.AddItem(gitPanel, 3, 1, false)

	headersCycle = &HeadersCycle{
		inputs:   []tview.Primitive{},
		current:  0,
		parent:   mainCycle,
		children: nil,
	}

	queryParamsCycle = &QueryParamsCycle{
		inputs:   []tview.Primitive{},
		current:  0,
		parent:   mainCycle,
		children: nil,
	}

	multipartFieldsCycle = &MultipartFieldsCycle{
		inputs:   []tview.Primitive{},
		current:  0,
		parent:   mainCycle,
		children: nil,
	}

	environmentsCycle = &EnvironmentsCycle{
		inputs: []tview.Primitive{
			envDropdown,
			envConfigButton,
		},
		current:  0,
		parent:   mainCycle,
		children: nil,
	}

	workspaceCycle = &WorkspaceCycle{
		inputs: []tview.Primitive{
			workspaceSelector,
			workspaceConfigButton,
		},
		current:  0,
		parent:   mainCycle,
		children: nil,
	}

	urlBarCycle.parent = mainCycle

	// Create main grid layout
	grid := tview.NewGrid().
		SetColumns(30, 0).
		SetBorders(false)

	grid.SetRows(0, 3)
	grid.AddItem(leftSide, 0, 0, 1, 1, 0, 0, false)
	grid.AddItem(footer, 1, 0, 1, 2, 0, 0, false)

	// Initial focus is on requestPanel (panels[1])
	currentFocus := panelIndices.Collections

	// Helper function to sync body content between view and edit panels
	syncBodyContent := func(content string) {
		// This will be implemented in event handlers
	}

	// Helper function to switch between view and edit modes
	switchBodyMode := func() {
		// This will be implemented in event handlers
	}

	// Add the main page now that the grid is fully built.
	pages.AddPage("main", grid, true, true)

	// Create the tabbed interface for request data (Body, Auth, Query, Headers)
	// We'll define tabIndexSetter and saveCallbackProxy after uiOrchestrator is created.
	var tabIndexSetter func(int)
	var saveCallbackProxy func()

	requestDataTabs, tabPages, bodyContainer, tabHeader, _, authTab, queryTab, headersTab, contentTypeDropdown, multipartFieldsTab, refreshMultipartFieldsUI :=
		createRequestDataTabs(bodyViewPanel,
			bodyEditPanel,
			colors,
			func() {
				if saveCallbackProxy != nil {
					saveCallbackProxy()
				}
			},
			func(p tview.Primitive) { app.SetFocus(p) },
			func(tabIndex int) {
				// Call tabIndexSetter if it's been defined
				if tabIndexSetter != nil {
					tabIndexSetter(tabIndex)
				}
			},
			nil,       // panelFocusSetter will be set later
			func() {}, // footerUpdater - will be replaced later
			app,
			pages,
			currentRequest,
		)

	// Track if content type dropdown is added (now in uiOrchestrator.dropdownAdded)

	// Create main panels
	mainPanels := []tview.Primitive{workspacePanel, environmentPanel, cookiesPanel, collectionsTreeView, gitPanel, methodURLBar, requestDataTabs, responsePanel}

	mainCycle = &MainCycle{
		panels:  mainPanels,
		current: containerCollections,
	}

	// Custom focus handler that knows about special containers
	setPanelFocus := func(panelIndex int, focused bool) {
		setFocusStyle(mainPanels[panelIndex], focused, colors.Border, colors.BorderFocus)
	}

	setActiveBorder := func(element tview.Primitive) {
		setFocusStyle(element, true, colors.Border, colors.BorderFocus)
	}

	setInactiveBorder := func(element tview.Primitive) {
		setFocusStyle(element, false, colors.Border, colors.BorderFocus)
	}

	// Create unified Request panel containing method+URL+send and tabs
	requestPanel := setupRequestPanel(methodURLBar, requestDataTabs, colors)
	rightSide := setupRightSide(requestPanel, responsePanel)

	grid.AddItem(rightSide, 0, 1, 1, 1, 0, 0, false)

	uiOrchestrator := &UIOrchestrator{
		App:                            app,
		WorkspaceData:                  workspaceData,
		DataManager:                    dataManager,
		EnvironmentsData:               environmentsData,
		Colors:                         colors,
		RootNode:                       rootNode,
		MethodURLBar:                   methodURLBar,
		MethodDropdown:                 methodDropdown,
		ContentTypeDropdown:            contentTypeDropdown,
		URLInput:                       urlInput,
		SendButton:                     sendButton,
		CurlButton:                     curlButton,
		BodyViewPanel:                  bodyViewPanel,
		BodyEditPanel:                  bodyEditPanel,
		BodyContainer:                  bodyContainer,
		AuthTab:                        authTab,
		QueryTab:                       queryTab,
		HeadersTab:                     headersTab,
		CookiesPanel:                   cookiesPanel,
		CookiesConfigButton:            cookiesConfigButton,
		CookiesSummary:                 cookiesSummary,
		GitPanel:                       gitPanel,
		GitConfigButton:                gitConfigButton,
		GitSummary:                     gitSummary,
		MultipartFieldsTab:             multipartFieldsTab,
		Response:                       responsePanel,
		Footer:                         footer,
		FooterLeft:                     footerLeft,
		FooterRight:                    footerRight,
		CollectionsTreeView:            collectionsTreeView,
		ResponsePages:                  responsePages,
		ResponseTabHeader:              responseTabHeader,
		ResponseInfoBar:                responseInfoBar,
		ResponseTimeText:               responseTimeText,
		ResponsePreviewPanel:           responsePreviewPanel,
		ResponseHeadersPanel:           responseHeadersPanel,
		ResponseCookiesPanel:           responseCookiesPanel,
		ResponseTimelinePanel:          responseTimelinePanel,
		EnvironmentPanel:               environmentPanel,
		EnvDropdown:                    envDropdown,
		EnvConfigButton:                envConfigButton,
		WorkspacePanel:                 workspacePanel,
		WorkspaceSelector:              workspaceSelector,
		WorkspaceConfigButton:          workspaceConfigButton,
		Pages:                          pages,
		Grid:                           grid,
		CurrentSelectedNode:            currentSelectedNode,
		CurrentRequest:                 currentRequest,
		Navigating:                     false,
		ProgrammaticallyUpdatingMethod: programmaticallyUpdatingMethod,
		ProgrammaticallyUpdatingURL:    programmaticallyUpdatingURL,
		TabPages:                       tabPages,
		TabHeader:                      tabHeader,
		CurrentTabIndex:                currentTabIndex,
		CurrentResponseTabIndex:        0, // Start with preview tab
		PanelIndices:                   panelIndices,
		NavIndices:                     experimental,
		NavCurrentContainer:            3,
		NavCurrentChild:                0,
		NavCurrentSubchild:             0,
		NavCurrentMultipartElement:     0,
		NavCurrentFieldRowElement:      0,
		NavCurrentHeaderRowElement:     0,
		NavCurrentHeaderElement:        0,
		NavPreviousContainer:           3,
		NavRequestInTabHeaders:         true,  // Start in tab headers when in Request panel
		NavResponseInTabHeaders:        false, // Start in tab content when in Response panel
		RequestDataTabs:                requestDataTabs,
		MainCycle:                      mainCycle,
		HeadersCycle:                   headersCycle,
		URLBarCycle:                    urlBarCycle,
		EnvironmentsCycle:              environmentsCycle,
		WorkspaceCycle:                 workspaceCycle,
		LastSelectedRequestNode:        nil,
		TreeHighlightHandler:           nil,
		BodyEditMode:                   false,
		CurrentBodyContent:             "",
		LastJSONBodyContent:            "",
		JSONBodyContent:                "",
		LastXMLBodyContent:             "",
		XMLBodyContent:                 "",
		LastRawBodyContent:             "",
		RawBodyContent:                 "",
		MultipartBodyContent:           "",
		RequestPanel:                   requestPanel,
		RightSide:                      rightSide,
		LeftSide:                       leftSide,
		CurrentFocus:                   currentFocus,
		SetPanelFocus:                  setPanelFocus,
		SetActiveBorder:                setActiveBorder,
		SetInactiveBorder:              setInactiveBorder,
		EnterModal: func() {
			// Will be overridden below
		},
		SyncBodyContent:              syncBodyContent,
		SwitchBodyMode:               switchBodyMode,
		UpdateFooter:                 func() {}, // Will be set below
		KeyManager:                   NewKeyBindingManager(),
		LastResponse:                 nil,
		LastResponseTime:             nil,
		WorkspaceSelectorIndex:       workspaceSelectorIndex,
		WorkspaceConfigButtonIndex:   workspaceConfigButtonIndex,
		EnvironmentSelectorIndex:     environmentSelectorIndex,
		EnvironmentConfigButtonIndex: environmentConfigButtonIndex,
		URLBarSelectorIndex:          urlBarSelectorIndex,
		URLBarInputIndex:             urlBarInputIndex,
		URLBarSendButtonIndex:        urlBarSendButtonIndex,
		URLBarCurlButtonIndex:        urlBarCurlButtonIndex,
		RPBodyTabIndex:               RPBodyTabIndex,
		RPQueryTabIndex:              RPQueryTabIndex,
		RPHeadersTabIndex:            RPHeadersTabIndex,
		RefreshMultipartFieldsUI:     refreshMultipartFieldsUI,
		AddHeaderButton:              currentAddHeaderButton,
		DeleteAllHeadersButton:       currentDeleteAllHeadersButton,
		AddQueryParamButton:          currentAddQueryParamButton,
		DeleteAllQueryParamsButton:   currentDeleteAllQueryParamsButton,
		MultipartAddButton:           currentMultipartAddButton,
		MultipartDeleteAllButton:     currentMultipartDeleteAllButton,
		Suspend:                      app.Suspend,
	}

	// Define tabIndexSetter now that we have all the variables
	uiOrchestrator.EnterModal = func() {
		if uiOrchestrator.NavCurrentContainer < len(mainPanels) {
			setInactiveBorder(mainPanels[uiOrchestrator.NavCurrentContainer])
		}
	}
	uiOrchestrator.ExitModal = func() {
		if uiOrchestrator.NavCurrentContainer < len(mainPanels) {
			setActiveBorder(mainPanels[uiOrchestrator.NavCurrentContainer])
		}
	}

	tabIndexSetter = func(tabIndex int) {
		// Update content type dropdown visibility
		if tabIndex == 0 {
			if !uiOrchestrator.dropdownAdded {
				requestDataTabs.RemoveItem(tabPages)
				requestDataTabs.AddItem(contentTypeDropdown, 1, 0, false)
				requestDataTabs.AddItem(tabPages, 0, 1, false)
				uiOrchestrator.dropdownAdded = true
			}
		} else {
			if uiOrchestrator.dropdownAdded {
				requestDataTabs.RemoveItem(contentTypeDropdown)
				uiOrchestrator.dropdownAdded = false
			}
		}
		currentTabIndex = tabIndex
		uiOrchestrator.CurrentTabIndex = tabIndex
		updateTabHeader(RequestTabDisplayNames, tabHeader, currentTabIndex, colors)
		uiOrchestrator.UpdateFooter()

		if tabIndex >= 0 && tabIndex < len(RequestTabInternalNames) {
			tabPages.SwitchToPage(RequestTabInternalNames[tabIndex])
		}
	}

	// Define saveCallbackProxy to use the current request from uiOrchestrator
	saveCallbackProxy = func() {
		saveCurrentRequest(uiOrchestrator.CurrentRequest, workspaceData)
	}

	// Set up tree view expansion handling
	SetupTreeViewExpansionHandling(workspaceData, rootNode)

	// Set initial focus
	setPanelFocus(currentFocus, true)

	// Set initial border for navigation
	if uiOrchestrator.NavCurrentContainer < len(mainPanels) {
		uiOrchestrator.SetActiveBorder(mainPanels[uiOrchestrator.NavCurrentContainer])
		// Sync MainCycle.current with experimental container
		// Map experimental container (0-6) to MainCycle panel indices
		switch uiOrchestrator.NavCurrentContainer {
		case containerWorkspace:
			uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.Workspace
		case containerEnvironment:
			uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.Environment
		case containerCookies:
			uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.Cookies
		case containerCollections:
			uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.Collections
		case containerGit:
			uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.Git
		case containerURLBar:
			uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.URLBar
		case containerRequest:
			uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.Request
		case containerResponse:
			uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.Response
		}
		// Also update CurrentFocus for compatibility with old code
		uiOrchestrator.CurrentFocus = uiOrchestrator.MainCycle.current
		// Initial position is [3,0,0] - Collections panel, CollectionsTreeView
		uiOrchestrator.App.SetFocus(uiOrchestrator.CollectionsTreeView)
	}

	// Set initial footer right text
	uiOrchestrator.FooterRight.
		SetText(footerBrandText(uiOrchestrator.Colors) + " ").
		SetTextAlign(tview.AlignRight)

	// Function to update footer based on current focus
	updateFooterFunc := func() {
		colors := uiOrchestrator.Colors
		currentPage, _ := uiOrchestrator.Pages.GetFrontPage()
		if currentPage == "workspaceModal" {
			uiOrchestrator.FooterLeft.SetText(" " + formatFooterHints(colors, []footerHint{
				{"j/k", "Navigate"},
				{"Enter", "Select Workspace"},
				{"N", "New Workspace"},
				{"c", "Duplicate"},
				{"r", "Rename"},
				{"d", "Delete"},
				{"Esc/q", "Close"},
			})) // Workspace Config
			return
		}

		if currentPage == "envVariables" {
			uiOrchestrator.FooterLeft.SetText(" " + formatFooterHints(colors, []footerHint{
				{"j/k", "Navigate"},
				{"Enter", "Select"},
				{"N", "New Environment"},
				{"c", "Clone Environment"},
				{"r", "Rename Environment"},
				{"d", "Delete Environment"},
				{"Tab", "Switch Panel"},
				{"i", "Edit"},
				{"F4", "External Editor"},
				{"Esc/q", "Close"},
			})) // Environment Config
			return
		}

		if currentPage == "marketplace" {
			uiOrchestrator.FooterLeft.SetText(formatFooterHints(colors, []footerHint{
				{"Enter", "Install"},
				{"u", "Uninstall"},
				{"↑/↓/j/k", "Move"},
				{"Tab", "Next"},
				{"Shift+Tab", "Prev"},
				{"Esc/q", "Close"},
			}))
			return
		}

		if currentPage == "workspaceSearch" {
			uiOrchestrator.FooterLeft.SetText(formatFooterHints(colors, []footerHint{
				{"Enter", "Select / Move"},
				{"↑/↓/j/k", "Navigate"},
				{"Tab", "Search ↔ List"},
				{"Esc/q", "Close"},
			}))
			return
		}

		if currentPage == "cookies" {
			uiOrchestrator.FooterLeft.SetText(formatFooterHints(colors, []footerHint{
				{"Tab", "Next Field"},
				{"Shift+Tab", "Prev Field"},
				{"i", "Edit"},
				{"Enter", "Add Cookie"},
				{"Esc/q", "Close"},
			}))
			return
		}

		// Check if experimental navigation is enabled
		var expPrefix string = ""

		switch uiOrchestrator.MainCycle.current {
		case uiOrchestrator.PanelIndices.Workspace:
			focused := uiOrchestrator.App.GetFocus()
			if focused == uiOrchestrator.WorkspaceSelector {
				uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
					{"Enter", "Select Workspace"},
					{"/", "Search Workspaces"},
					{"Tab", "Next Panel"},
					{"q", "Quit"},
				})) // Workspace (dropdown focused)
			} else {
				uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
					{"Enter", "Select Workspace"},
					{"Tab", "Next Panel"},
					{"q", "Quit"},
				})) // Workspace (config button focused)
			}
		case uiOrchestrator.PanelIndices.Environment:
			uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
				{"Enter", "Select Environment"},
				{"Tab", "Next Panel"},
				{"q", "Quit"},
			})) // Environment
		case uiOrchestrator.PanelIndices.Cookies:
			uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
				{"Enter", "Manage Cookies"},
				{"Tab", "Next Panel"},
				{"q", "Quit"},
			})) // Cookies
		case uiOrchestrator.PanelIndices.Git:
			uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
				{"Enter", "Git Config"},
				{"Tab", "Next Panel"},
				{"q", "Quit"},
			})) // Git
		case uiOrchestrator.PanelIndices.Collections:
			uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
				{"Enter", "Select Request"},
				{"/", "Search Requests"},
				{"N", "New Collection"},
				{"n", "New Request"},
				{"r", "Rename"},
				{"m", "Move"},
				{"d", "Delete"},
				{"D", "Duplicate Request"},
				{"Tab", "Next Panel"},
				{"q", "Quit"},
			})) // Collections
		case uiOrchestrator.PanelIndices.URLBar:
			focused := uiOrchestrator.App.GetFocus()
			if focused == uiOrchestrator.MethodDropdown {
				uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
					{"Enter", "Select the method"},
					{"Tab", "Next"},
					{"q", "Quit"},
				}))
			} else if focused == uiOrchestrator.URLInput.viewMode {
				uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
					{"i", "Edit URL"},
					{"F4", "External Editor"},
					{"Tab", "Next"},
					{"q", "Quit"},
				}))
			} else if focused == uiOrchestrator.URLInput.editMode {
				uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
					{"Enter", "Save"},
					{"Esc", "Cancel"},
					{"F4", "External Editor"},
				}))
			} else if focused == uiOrchestrator.SendButton {
				uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
					{"Enter", "Send the request"},
					{"Tab", "Next"},
					{"q", "Quit"},
				}))
			} else if focused == uiOrchestrator.CurlButton {
				uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
					{"Enter", "Export to cURL"},
					{"Tab", "Next"},
					{"q", "Quit"},
				}))
			} else {
				uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
					{"Enter", "Send Request"},
					{"i", "Edit URL"},
					{"c", "Export cURL"},
					{"Tab", "Next Panel"},
					{"q", "Quit"},
				}))
			}
		case uiOrchestrator.PanelIndices.Request:
			switch uiOrchestrator.CurrentTabIndex {
			case uiOrchestrator.RPBodyTabIndex:
				contentType := getCurrentContentType(uiOrchestrator)
				if contentType == "Multipart" {
					// Multipart fields use dual-mode Name and Value inputs (like Headers/Queries):
					// show dedicated hints depending on whether any row is currently in edit mode.
					multipartInEditMode := false
					for _, row := range currentMultipartFieldRows {
						if (row.NameInput != nil && row.NameInput.IsEditMode()) ||
							(row.ValueInput != nil && row.ValueInput.IsEditMode()) {
							multipartInEditMode = true
							break
						}
					}
					if multipartInEditMode {
						uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
							{"Esc", "Exit Edit"},
							{"Tab", "Next Panel"},
							{"q", "Quit"},
						})) // Request Multipart (Edit)
					} else {
						uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
							{"i", "Edit Field"},
							{"n", "New Field"},
							{"d", "Delete Field"},
							{"D", "Delete All"},
							{"b", "Browse File"},
							{"j/k", "Scroll"},
							{"1-3/←/→", "Switch Tabs"},
							{"Tab", "Next Panel"},
							{"q", "Quit"},
						})) // Request Multipart
					}
				} else if uiOrchestrator.BodyEditMode {
					uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
						{"Esc", "Exit Edit"},
						{"F4", "External Editor"},
						{"Tab", "Next Panel"},
						{"q", "Quit"},
					})) // Request Body (Edit)
				} else {
					uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
						{"i", "Edit"},
						{"F4", "External Editor"},
						{"1-3/←/→", "Switch Tabs"},
						{"Tab", "Next Panel"},
						{"q", "Quit"},
					})) // Request Body
				}
			case uiOrchestrator.RPQueryTabIndex:
				// Check if any query param is in edit mode
				queryInEditMode := false
				for _, row := range currentQueryRows {
					if (row.KeyInput != nil && row.KeyInput.IsEditMode()) ||
						(row.ValueInput != nil && row.ValueInput.IsEditMode()) {
						queryInEditMode = true
						break
					}
				}

				if queryInEditMode {
					uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
						{"Esc", "Exit Edit"},
						{"Tab", "Next Panel"},
						{"q", "Quit"},
					})) // Request Query (Edit)
				} else {
					uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
						{"i", "Edit Key/Value"},
						{"n", "New Param"},
						{"d", "Delete Param"},
						{"D", "Delete All"},
						{"F4", "Bulk Edit"},
						{"j/k", "Scroll"},
						{"1-3/←/→", "Switch Tabs"},
						{"Tab", "Next Panel"},
						{"q", "Quit"},
					})) // Request Query
				}
			case uiOrchestrator.RPHeadersTabIndex:
				// Check if any header is in edit mode
				headerInEditMode := false
				for _, row := range currentHeaderRows {
					if (row.KeyInput != nil && row.KeyInput.IsEditMode()) ||
						(row.ValueInput != nil && row.ValueInput.IsEditMode()) {
						headerInEditMode = true
						break
					}
				}

				if headerInEditMode {
					uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
						{"Esc", "Exit Edit"},
						{"Tab", "Next Panel"},
						{"q", "Quit"},
					})) //  Request Headers (Edit)
				} else {
					uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
						{"i", "Edit Key/Value"},
						{"n", "New Header"},
						{"d", "Delete Header"},
						{"D", "Delete All"},
						{"F4", "Bulk Edit"},
						{"j/k", "Scroll"},
						{"1-3/←/→", "Switch Tabs"},
						{"Tab", "Next Panel"},
						{"q", "Quit"},
					})) // Request Headers
				}
			default:
				uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
					{"1-3/←/→", "Switch Tabs"},
					{"Tab", "Next Panel"},
					{"q", "Quit"},
				})) // Request
			}
		case uiOrchestrator.PanelIndices.Response:
			uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
				{"1-3/←/→", "Switch tabs"},
				{"j/k", "Scroll up/down"},
				{"d/u", "Half page scroll"},
				{"g/G", "Scroll to top/bottom"},
				{"f", "Open in fx"},
				{"Tab", "Next Panel"},
				{"q", "Quit"},
			})) // Response
		default:
			uiOrchestrator.FooterLeft.SetText(expPrefix + formatFooterHints(colors, []footerHint{
				{"Tab", "Cycle Focus"},
				{"q", "Quit"},
			}))
		}
	}

	// CopyResponse copies the response body to the system clipboard
	uiOrchestrator.CopyResponse = func() {
		currentFocus := app.GetFocus()

		if uiOrchestrator.LastResponse == nil || len(uiOrchestrator.LastResponse.BodyBytes) == 0 {
			showErrorModalWithFocus(app, pages, "No response body available to copy", currentFocus, uiOrchestrator.Colors)
			return
		}

		// Binary responses cannot be meaningfully copied to the clipboard
		if ct, ok := uiOrchestrator.LastResponse.Headers["Content-Type"]; ok && len(ct) > 0 {
			if isBinaryContentType(ct[0]) {
				showErrorModalWithFocus(app, pages, "Cannot copy binary response to clipboard - use Save instead", currentFocus, uiOrchestrator.Colors)
				return
			}
		}

		text := getPrettyResponseBody(uiOrchestrator.LastResponse)
		if err := copyToClipboard(text); err != nil {
			showErrorModalWithFocus(app, pages, fmt.Sprintf("Failed to copy to clipboard: %v", err), currentFocus, uiOrchestrator.Colors)
			return
		}

		uiOrchestrator.FooterRight.SetText(footerStatusText(uiOrchestrator.Colors, footerStatusResponseCopied))
		go func() {
			time.Sleep(2 * time.Second)
			app.QueueUpdateDraw(func() {
				uiOrchestrator.FooterRight.SetText(footerBrandText(uiOrchestrator.Colors) + " ")
			})
		}()
	}

	// SaveResponse opens a file browser to save the response body to a file
	uiOrchestrator.SaveResponse = func() {
		if uiOrchestrator.LastResponse == nil || len(uiOrchestrator.LastResponse.BodyBytes) == 0 {
			return
		}

		// Get suggested filename from Content-Disposition header
		suggestedName := "response"
		if headers, ok := uiOrchestrator.LastResponse.Headers["Content-Disposition"]; ok && len(headers) > 0 {
			// Try to extract filename from Content-Disposition
			parts := strings.Split(headers[0], "filename=")
			if len(parts) > 1 {
				suggestedName = strings.Trim(strings.Split(parts[1], ";")[0], "\" ")
			}
		}
		// Fallback to Content-Type extension
		if suggestedName == "response" {
			if ct, ok := uiOrchestrator.LastResponse.Headers["Content-Type"]; ok && len(ct) > 0 {
				switch {
				case strings.HasPrefix(ct[0], "image/png"):
					suggestedName = "response.png"
				case strings.HasPrefix(ct[0], "image/jpeg"):
					suggestedName = "response.jpg"
				case strings.HasPrefix(ct[0], "image/gif"):
					suggestedName = "response.gif"
				case strings.HasPrefix(ct[0], "image/webp"):
					suggestedName = "response.webp"
				case strings.HasPrefix(ct[0], "application/pdf"):
					suggestedName = "response.pdf"
				case strings.HasPrefix(ct[0], "application/zip"):
					suggestedName = "response.zip"
				case strings.HasPrefix(ct[0], "video/"):
					suggestedName = "response.video"
				case strings.HasPrefix(ct[0], "audio/"):
					suggestedName = "response.audio"
				}
			}
		}

		suggestedPath := filepath.Join(os.Getenv("HOME"), suggestedName)

		currentFocus := app.GetFocus()
		onSave := func(path string) {
			err := os.WriteFile(path, uiOrchestrator.LastResponse.BodyBytes, 0644)
			if err != nil {
				showErrorModalWithFocus(app, pages, fmt.Sprintf("Failed to save file: %v", err), currentFocus, uiOrchestrator.Colors)
				return
			}
			showSuccessModalWithFocus(app, pages, fmt.Sprintf("Saved to: %s", path), currentFocus, uiOrchestrator.Colors)
		}

		openSaveFileModal(app, pages, uiOrchestrator.Colors, suggestedPath, onSave, nil)
	}

	uiOrchestrator.UpdateFooter = updateFooterFunc

	// RefreshCookiesSummary recomputes the cookies panel summary from the
	// current URL and the cookie jar: it shows the total cookie count and how
	// many would be attached to the active request (matched by domain/path).
	uiOrchestrator.RefreshCookiesSummary = func() {
		jar := &uiOrchestrator.WorkspaceData.CookieJar
		total := len(jar.Cookies)

		if cookiesSummary == nil {
			return
		}

		if total == 0 {
			cookiesSummary.SetText("No cookies yet")
			return
		}

		matching := 0
		if raw := strings.TrimSpace(urlInput.GetText()); raw != "" {
			if u, err := url.Parse(raw); err == nil && u.Host != "" {
				matching = len(jar.GetCookies(u))
			}
		}

		// Base text inherits the summary's ActiveTab color (matching the
		// workspace/environment dropdowns); the per-host count is muted so the
		// "N cookies" total remains the primary figure.
		mutedHex := colorToHex(colors.Border)
		cookiesSummary.SetText(fmt.Sprintf("%d cookies · [%s]%d here[-]", total, mutedHex, matching))
	}

	// Set onModeChange for URLInput to update footer when switching between view/edit modes
	uiOrchestrator.URLInput.onModeChange = uiOrchestrator.UpdateFooter

	// Set F4 external editor callback for the URL bar
	uiOrchestrator.URLInput.SetExternalEditorFunc(func() {
		curr := uiOrchestrator.CurrentRequest
		if curr == nil {
			return
		}
		app.Suspend(func() {
			modifiedURL, err := openInExternalEditor(uiOrchestrator.URLInput.GetText(), "txt")
			if err != nil {
				fmt.Printf("Error opening external editor: %v\n", err)
				fmt.Println("Press Enter to continue...")
				var dummy string
				fmt.Scanln(&dummy)
				return
			}
			uiOrchestrator.URLInput.SetText(modifiedURL)
			if uiOrchestrator.CurrentRequest != nil && uiOrchestrator.CurrentSelectedNode != nil {
				uiOrchestrator.CurrentRequest.URL = modifiedURL
				saveCurrentRequest(uiOrchestrator.CurrentRequest, uiOrchestrator.WorkspaceData)
			}
		})
	})

	uiOrchestrator.RefreshCookiesSummary()
	refreshGitSummary(uiOrchestrator)

	// Wire auto-sync into the persistence layer once the app is fully up. The
	// hook is nil during startup migration, so loading never triggers a sync.
	installAutoSyncHook(uiOrchestrator)

	// Set initial footer content
	uiOrchestrator.UpdateFooter()

	// Start clock goroutine to update time every second
	go func() {
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()

		lastFocus := app.GetFocus()
		lastActivePanel := uiOrchestrator.NavCurrentContainer

		for {
			select {
			case <-ticker.C:
				app.QueueUpdateDraw(func() {
					// Check for focus change to update footer and borders
					currentFocus := app.GetFocus()
					if currentFocus != lastFocus {
						lastFocus = currentFocus
						updateFooterFunc()

						// Update panel borders based on new focus
						newPanel := findPanelIndexForPrimitive(mainPanels, currentFocus)
						if newPanel != -1 && newPanel != lastActivePanel {
							if lastActivePanel != -1 && lastActivePanel < len(mainPanels) {
								setInactiveBorder(mainPanels[lastActivePanel])
							}
							setActiveBorder(mainPanels[newPanel])
							lastActivePanel = newPanel
						}

						// Sync navigation state with mouse-driven focus changes
						if newPanel != -1 && newPanel != uiOrchestrator.NavCurrentContainer {
							uiOrchestrator.NavCurrentContainer = newPanel
							// Sync MainCycle.current with new panel
							switch newPanel {
							case containerWorkspace:
								uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.Workspace
							case containerEnvironment:
								uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.Environment
							case containerCookies:
								uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.Cookies
							case containerCollections:
								uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.Collections
							case containerGit:
								uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.Git
							case containerURLBar:
								uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.URLBar
							case containerRequest:
								uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.Request
							case containerResponse:
								uiOrchestrator.MainCycle.current = uiOrchestrator.PanelIndices.Response
							}
							uiOrchestrator.CurrentFocus = uiOrchestrator.MainCycle.current
						}
					}

					// Update time only once per second (approx)
					// We check if it's been about a second since last time update
					// But for simplicity, we can just update it every 200ms too, it's not expensive
					if uiOrchestrator.ResponseTimeText != nil {
						if uiOrchestrator.LastResponseTime != nil {
							text := humanize.Time(*uiOrchestrator.LastResponseTime)
							uiOrchestrator.ResponseTimeText.SetText(fmt.Sprintf(" %s", text))
						} else {
							uiOrchestrator.ResponseTimeText.SetText(" -")
						}
					}
					uiOrchestrator.refreshHistoryDropdownLabels()
				})
			}
		}
	}()

	// Initialize response tab header with preview tab active
	updateResponseTabHeader(uiOrchestrator.ResponseTabHeader, uiOrchestrator.CurrentResponseTabIndex, uiOrchestrator.Colors)

	// Initialize request tab header with body tab active
	updateTabHeader(RequestTabDisplayNames, uiOrchestrator.TabHeader, uiOrchestrator.CurrentTabIndex, uiOrchestrator.Colors)

	// Set initial tab to Body (0) to show content type dropdown
	tabIndexSetter(0)

	CheckLatestVersion(uiOrchestrator.App, uiOrchestrator.FooterRight, uiOrchestrator.Colors)

	return uiOrchestrator, nil
}

// hasDescendant recursively checks whether target is a descendant of container
// by walking Flex and Pages tree structures.
func hasDescendant(container, target tview.Primitive) bool {
	if container == nil || target == nil {
		return false
	}
	if container == target {
		return true
	}

	switch c := container.(type) {
	case *tview.Flex:
		for i := 0; i < c.GetItemCount(); i++ {
			if hasDescendant(c.GetItem(i), target) {
				return true
			}
		}
	case *tview.Pages:
		if _, item := c.GetFrontPage(); item != nil {
			return hasDescendant(item, target)
		}
	case *URLVariableInput:
		return hasDescendant(c.Pages, target)
	case *HeaderKeyInput:
		return hasDescendant(c.Pages, target)
	case *HeaderValueInput:
		return hasDescendant(c.Pages, target)
	}

	return false
}

// findPanelIndexForPrimitive determines which main panel the focused primitive belongs to.
// It iterates through mainPanels and checks if the primitive is a descendant of each panel.
// Returns the panel index or -1 if not found.
func findPanelIndexForPrimitive(mainPanels []tview.Primitive, focused tview.Primitive) int {
	if focused == nil {
		return -1
	}

	for i, panel := range mainPanels {
		if hasDescendant(panel, focused) {
			return i
		}
	}

	return -1
}
