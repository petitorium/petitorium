package workspace

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"github.com/petitorium/petitorium/config"
)

func getWorkspaceFilePath() (string, error) {
	return filepath.Join(config.AppDir, "workspace.yaml"), nil
}

// writeFileAtomic writes data to path atomically: it writes to a temp file in
// the same directory, fsyncs it, then renames it over the target. This prevents
// a torn/partial file (and thus a corrupt workspace) if the process is
// interrupted mid-write. The rename is atomic on POSIX filesystems.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	success := false
	defer func() {
		if !success {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	success = true
	return nil
}

func getWorkspaceManagerFilePath() (string, error) {
	return filepath.Join(config.AppDir, "workspaces.yaml"), nil
}

func getWorkspaceDir(name string) string {
	return filepath.Join(config.AppDir, "workspaces", name)
}

func migrateFromOldFormat() error {
	oldPath, err := getWorkspaceFilePath()
	if err != nil {
		return err
	}

	if _, err := os.Stat(oldPath); os.IsNotExist(err) {
		// No old file, create default
		return createDefaultWorkspaceManager()
	}

	// Load old workspace
	data, err := os.ReadFile(oldPath)
	if err != nil {
		return err
	}

	var oldWorkspace Workspace
	if err := yaml.Unmarshal(data, &oldWorkspace); err != nil {
		return err
	}

	// Create default workspace with old data
	defaultWorkspace := oldWorkspace
	defaultWorkspace.Name = "Default"
	now := time.Now()
	defaultWorkspace.CreatedAt = now
	defaultWorkspace.UpdatedAt = now

	manager := &WorkspaceManager{
		CurrentWorkspace: "Default",
		Workspaces: []WorkspaceMetadata{
			{
				Name:        defaultWorkspace.Name,
				Description: defaultWorkspace.Description,
				CreatedAt:   defaultWorkspace.CreatedAt,
				UpdatedAt:   defaultWorkspace.UpdatedAt,
			},
		},
	}

	// Save in new format
	if err := SaveWorkspaceManager(manager); err != nil {
		return err
	}

	// Save workspace data
	if err := SaveWorkspace(&defaultWorkspace); err != nil {
		return err
	}

	// Backup old file
	backupPath := oldPath + ".backup"
	if err := os.Rename(oldPath, backupPath); err != nil {
		return err
	}

	return nil
}

func createDefaultWorkspaceManager() error {
	defaultWorkspace := createDefaultWorkspace()
	manager := &WorkspaceManager{
		CurrentWorkspace: "Default",
		Workspaces: []WorkspaceMetadata{
			{
				Name:        defaultWorkspace.Name,
				Description: defaultWorkspace.Description,
				CreatedAt:   defaultWorkspace.CreatedAt,
				UpdatedAt:   defaultWorkspace.UpdatedAt,
			},
		},
	}

	if err := SaveWorkspaceManager(manager); err != nil {
		return err
	}

	return SaveWorkspace(defaultWorkspace)
}

func createDefaultWorkspace() *Workspace {
	now := time.Now()
	return &Workspace{
		Name:                "Default",
		Description:         "Default workspace created automatically",
		CreatedAt:           now,
		UpdatedAt:           now,
		SelectedEnvironment: "",
		Collections: []Collection{
			{
				Name: "Example Requests",
				Requests: []Request{
					{
						Name:        "Health Check",
						Method:      http.MethodGet,
						URL:         "https://httpbin.org/status/200",
						ContentType: "JSON",
					},
					{
						Name:        "Echo",
						Method:      http.MethodPost,
						URL:         "https://httpbin.org/post",
						Body:        `{"message": "Hello World"}`,
						ContentType: "JSON",
					},
				},
			},
		},
		Environments: []Environment{
			{
				Name: "Base",
				Variables: map[string]string{
					"base_url": "https://api.example.com",
				},
			},
		},
	}
}

// LoadWorkspaceManager loads the workspace manager with all workspaces
func LoadWorkspaceManager() (*WorkspaceManager, error) {
	path, err := getWorkspaceManagerFilePath()
	if err != nil {
		return nil, err
	}

	// Check if new format exists
	if _, err = os.Stat(path); os.IsNotExist(err) {
		// Try to migrate from old format
		if err := migrateFromOldFormat(); err != nil {
			return nil, err
		}
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var manager WorkspaceManager
	if err := yaml.Unmarshal(data, &manager); err != nil {
		return nil, err
	}

	return &manager, nil
}

// LoadWorkspace loads the current workspace
func LoadWorkspace() (*Workspace, error) {
	manager, err := LoadWorkspaceManager()
	if err != nil {
		return nil, err
	}

	if manager.CurrentWorkspace == "" {
		return nil, fmt.Errorf("no current workspace set")
	}

	return LoadWorkspaceByName(manager.CurrentWorkspace)
}

// migrateWorkspaceContentTypes sets default content types for requests that don't have them
// and migrates legacy tag formats.  It returns true if any data was modified.
func migrateWorkspaceContentTypes(workspace *Workspace) bool {
	migrateCollectionsContentTypes(workspace.Collections)
	trimResponseHistory(workspace.Collections)
	return migrateOldCommandRunnerTags(workspace.Collections)
}

// ensureIDs assigns a stable UUID to every Request and Collection that lacks
// one. It returns true if any ID was assigned so callers can persist the
// change. This migrates workspaces created before stable IDs existed; without
// unique IDs, move/delete/find operations can't reliably distinguish items
// that share a name.
func ensureIDs(ws *Workspace) bool {
	if ws == nil {
		return false
	}
	return ensureCollectionIDs(&ws.Collections)
}

func ensureCollectionIDs(collections *[]Collection) bool {
	modified := false
	for i := range *collections {
		col := &(*collections)[i]
		if col.ID == "" {
			col.ID = uuid.NewString()
			modified = true
		}
		for j := range col.Requests {
			if col.Requests[j].ID == "" {
				col.Requests[j].ID = uuid.NewString()
				modified = true
			}
		}
		if ensureCollectionIDs(&col.Collections) {
			modified = true
		}
	}
	return modified
}

// migrateCollectionsContentTypes recursively migrates content types for all collections
func migrateCollectionsContentTypes(collections []Collection) {
	for i := range collections {
		// Migrate requests in this collection
		for j := range collections[i].Requests {
			if collections[i].Requests[j].ContentType == "" {
				// Default to JSON for backward compatibility
				collections[i].Requests[j].ContentType = "JSON"
			}
		}
		// Recursively migrate nested collections
		migrateCollectionsContentTypes(collections[i].Collections)
	}
}

// migrateOldCommandRunnerTags converts legacy {{command-runner ...}} tags to the
// new namespace format {{command-runner:run ...}} across all requests.
func migrateOldCommandRunnerTags(collections []Collection) bool {
	modified := false
	oldPrefix := "{{command-runner "
	newPrefix := "{{command-runner:run "

	for i := range collections {
		for j := range collections[i].Requests {
			req := &collections[i].Requests[j]
			if strings.Contains(req.URL, oldPrefix) {
				req.URL = strings.ReplaceAll(req.URL, oldPrefix, newPrefix)
				modified = true
			}
			if strings.Contains(req.Body, oldPrefix) {
				req.Body = strings.ReplaceAll(req.Body, oldPrefix, newPrefix)
				modified = true
			}
			for k, e := range req.Headers {
				if strings.Contains(e.Value, oldPrefix) {
					req.Headers[k] = Entry{
						Value:   strings.ReplaceAll(e.Value, oldPrefix, newPrefix),
						Enabled: e.Enabled,
					}
					modified = true
				}
			}
			for k, e := range req.QueryParams {
				if strings.Contains(e.Value, oldPrefix) {
					req.QueryParams[k] = Entry{
						Value:   strings.ReplaceAll(e.Value, oldPrefix, newPrefix),
						Enabled: e.Enabled,
					}
					modified = true
				}
			}
		}
		if migrateOldCommandRunnerTags(collections[i].Collections) {
			modified = true
		}
	}
	return modified
}

const maxResponseBodySize = 1024 * 1024

func isBinaryResponse(body string, headers map[string][]string) bool {
	if headers == nil {
		return false
	}
	ct, ok := headers["Content-Type"]
	if !ok || len(ct) == 0 {
		return false
	}
	contentType := strings.ToLower(strings.TrimSpace(ct[0]))
	binaryPrefixes := []string{
		"image/",
		"audio/",
		"video/",
		"application/pdf",
		"application/zip",
		"application/gzip",
		"application/x-tar",
		"application/x-rar-compressed",
		"application/octet-stream",
		"application/msword",
		"application/vnd.ms-excel",
		"application/vnd.ms-powerpoint",
		"application/vnd.openxmlformats-officedocument",
	}
	for _, prefix := range binaryPrefixes {
		if strings.HasPrefix(contentType, prefix) {
			return true
		}
	}
	return false
}

func shouldSkipResponseBody(body string, headers map[string][]string) bool {
	return len(body) > maxResponseBodySize || isBinaryResponse(body, headers)
}

// trimResponseHistory trims response history to the configured limit
func trimResponseHistory(collections []Collection) {
	maxHistory := config.C.MaxResponseHistory

	var trimCollection func(cols []Collection)
	trimCollection = func(cols []Collection) {
		for i := range cols {
			for j := range cols[i].Requests {
				req := &cols[i].Requests[j]
				if maxHistory > 0 && len(req.ResponseHistory) > maxHistory {
					req.ResponseHistory = req.ResponseHistory[len(req.ResponseHistory)-maxHistory:]
				}
				for k := range req.ResponseHistory {
					resp := &req.ResponseHistory[k]
					if shouldSkipResponseBody(resp.Body, resp.Headers) {
						resp.Body = fmt.Sprintf("[Response body skipped - %d bytes]", len(resp.Body))
					}
				}
			}
			trimCollection(cols[i].Collections)
		}
	}

	trimCollection(collections)
}

// getRequestsDir returns the directory that holds one file per request.
func getRequestsDir(name string) string {
	return filepath.Join(getWorkspaceDir(name), "requests")
}

// workspaceMetadataFile is the on-disk form of workspace.yaml. It intentionally
// excludes Collections: collections are persisted in collections.yaml (index)
// and requests/ (one file per request), so a single-request edit produces a
// single-file Git diff.
type workspaceMetadataFile struct {
	Name                string        `yaml:"name"`
	Description         string        `yaml:"description,omitempty"`
	CookieJar           CookieJar     `yaml:"cookie_jar,omitempty"`
	Environments        []Environment `yaml:"environments,omitempty"`
	SelectedEnvironment string        `yaml:"selected_environment,omitempty"`
	SelectedRequest     []string      `yaml:"selected_request,omitempty"`
	Git                 GitConfig     `yaml:"git,omitempty"`
	CreatedAt           time.Time     `yaml:"created_at"`
	UpdatedAt           time.Time     `yaml:"updated_at"`
}

// collectionIndexFile is the on-disk form of a collection in collections.yaml.
// It references requests by stable ID instead of embedding their contents.
type collectionIndexFile struct {
	ID          string                `yaml:"id,omitempty"`
	Name        string                `yaml:"name"`
	RequestIDs  []string              `yaml:"request_ids,omitempty"`
	Collections []collectionIndexFile `yaml:"collections,omitempty"`
	Expanded    bool                  `yaml:"expanded,omitempty"`
}

// legacyWorkspaceFile captures the old on-disk workspace.yaml format, which
// embedded collections inline. It is used only to migrate to the new layout.
type legacyWorkspaceFile struct {
	workspaceMetadataFile `yaml:",inline"`
	Collections           []Collection `yaml:"collections,omitempty"`
}

func workspaceToMetadataFile(ws *Workspace) workspaceMetadataFile {
	return workspaceMetadataFile{
		Name:                ws.Name,
		Description:         ws.Description,
		CookieJar:           ws.CookieJar,
		Environments:        ws.Environments,
		SelectedEnvironment: ws.SelectedEnvironment,
		SelectedRequest:     ws.SelectedRequest,
		Git:                 ws.Git,
		CreatedAt:           ws.CreatedAt,
		UpdatedAt:           ws.UpdatedAt,
	}
}

func metadataFileToWorkspace(m workspaceMetadataFile) *Workspace {
	return &Workspace{
		Name:                m.Name,
		Description:         m.Description,
		CookieJar:           m.CookieJar,
		Environments:        m.Environments,
		SelectedEnvironment: m.SelectedEnvironment,
		SelectedRequest:     m.SelectedRequest,
		Git:                 m.Git,
		CreatedAt:           m.CreatedAt,
		UpdatedAt:           m.UpdatedAt,
	}
}

// WorkspaceScope returns the effective sync scope for the named workspace by
// reading its workspace.yaml. It defaults to "global" when the file is missing
// or unreadable.
func WorkspaceScope(name string) string {
	data, err := os.ReadFile(filepath.Join(getWorkspaceDir(name), "workspace.yaml"))
	if err != nil {
		return SyncScopeGlobal
	}
	var m workspaceMetadataFile
	if err := yaml.Unmarshal(data, &m); err != nil {
		return SyncScopeGlobal
	}
	return m.Git.EffectiveScope()
}

func collectionsToIndex(collections []Collection) []collectionIndexFile {
	index := make([]collectionIndexFile, 0, len(collections))
	for _, col := range collections {
		ci := collectionIndexFile{
			ID:       col.ID,
			Name:     col.Name,
			Expanded: col.Expanded,
		}
		ci.RequestIDs = make([]string, 0, len(col.Requests))
		for _, req := range col.Requests {
			ci.RequestIDs = append(ci.RequestIDs, req.ID)
		}
		ci.Collections = collectionsToIndex(col.Collections)
		index = append(index, ci)
	}
	return index
}

func collectRequestIDs(collections []Collection, ids map[string]bool) {
	for i := range collections {
		for j := range collections[i].Requests {
			ids[collections[i].Requests[j].ID] = true
		}
		collectRequestIDs(collections[i].Collections, ids)
	}
}

func saveRequestFile(workspaceDir string, req *Request) error {
	if req.ID == "" {
		return fmt.Errorf("cannot save request with empty ID")
	}
	dir := filepath.Join(workspaceDir, "requests")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := yaml.Marshal(req)
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, req.ID+".yaml"), data, 0o644)
}

// SaveHook, when non-nil, is invoked with the saved workspace after every
// successful SaveWorkspace or SaveRequest. The TUI layer uses it to trigger
// optional per-workspace Git auto-sync. It is nil during startup migration and
// tests.
var SaveHook func(workspace *Workspace)

// SaveRequest persists a single request to its own file without touching
// workspace.yaml or collections.yaml. This keeps Git diffs granular: editing one
// request only changes requests/<id>.yaml.
func SaveRequest(ws *Workspace, requestID string) error {
	if ws == nil || requestID == "" {
		return fmt.Errorf("workspace and request ID are required")
	}
	req := FindRequestByID(&ws.Collections, requestID)
	if req == nil {
		return fmt.Errorf("request %q not found", requestID)
	}
	if err := saveRequestFile(getWorkspaceDir(ws.Name), req); err != nil {
		return err
	}
	if SaveHook != nil {
		SaveHook(ws)
	}
	return nil
}

// syncRequestFiles writes every request in the tree to its own file and removes
// orphaned request files no longer referenced by the tree.
func syncRequestFiles(workspaceDir string, collections []Collection) error {
	dir := filepath.Join(workspaceDir, "requests")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	live := make(map[string]bool)
	collectRequestIDs(collections, live)

	var saveAll func(cols []Collection) error
	saveAll = func(cols []Collection) error {
		for i := range cols {
			for j := range cols[i].Requests {
				if err := saveRequestFile(workspaceDir, &cols[i].Requests[j]); err != nil {
					return err
				}
			}
			if err := saveAll(cols[i].Collections); err != nil {
				return err
			}
		}
		return nil
	}
	if err := saveAll(collections); err != nil {
		return err
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".yaml") {
			continue
		}
		if !live[strings.TrimSuffix(name, ".yaml")] {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				return err
			}
		}
	}
	return nil
}

func saveCollectionsIndex(workspaceDir string, collections []Collection) error {
	data, err := yaml.Marshal(collectionsToIndex(collections))
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(workspaceDir, "collections.yaml"), data, 0o644)
}

func loadRequestFile(workspaceDir, id string) (*Request, error) {
	path := filepath.Join(workspaceDir, "requests", id+".yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("request file for id %q: %w", id, err)
	}
	var req Request
	if err := yaml.Unmarshal(data, &req); err != nil {
		return nil, fmt.Errorf("request file for id %q: %w", id, err)
	}
	if req.ID == "" {
		req.ID = id
	}
	return &req, nil
}

// loadCollectionsIndex reads collections.yaml and reconstructs the in-memory
// collection tree, loading each request from requests/<id>.yaml.
func loadCollectionsIndex(workspaceDir string) ([]Collection, error) {
	data, err := os.ReadFile(filepath.Join(workspaceDir, "collections.yaml"))
	if err != nil {
		return nil, err
	}
	var index []collectionIndexFile
	if err := yaml.Unmarshal(data, &index); err != nil {
		return nil, err
	}

	var build func(items []collectionIndexFile) ([]Collection, error)
	build = func(items []collectionIndexFile) ([]Collection, error) {
		if len(items) == 0 {
			return nil, nil
		}
		collections := make([]Collection, 0, len(items))
		for _, item := range items {
			col := Collection{
				ID:       item.ID,
				Name:     item.Name,
				Expanded: item.Expanded,
			}
			if len(item.RequestIDs) > 0 {
				col.Requests = make([]Request, 0, len(item.RequestIDs))
				for _, id := range item.RequestIDs {
					req, err := loadRequestFile(workspaceDir, id)
					if err != nil {
						return nil, err
					}
					col.Requests = append(col.Requests, *req)
				}
			}
			sub, err := build(item.Collections)
			if err != nil {
				return nil, err
			}
			col.Collections = sub
			collections = append(collections, col)
		}
		return collections, nil
	}
	return build(index)
}

func saveWorkspaceMetadata(workspace *Workspace) error {
	data, err := yaml.Marshal(workspaceToMetadataFile(workspace))
	if err != nil {
		return err
	}
	workspaceDir := getWorkspaceDir(workspace.Name)
	if err := os.MkdirAll(workspaceDir, 0o755); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(workspaceDir, "workspace.yaml"), data, 0o644)
}

// loadWorkspaceMetadata reads workspace.yaml and returns the workspace without
// its collections (which are loaded separately from collections.yaml/requests).
func loadWorkspaceMetadata(name string) (*Workspace, error) {
	workspacePath := filepath.Join(getWorkspaceDir(name), "workspace.yaml")
	data, err := os.ReadFile(workspacePath)
	if err != nil {
		return nil, err
	}
	var metadata workspaceMetadataFile
	if err := yaml.Unmarshal(data, &metadata); err != nil {
		return nil, err
	}
	workspace := metadataFileToWorkspace(metadata)
	if workspace.Name != name {
		workspace.Name = name
		if err := saveWorkspaceMetadata(workspace); err != nil {
			return nil, err
		}
	}
	return workspace, nil
}

// loadLegacyWorkspace loads a workspace stored in the old format (collections
// embedded inline in workspace.yaml and/or collections.yaml).
func loadLegacyWorkspace(name, workspaceDir string) (*Workspace, error) {
	workspace := &Workspace{
		Name:                name,
		SelectedEnvironment: "",
	}

	found := false
	if data, err := os.ReadFile(filepath.Join(workspaceDir, "workspace.yaml")); err == nil {
		var legacy legacyWorkspaceFile
		if err := yaml.Unmarshal(data, &legacy); err == nil {
			workspace = metadataFileToWorkspace(legacy.workspaceMetadataFile)
			workspace.Collections = legacy.Collections
			found = true
		}
	}

	if len(workspace.Collections) == 0 {
		if data, err := os.ReadFile(filepath.Join(workspaceDir, "collections.yaml")); err == nil {
			var collections []Collection
			if err := yaml.Unmarshal(data, &collections); err == nil {
				workspace.Collections = collections
				found = true
			}
		}
	}

	if !found {
		return nil, fmt.Errorf("workspace %s not found", name)
	}

	if workspace.Name != name {
		workspace.Name = name
	}
	if len(workspace.Environments) == 0 {
		workspace.Environments = createDefaultEnvironments()
	}

	return workspace, nil
}

// migrateToRequestFiles rewrites a legacy workspace into the per-request layout:
// collections.yaml becomes an index, requests are split into requests/<id>.yaml,
// and workspace.yaml becomes metadata-only. Legacy files are kept as *.backup.
func migrateToRequestFiles(workspaceDir string, workspace *Workspace) error {
	ensureIDs(workspace)
	migrateWorkspaceContentTypes(workspace)

	for _, name := range []string{"collections.yaml", "workspace.yaml"} {
		src := filepath.Join(workspaceDir, name)
		if _, err := os.Stat(src); err == nil {
			backup := src + ".backup"
			if _, err := os.Stat(backup); os.IsNotExist(err) {
				if err := os.Rename(src, backup); err != nil {
					return err
				}
			}
		}
	}

	return SaveWorkspace(workspace)
}

// finalizeWorkspaceLoad runs post-load migrations and restores expansion state.
func finalizeWorkspaceLoad(workspace *Workspace) error {
	modified := ensureIDs(workspace)
	if migrateWorkspaceContentTypes(workspace) {
		modified = true
	}
	if modified {
		if err := SaveWorkspace(workspace); err != nil {
			return err
		}
	}
	if err := LoadExpansionState(&workspace.Collections); err != nil {
		// Not critical
	}
	return nil
}

// LoadWorkspaceByName loads a specific workspace by name.
func LoadWorkspaceByName(name string) (*Workspace, error) {
	workspaceDir := getWorkspaceDir(name)
	requestsDir := filepath.Join(workspaceDir, "requests")

	// New layout: per-request files. Load metadata, index, and request files.
	if info, err := os.Stat(requestsDir); err == nil && info.IsDir() {
		workspace, err := loadWorkspaceMetadata(name)
		if err != nil {
			return nil, err
		}
		collections, err := loadCollectionsIndex(workspaceDir)
		if err != nil {
			return nil, err
		}
		workspace.Collections = collections
		if err := finalizeWorkspaceLoad(workspace); err != nil {
			return nil, err
		}
		return workspace, nil
	}

	// Legacy layout: migrate inline requests to per-request files in place.
	workspace, err := loadLegacyWorkspace(name, workspaceDir)
	if err != nil {
		return nil, err
	}
	if err := migrateToRequestFiles(workspaceDir, workspace); err != nil {
		return nil, err
	}
	if err := LoadExpansionState(&workspace.Collections); err != nil {
		// Not critical
	}
	return workspace, nil
}

func SaveWorkspaceManager(manager *WorkspaceManager) error {
	path, err := getWorkspaceManagerFilePath()
	if err != nil {
		return err
	}

	data, err := yaml.Marshal(manager)
	if err != nil {
		return err
	}

	if err := writeFileAtomic(path, data, 0o644); err != nil {
		return err
	}

	return nil
}

func SaveWorkspace(workspace *Workspace) error {
	// Safety net: guarantee every item has a stable ID before persisting, so the
	// on-disk format is always consistent even if a constructor forgot to set one.
	ensureIDs(workspace)

	workspaceDir := getWorkspaceDir(workspace.Name)
	if err := os.MkdirAll(workspaceDir, 0o755); err != nil {
		return err
	}

	// Save workspace metadata (collections are persisted separately).
	workspace.UpdatedAt = time.Now()
	metadataData, err := yaml.Marshal(workspaceToMetadataFile(workspace))
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(workspaceDir, "workspace.yaml"), metadataData, 0o644); err != nil {
		return err
	}

	// Save the collections index (tree + request IDs).
	if err := saveCollectionsIndex(workspaceDir, workspace.Collections); err != nil {
		return err
	}

	// Save each request to its own file and remove orphaned request files.
	if err := syncRequestFiles(workspaceDir, workspace.Collections); err != nil {
		return err
	}

	// Save expansion state
	if err := SaveExpansionState(&workspace.Collections); err != nil {
		// Not critical
	}

	if SaveHook != nil {
		SaveHook(workspace)
	}

	return nil
}

// Legacy SaveWorkspace for backward compatibility
func SaveWorkspaceLegacy(workspace *Workspace) error {
	path, err := getWorkspaceFilePath()
	if err != nil {
		return err
	}

	if err = os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	data, err := yaml.Marshal(workspace)
	if err != nil {
		return err
	}

	return os.WriteFile(path, data, 0o644)
}

// Helper function to get expansion state file path
func getEnvironmentsFilePath() (string, error) {
	return filepath.Join(config.AppDir, "environments.yaml"), nil
}

func createDefaultEnvironments() []Environment {
	return []Environment{
		{
			Name: "Base",
			Variables: map[string]string{
				"base_url": "https://api.example.com",
			},
		},
	}
}

// GetEffectiveVariables returns the effective variables for an environment,
// merging with base environment variables if specified.
// {{key}} cross-references among the merged values are NOT resolved here;
// callers should run ResolveVariableReferences afterwards when needed.
func (e *Environment) GetEffectiveVariables(environments []Environment) map[string]string {
	return e.getRawVariables(environments)
}

// getRawVariables merges this environment's variables with its base
// environments without resolving {{key}} placeholders.
func (e *Environment) getRawVariables(environments []Environment) map[string]string {
	raw := make(map[string]string)

	if e.Base != "" {
		for _, env := range environments {
			if env.Name == e.Base {
				baseVars := env.getRawVariables(environments)
				for k, v := range baseVars {
					raw[k] = v
				}
				break
			}
		}
	}

	for k, v := range e.Variables {
		raw[k] = v
	}

	return raw
}

// ResolveVariableReferences performs iterative in-place substitution of
// {{key}} placeholders using other values in the same map.
// It runs at most len(vars) passes, stopping early when no changes occur.
func ResolveVariableReferences(vars map[string]string) {
	n := len(vars)
	if n == 0 {
		return
	}

	keys := make([]string, 0, n)
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for i := 0; i < n; i++ {
		changed := false
		next := make(map[string]string, n)
		for _, key := range keys {
			resolved := vars[key]
			for _, otherKey := range keys {
				placeholder := "{{" + otherKey + "}}"
				resolved = strings.ReplaceAll(resolved, placeholder, vars[otherKey])
			}
			next[key] = resolved
			if resolved != vars[key] {
				changed = true
			}
		}
		for _, key := range keys {
			vars[key] = next[key]
		}
		if !changed {
			break
		}
	}
}

func LoadEnvironments() ([]Environment, error) {
	path, err := getEnvironmentsFilePath()
	if err != nil {
		return nil, err
	}

	if _, err = os.Stat(path); os.IsNotExist(err) {
		defaultEnvs := createDefaultEnvironments()
		if err = SaveEnvironments(defaultEnvs); err != nil {
			return nil, err
		}
		return defaultEnvs, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var environments []Environment
	if err := yaml.Unmarshal(data, &environments); err != nil {
		return nil, err
	}

	return environments, nil
}

func SaveEnvironments(environments []Environment) error {
	path, err := getEnvironmentsFilePath()
	if err != nil {
		return err
	}

	data, err := yaml.Marshal(environments)
	if err != nil {
		return err
	}

	return writeFileAtomic(path, data, 0o644)
}

func getExpansionStateFilePath() (string, error) {
	return filepath.Join(config.AppDir, "expansion_state.yaml"), nil
}

// SaveExpansionState saves the expansion state of collections
func SaveExpansionState(collections *[]Collection) error {
	path, err := getExpansionStateFilePath()
	if err != nil {
		return err
	}

	if err = os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	// Create a simple map for expansion state
	expansionState := make(map[string]bool)

	var collectExpansionState func(collections *[]Collection, prefix string)
	collectExpansionState = func(collections *[]Collection, prefix string) {
		for _, col := range *collections {
			fullName := prefix + col.Name
			expansionState[fullName] = col.Expanded
			if len(col.Collections) > 0 {
				collectExpansionState(&col.Collections, fullName+"/")
			}
		}
	}

	collectExpansionState(collections, "")

	data, err := yaml.Marshal(expansionState)
	if err != nil {
		return err
	}

	return writeFileAtomic(path, data, 0o644)
}

// LoadExpansionState loads the expansion state and applies it to collections
func LoadExpansionState(collections *[]Collection) error {
	path, err := getExpansionStateFilePath()
	if err != nil {
		return err
	}

	if _, err = os.Stat(path); os.IsNotExist(err) {
		// No expansion state file exists yet, that's fine
		return nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	var expansionState map[string]bool
	if err := yaml.Unmarshal(data, &expansionState); err != nil {
		return err
	}

	var applyExpansionState func(collections *[]Collection, prefix string)
	applyExpansionState = func(collections *[]Collection, prefix string) {
		for i := range *collections {
			fullName := prefix + (*collections)[i].Name
			if expanded, exists := expansionState[fullName]; exists {
				(*collections)[i].Expanded = expanded
			}
			if len((*collections)[i].Collections) > 0 {
				applyExpansionState(&(*collections)[i].Collections, fullName+"/")
			}
		}
	}

	applyExpansionState(collections, "")
	return nil
}

// DeleteWorkspace deletes a workspace (with safety checks)
func DeleteWorkspace(name string) error {
	if name == "" {
		return fmt.Errorf("workspace name cannot be empty")
	}

	manager, err := LoadWorkspaceManager()
	if err != nil {
		return err
	}

	// Don't allow deleting the last workspace
	if len(manager.Workspaces) <= 1 {
		return fmt.Errorf("cannot delete the last workspace")
	}

	// Find the workspace
	workspaceIndex := -1
	for i, ws := range manager.Workspaces {
		if ws.Name == name {
			workspaceIndex = i
			break
		}
	}

	if workspaceIndex == -1 {
		return fmt.Errorf("workspace %s not found", name)
	}

	// Don't allow deleting the current workspace
	if manager.CurrentWorkspace == name {
		return fmt.Errorf("cannot delete the current workspace, switch to another workspace first")
	}

	// Remove from manager
	manager.Workspaces = append(manager.Workspaces[:workspaceIndex], manager.Workspaces[workspaceIndex+1:]...)

	// Save manager
	if err := SaveWorkspaceManager(manager); err != nil {
		return err
	}

	// Remove the workspace directory
	workspaceDir := getWorkspaceDir(name)
	if err := os.RemoveAll(workspaceDir); err != nil {
		return fmt.Errorf("failed to remove workspace directory: %w", err)
	}

	return nil
}

// DuplicateWorkspace creates a copy of an existing workspace
func DuplicateWorkspace(sourceName, targetName string) (*Workspace, error) {
	if sourceName == "" || targetName == "" {
		return nil, fmt.Errorf("workspace names cannot be empty")
	}

	if sourceName == targetName {
		return nil, fmt.Errorf("target name must be different from source name")
	}

	manager, err := LoadWorkspaceManager()
	if err != nil {
		return nil, err
	}

	// Check if target name already exists
	for _, ws := range manager.Workspaces {
		if ws.Name == targetName {
			return nil, fmt.Errorf("workspace %s already exists", targetName)
		}
	}

	var sourceMetadata *WorkspaceMetadata
	for _, ws := range manager.Workspaces {
		if ws.Name == sourceName {
			sourceMetadata = &ws
			break
		}
	}

	if sourceMetadata == nil {
		return nil, fmt.Errorf("source workspace %s not found", sourceName)
	}

	sourceWorkspace, err := LoadWorkspaceByName(sourceName)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	duplicateWorkspace := &Workspace{
		Name:                targetName,
		Description:         fmt.Sprintf("Copy of %s", sourceMetadata.Description),
		Collections:         make([]Collection, len(sourceWorkspace.Collections)),
		Environments:        make([]Environment, len(sourceWorkspace.Environments)),
		SelectedEnvironment: sourceWorkspace.SelectedEnvironment,
		CreatedAt:           now,
		UpdatedAt:           now,
	}

	for i, col := range sourceWorkspace.Collections {
		duplicateWorkspace.Collections[i] = Collection{
			Name:     col.Name,
			Requests: make([]Request, len(col.Requests)),
			Expanded: col.Expanded,
		}
		copy(duplicateWorkspace.Collections[i].Requests, col.Requests)
	}

	for i, env := range sourceWorkspace.Environments {
		duplicateWorkspace.Environments[i] = Environment{
			Name:      env.Name,
			Base:      env.Base,
			Variables: make(map[string]string),
		}
		for k, v := range env.Variables {
			duplicateWorkspace.Environments[i].Variables[k] = v
		}
	}

	manager.Workspaces = append(manager.Workspaces, WorkspaceMetadata{
		Name:        duplicateWorkspace.Name,
		Description: duplicateWorkspace.Description,
		CreatedAt:   duplicateWorkspace.CreatedAt,
		UpdatedAt:   duplicateWorkspace.UpdatedAt,
	})

	// Save manager
	if err := SaveWorkspaceManager(manager); err != nil {
		return nil, err
	}

	// Save workspace data
	if err := SaveWorkspace(duplicateWorkspace); err != nil {
		return nil, err
	}

	return duplicateWorkspace, nil
}

func CreateWorkspace(name string) (*Workspace, error) {
	if name == "" {
		return nil, fmt.Errorf("workspace name cannot be empty")
	}

	manager, err := LoadWorkspaceManager()
	if err != nil {
		return nil, err
	}

	// Check if workspace already exists
	for _, ws := range manager.Workspaces {
		if ws.Name == name {
			return nil, fmt.Errorf("workspace %s already exists", name)
		}
	}

	now := time.Now()
	newWorkspace := &Workspace{
		Name:                name,
		Description:         "",
		CookieJar:           CookieJar{Cookies: []Cookie{}},
		CreatedAt:           now,
		UpdatedAt:           now,
		SelectedEnvironment: "",
		Collections: []Collection{
			{
				Name: "Example Requests",
				Requests: []Request{
					{
						Name:        "Health Check",
						Method:      http.MethodGet,
						URL:         "https://httpbin.org/status/200",
						ContentType: "JSON",
					},
					{
						Name:        "Echo",
						Method:      http.MethodPost,
						URL:         "https://httpbin.org/post",
						Body:        `{"message": "Hello World"}`,
						ContentType: "JSON",
					},
				},
			},
		},
		Environments: []Environment{
			{
				Name: "Base",
				Variables: map[string]string{
					"base_url": "https://api.example.com",
				},
			},
		},
	}

	manager.Workspaces = append(manager.Workspaces, WorkspaceMetadata{
		Name:        newWorkspace.Name,
		Description: newWorkspace.Description,
		CreatedAt:   newWorkspace.CreatedAt,
		UpdatedAt:   newWorkspace.UpdatedAt,
	})

	// Save manager
	if err := SaveWorkspaceManager(manager); err != nil {
		return nil, err
	}

	// Save workspace data
	if err := SaveWorkspace(newWorkspace); err != nil {
		return nil, err
	}

	return newWorkspace, nil
}

func SwitchWorkspace(name string) error {
	manager, err := LoadWorkspaceManager()
	if err != nil {
		return err
	}

	found := false
	for _, ws := range manager.Workspaces {
		if ws.Name == name {
			found = true
			break
		}
	}

	if !found {
		return fmt.Errorf("workspace %s not found", name)
	}

	manager.CurrentWorkspace = name

	if err := SaveWorkspaceManager(manager); err != nil {
		return err
	}

	return nil
}

// ListWorkspaces returns a list of all workspace names
func ListWorkspaces() ([]string, error) {
	manager, err := LoadWorkspaceManager()
	if err != nil {
		return nil, err
	}

	names := make([]string, len(manager.Workspaces))
	for i, ws := range manager.Workspaces {
		names[i] = ws.Name
	}

	return names, nil
}

// RenameWorkspace renames a workspace
func RenameWorkspace(oldName, newName string) error {
	if oldName == "" || newName == "" {
		return fmt.Errorf("workspace names cannot be empty")
	}

	if oldName == newName {
		return fmt.Errorf("new name must be different from current name")
	}

	manager, err := LoadWorkspaceManager()
	if err != nil {
		return err
	}

	// Check if new name already exists
	for _, ws := range manager.Workspaces {
		if ws.Name == newName {
			return fmt.Errorf("workspace %s already exists", newName)
		}
	}

	// Find and update the workspace
	found := false
	for i, ws := range manager.Workspaces {
		if ws.Name == oldName {
			manager.Workspaces[i].Name = newName
			manager.Workspaces[i].UpdatedAt = time.Now()
			found = true
			break
		}
	}

	if !found {
		return fmt.Errorf("workspace %s not found", oldName)
	}

	// Update current workspace if it was renamed
	if manager.CurrentWorkspace == oldName {
		manager.CurrentWorkspace = newName
	}

	// Save manager
	if err := SaveWorkspaceManager(manager); err != nil {
		return err
	}

	// Load the workspace and update its internal Name to match the new name
	workspacePath := filepath.Join(getWorkspaceDir(oldName), "workspace.yaml")
	var ws Workspace
	if data, err := os.ReadFile(workspacePath); err == nil {
		if err := yaml.Unmarshal(data, &ws); err == nil {
			ws.Name = newName
			ws.UpdatedAt = time.Now()
			updatedData, err := yaml.Marshal(&ws)
			if err == nil {
				os.WriteFile(workspacePath, updatedData, 0o644)
			}
		}
	}

	// Rename the workspace directory
	oldDir := getWorkspaceDir(oldName)
	newDir := getWorkspaceDir(newName)

	if err := os.Rename(oldDir, newDir); err != nil {
		return fmt.Errorf("failed to rename workspace directory: %w", err)
	}

	return nil
}
