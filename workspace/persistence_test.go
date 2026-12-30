package workspace

import (
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/petitorium/petitorium/config"
)

// useTempAppDir points the package's data directory at a fresh temp dir for the
// duration of the test so persistence tests never touch real user data.
func useTempAppDir(t *testing.T) {
	t.Helper()
	old := config.AppDir
	config.AppDir = t.TempDir()
	t.Cleanup(func() { config.AppDir = old })
}

func TestSaveAndLoadRequestFiles(t *testing.T) {
	useTempAppDir(t)

	ws := &Workspace{
		Name: "RoundTrip",
		Collections: []Collection{
			{
				ID:   "col-a",
				Name: "Root",
				Requests: []Request{
					{ID: "req-1", Name: "One", Method: http.MethodGet, URL: "https://example.com/1", ContentType: "JSON"},
					{ID: "req-2", Name: "Two", Method: http.MethodPost, URL: "https://example.com/2", ContentType: "JSON"},
				},
				Collections: []Collection{
					{
						ID:   "col-b",
						Name: "Nested",
						Requests: []Request{
							{ID: "req-3", Name: "Three", Method: http.MethodPut, URL: "https://example.com/3", ContentType: "JSON"},
						},
					},
				},
			},
		},
		Environments: createDefaultEnvironments(),
		Git: GitConfig{
			RemoteURL: "https://github.com/user/repo.git",
			Branch:    "main",
			AutoSync:  true,
		},
	}

	if err := SaveWorkspace(ws); err != nil {
		t.Fatalf("SaveWorkspace: %v", err)
	}

	dir := getWorkspaceDir("RoundTrip")

	for _, id := range []string{"req-1", "req-2", "req-3"} {
		if _, err := os.Stat(filepath.Join(dir, "requests", id+".yaml")); err != nil {
			t.Fatalf("expected requests/%s.yaml: %v", id, err)
		}
	}

	indexData, err := os.ReadFile(filepath.Join(dir, "collections.yaml"))
	if err != nil {
		t.Fatalf("read collections.yaml: %v", err)
	}
	if strings.Contains(string(indexData), "url:") {
		t.Fatalf("collections.yaml must not embed request contents, got:\n%s", indexData)
	}
	if !strings.Contains(string(indexData), "request_ids:") {
		t.Fatalf("collections.yaml should contain request_ids, got:\n%s", indexData)
	}

	wsData, err := os.ReadFile(filepath.Join(dir, "workspace.yaml"))
	if err != nil {
		t.Fatalf("read workspace.yaml: %v", err)
	}
	if strings.Contains(string(wsData), "collections:") {
		t.Fatalf("workspace.yaml must not embed collections, got:\n%s", wsData)
	}

	loaded, err := LoadWorkspaceByName("RoundTrip")
	if err != nil {
		t.Fatalf("LoadWorkspaceByName: %v", err)
	}

	if !reflect.DeepEqual(loaded.Collections, ws.Collections) {
		t.Fatalf("collections round-trip mismatch:\n got %+v\nwant %+v", loaded.Collections, ws.Collections)
	}
	if !reflect.DeepEqual(loaded.Git, ws.Git) {
		t.Fatalf("git config round-trip mismatch:\n got %+v\nwant %+v", loaded.Git, ws.Git)
	}
}

func TestSaveRequestOnlyWritesRequestFile(t *testing.T) {
	useTempAppDir(t)

	ws := &Workspace{
		Name: "Granular",
		Collections: []Collection{
			{
				ID:   "col-a",
				Name: "Root",
				Requests: []Request{
					{ID: "req-1", Name: "One", Method: http.MethodGet, URL: "https://example.com/1", ContentType: "JSON"},
				},
			},
		},
		Environments: createDefaultEnvironments(),
	}
	if err := SaveWorkspace(ws); err != nil {
		t.Fatalf("SaveWorkspace: %v", err)
	}

	dir := getWorkspaceDir("Granular")
	collectionsPath := filepath.Join(dir, "collections.yaml")
	workspacePath := filepath.Join(dir, "workspace.yaml")

	collectionsBefore, _ := os.ReadFile(collectionsPath)
	workspaceBefore, _ := os.ReadFile(workspacePath)

	req := FindRequestByID(&ws.Collections, "req-1")
	if req == nil {
		t.Fatal("request not found")
	}
	req.URL = "https://example.com/changed"

	if err := SaveRequest(ws, "req-1"); err != nil {
		t.Fatalf("SaveRequest: %v", err)
	}

	collectionsAfter, _ := os.ReadFile(collectionsPath)
	workspaceAfter, _ := os.ReadFile(workspacePath)

	if !reflect.DeepEqual(collectionsAfter, collectionsBefore) {
		t.Fatal("SaveRequest changed collections.yaml")
	}
	if !reflect.DeepEqual(workspaceAfter, workspaceBefore) {
		t.Fatal("SaveRequest changed workspace.yaml")
	}

	reqData, err := os.ReadFile(filepath.Join(dir, "requests", "req-1.yaml"))
	if err != nil {
		t.Fatalf("read request file: %v", err)
	}
	if !strings.Contains(string(reqData), "https://example.com/changed") {
		t.Fatalf("request file did not contain updated URL:\n%s", reqData)
	}
}

func TestSaveWorkspaceRemovesOrphanedRequestFiles(t *testing.T) {
	useTempAppDir(t)

	ws := &Workspace{
		Name: "Orphans",
		Collections: []Collection{
			{
				ID:   "col-a",
				Name: "Root",
				Requests: []Request{
					{ID: "req-1", Name: "One", Method: http.MethodGet, URL: "https://example.com/1", ContentType: "JSON"},
					{ID: "req-2", Name: "Two", Method: http.MethodGet, URL: "https://example.com/2", ContentType: "JSON"},
				},
			},
		},
		Environments: createDefaultEnvironments(),
	}
	if err := SaveWorkspace(ws); err != nil {
		t.Fatalf("SaveWorkspace: %v", err)
	}
	dir := getWorkspaceDir("Orphans")

	if !RemoveRequestByID(ws, "req-2") {
		t.Fatal("RemoveRequestByID returned false")
	}
	if err := SaveWorkspace(ws); err != nil {
		t.Fatalf("SaveWorkspace after remove: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "requests", "req-2.yaml")); !os.IsNotExist(err) {
		t.Fatalf("orphaned request file still exists (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "requests", "req-1.yaml")); err != nil {
		t.Fatalf("live request file missing: %v", err)
	}
}

func TestLegacyWorkspaceMigration(t *testing.T) {
	useTempAppDir(t)

	dir := getWorkspaceDir("Legacy")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	legacyCollections := []Collection{
		{
			ID:   "col-a",
			Name: "Root",
			Requests: []Request{
				{ID: "req-1", Name: "One", Method: http.MethodGet, URL: "https://example.com/1", ContentType: "JSON"},
			},
		},
	}
	collectionsData, err := yaml.Marshal(legacyCollections)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "collections.yaml"), collectionsData, 0o644); err != nil {
		t.Fatal(err)
	}

	legacyWS := map[string]interface{}{
		"name":         "Legacy",
		"description":  "legacy",
		"collections":  legacyCollections,
		"environments": createDefaultEnvironments(),
	}
	wsData, err := yaml.Marshal(legacyWS)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "workspace.yaml"), wsData, 0o644); err != nil {
		t.Fatal(err)
	}

	ws, err := LoadWorkspaceByName("Legacy")
	if err != nil {
		t.Fatalf("LoadWorkspaceByName: %v", err)
	}
	if len(ws.Collections) != 1 || len(ws.Collections[0].Requests) != 1 {
		t.Fatalf("unexpected collections after migration: %+v", ws.Collections)
	}

	if _, err := os.Stat(filepath.Join(dir, "requests", "req-1.yaml")); err != nil {
		t.Fatalf("expected requests/req-1.yaml after migration: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "collections.yaml.backup")); err != nil {
		t.Fatalf("expected collections.yaml.backup: %v", err)
	}

	if _, err := LoadWorkspaceByName("Legacy"); err != nil {
		t.Fatalf("second load after migration: %v", err)
	}
}
