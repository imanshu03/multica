package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

func localRepoListRequest() *http.Request {
	req := newRequest("GET", "/api/workspaces/"+testWorkspaceID+"/local-repositories", nil)
	return withURLParam(req, "id", testWorkspaceID)
}

func localRepoCreateRequest(body any) *http.Request {
	req := newRequest("POST", "/api/workspaces/"+testWorkspaceID+"/local-repositories", body)
	return withURLParam(req, "id", testWorkspaceID)
}

func localRepoItemRequest(method, repoID string, body any) *http.Request {
	req := newRequest(method, "/api/workspaces/"+testWorkspaceID+"/local-repositories/"+repoID, body)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", testWorkspaceID)
	rctx.URLParams.Add("repoId", repoID)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
}

func listLocalRepos(t *testing.T) []WorkspaceLocalRepositoryResponse {
	t.Helper()
	w := httptest.NewRecorder()
	testHandler.ListWorkspaceLocalRepositories(w, localRepoListRequest())
	if w.Code != http.StatusOK {
		t.Fatalf("List: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var listed struct {
		Repositories []WorkspaceLocalRepositoryResponse `json:"repositories"`
	}
	if err := json.NewDecoder(w.Body).Decode(&listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	return listed.Repositories
}

func findLocalRepo(repos []WorkspaceLocalRepositoryResponse, id string) *WorkspaceLocalRepositoryResponse {
	for i := range repos {
		if repos[i].ID == id {
			return &repos[i]
		}
	}
	return nil
}

func cleanupLocalRepos(t *testing.T, daemonID string) {
	t.Helper()
	t.Cleanup(func() {
		testPool.Exec(context.Background(),
			`DELETE FROM workspace_local_repository WHERE workspace_id = $1 AND daemon_id = $2`,
			testWorkspaceID, daemonID)
	})
}

func TestWorkspaceLocalRepositoryLifecycle(t *testing.T) {
	const daemonID = "daemon-repo-lifecycle"
	seedDaemonRuntime(t, daemonID, testUserID, "claude")
	cleanupLocalRepos(t, daemonID)

	// Create. The name is omitted, so the server derives it from the path.
	w := httptest.NewRecorder()
	testHandler.CreateWorkspaceLocalRepository(w, localRepoCreateRequest(map[string]any{
		"daemon_id":  daemonID,
		"local_path": "/Users/tester/code/multica",
	}))
	if w.Code != http.StatusCreated {
		t.Fatalf("Create: expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var created WorkspaceLocalRepositoryResponse
	if err := json.NewDecoder(w.Body).Decode(&created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if created.Name != "multica" {
		t.Fatalf("Name = %q, want the path's last segment %q", created.Name, "multica")
	}
	if created.CanManage != true {
		t.Fatal("the creator owns the machine, so can_manage must be true")
	}

	// The row appears in the workspace catalogue.
	if found := findLocalRepo(listLocalRepos(t), created.ID); found == nil {
		t.Fatal("created repository missing from the list")
	}

	// Rename.
	w = httptest.NewRecorder()
	testHandler.RenameWorkspaceLocalRepository(w, localRepoItemRequest("PATCH", created.ID, map[string]any{
		"name": "Multica monorepo",
	}))
	if w.Code != http.StatusOK {
		t.Fatalf("Rename: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	renamed := findLocalRepo(listLocalRepos(t), created.ID)
	if renamed == nil || renamed.Name != "Multica monorepo" {
		t.Fatalf("rename did not stick: %+v", renamed)
	}
	if renamed.LocalPath != "/Users/tester/code/multica" {
		t.Fatalf("rename changed the path to %q", renamed.LocalPath)
	}

	// Delete.
	w = httptest.NewRecorder()
	testHandler.DeleteWorkspaceLocalRepository(w, localRepoItemRequest("DELETE", created.ID, nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("Delete: expected 204, got %d: %s", w.Code, w.Body.String())
	}
	if found := findLocalRepo(listLocalRepos(t), created.ID); found != nil {
		t.Fatal("repository still listed after delete")
	}
}

// Re-adding the same folder must move/rename it rather than stack a duplicate
// the project picker would show twice.
func TestWorkspaceLocalRepositoryReAddIsIdempotent(t *testing.T) {
	const daemonID = "daemon-repo-idempotent"
	seedDaemonRuntime(t, daemonID, testUserID, "claude")
	cleanupLocalRepos(t, daemonID)

	create := func(name string) WorkspaceLocalRepositoryResponse {
		t.Helper()
		w := httptest.NewRecorder()
		testHandler.CreateWorkspaceLocalRepository(w, localRepoCreateRequest(map[string]any{
			"daemon_id":  daemonID,
			"local_path": "/Users/tester/code/app",
			"name":       name,
		}))
		if w.Code != http.StatusCreated {
			t.Fatalf("Create: expected 201, got %d: %s", w.Code, w.Body.String())
		}
		var resp WorkspaceLocalRepositoryResponse
		if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
			t.Fatalf("decode create: %v", err)
		}
		return resp
	}

	first := create("App")
	second := create("App renamed")
	if first.ID != second.ID {
		t.Fatalf("re-adding the same path created a second row (%s vs %s)", first.ID, second.ID)
	}
	if second.Name != "App renamed" {
		t.Fatalf("Name = %q, want the re-add to rename in place", second.Name)
	}

	var count int
	if err := testPool.QueryRow(context.Background(),
		`SELECT count(*) FROM workspace_local_repository WHERE workspace_id = $1 AND daemon_id = $2`,
		testWorkspaceID, daemonID).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if count != 1 {
		t.Fatalf("row count = %d, want exactly 1", count)
	}
}

func TestWorkspaceLocalRepositoryRejectsBadInput(t *testing.T) {
	const daemonID = "daemon-repo-badinput"
	seedDaemonRuntime(t, daemonID, testUserID, "claude")
	cleanupLocalRepos(t, daemonID)

	for _, tc := range []struct {
		name string
		body map[string]any
		want int
	}{
		{"relative path", map[string]any{"daemon_id": daemonID, "local_path": "relative/path"}, http.StatusBadRequest},
		{"empty path", map[string]any{"daemon_id": daemonID, "local_path": "   "}, http.StatusBadRequest},
		{"missing daemon", map[string]any{"local_path": "/Users/tester/x"}, http.StatusBadRequest},
		{"unknown daemon", map[string]any{"daemon_id": "nope", "local_path": "/Users/tester/x"}, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			testHandler.CreateWorkspaceLocalRepository(w, localRepoCreateRequest(tc.body))
			if w.Code != tc.want {
				t.Fatalf("expected %d, got %d: %s", tc.want, w.Code, w.Body.String())
			}
		})
	}
}

// A local path belongs to one person's machine: an admin must not be able to
// register or edit paths on a teammate's computer, since the daemon later runs
// agent CLIs with write access inside them.
func TestWorkspaceLocalRepositoryForeignDaemonIsReadOnly(t *testing.T) {
	ctx := context.Background()
	var otherUserID string
	if err := testPool.QueryRow(ctx, `
		INSERT INTO "user" (email, name) VALUES ($1, $2) RETURNING id
	`, "foreign-local-repo@example.com", "Foreign Owner").Scan(&otherUserID); err != nil {
		t.Fatalf("seed other user: %v", err)
	}
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `DELETE FROM "user" WHERE id = $1`, otherUserID)
	})

	const daemonID = "daemon-repo-foreign"
	seedDaemonRuntime(t, daemonID, otherUserID, "claude")
	cleanupLocalRepos(t, daemonID)

	// Writing onto their machine is refused.
	w := httptest.NewRecorder()
	testHandler.CreateWorkspaceLocalRepository(w, localRepoCreateRequest(map[string]any{
		"daemon_id":  daemonID,
		"local_path": "/Users/victim/private",
	}))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 writing to a foreign machine, got %d: %s", w.Code, w.Body.String())
	}

	// A row that already exists on their machine is still visible to the
	// workspace (it is a catalogue projects attach from) but not manageable.
	var repoID string
	if err := testPool.QueryRow(ctx, `
		INSERT INTO workspace_local_repository (workspace_id, daemon_id, local_path, name, created_by)
		VALUES ($1, $2, $3, $4, $5) RETURNING id
	`, testWorkspaceID, daemonID, "/home/them/src", "Their repo", otherUserID).Scan(&repoID); err != nil {
		t.Fatalf("seed foreign repository: %v", err)
	}

	listed := findLocalRepo(listLocalRepos(t), repoID)
	if listed == nil {
		t.Fatal("workspace-wide catalogue should list a teammate's repository")
	}
	if listed.CanManage != false {
		t.Fatal("can_manage must be false for a machine the caller does not own")
	}

	w = httptest.NewRecorder()
	testHandler.DeleteWorkspaceLocalRepository(w, localRepoItemRequest("DELETE", repoID, nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 deleting a foreign machine's entry, got %d: %s", w.Code, w.Body.String())
	}
}

// The server cannot know the daemon's OS, so the default name has to cope with
// both separators.
func TestLocalPathBaseName(t *testing.T) {
	tests := []struct{ path, want string }{
		{"/Users/me/code/multica", "multica"},
		{"/Users/me/code/multica/", "multica"},
		{`C:\src\app`, "app"},
		{`C:\src\app\`, "app"},
		{"/single", "single"},
		{"  /Users/me/spaced  ", "spaced"},
		{"/", ""},
		{"", ""},
	}
	for _, tc := range tests {
		if got := localPathBaseName(tc.path); got != tc.want {
			t.Errorf("localPathBaseName(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}
