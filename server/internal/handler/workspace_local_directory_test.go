package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// seedDaemonRuntime inserts a runtime with a daemon_id owned by the given
// user. The shared fixture runtime has a NULL daemon_id, and every workspace
// local directory endpoint keys on daemon_id, so these tests need their own.
//
// provider is explicit because the schema carries a UNIQUE on (workspace,
// daemon, provider) — one machine hosts one runtime per CLI. Seeding two
// runtimes on one daemon therefore means seeding two providers.
func seedDaemonRuntime(t *testing.T, daemonID, ownerID, provider string) {
	t.Helper()
	ctx := context.Background()
	var runtimeID string
	if err := testPool.QueryRow(ctx, `
		INSERT INTO agent_runtime (
			workspace_id, daemon_id, name, runtime_mode, provider, status,
			device_info, metadata, owner_id, last_seen_at
		)
		VALUES ($1, $2, $3, 'local', $4, 'online', 'test device', '{}'::jsonb, $5, now())
		RETURNING id
	`, testWorkspaceID, daemonID, "Runtime "+daemonID+" "+provider, provider, ownerID).Scan(&runtimeID); err != nil {
		t.Fatalf("seed runtime for daemon %s (%s): %v", daemonID, provider, err)
	}
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `DELETE FROM agent_runtime WHERE id = $1`, runtimeID)
		testPool.Exec(context.Background(),
			`DELETE FROM workspace_local_directory WHERE workspace_id = $1 AND daemon_id = $2`,
			testWorkspaceID, daemonID)
	})
}

func localDirRequest(method, daemonID string, body any) *http.Request {
	req := newRequest(method, "/api/workspaces/"+testWorkspaceID+"/local-directories/"+daemonID, body)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", testWorkspaceID)
	rctx.URLParams.Add("daemonId", daemonID)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
}

func listLocalDirRequest() *http.Request {
	req := newRequest("GET", "/api/workspaces/"+testWorkspaceID+"/local-directories", nil)
	return withURLParam(req, "id", testWorkspaceID)
}

func TestWorkspaceLocalDirectoryLifecycle(t *testing.T) {
	const daemonID = "daemon-lifecycle"
	seedDaemonRuntime(t, daemonID, testUserID, "claude")

	// The machine shows up with no folder configured yet.
	w := httptest.NewRecorder()
	testHandler.ListWorkspaceLocalDirectories(w, listLocalDirRequest())
	if w.Code != http.StatusOK {
		t.Fatalf("List: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var listed struct {
		Machines []WorkspaceLocalDirectoryMachineResponse `json:"machines"`
	}
	if err := json.NewDecoder(w.Body).Decode(&listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	found := machineByDaemon(listed.Machines, daemonID)
	if found == nil {
		t.Fatalf("machine %q missing from list: %+v", daemonID, listed.Machines)
	}
	if found.Directory != nil {
		t.Fatalf("expected no folder before one is set, got %+v", found.Directory)
	}

	// Set one.
	w = httptest.NewRecorder()
	testHandler.UpsertWorkspaceLocalDirectory(w, localDirRequest("PUT", daemonID, map[string]any{
		"local_path": "/Users/tester/code/app",
	}))
	if w.Code != http.StatusOK {
		t.Fatalf("Upsert: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var saved WorkspaceLocalDirectoryResponse
	if err := json.NewDecoder(w.Body).Decode(&saved); err != nil {
		t.Fatalf("decode upsert: %v", err)
	}
	if saved.LocalPath != "/Users/tester/code/app" || saved.DaemonID != daemonID {
		t.Fatalf("saved = %+v, want the submitted path scoped to %q", saved, daemonID)
	}

	// Re-registering the same machine moves it rather than stacking a second
	// row the daemon would have to choose between.
	w = httptest.NewRecorder()
	testHandler.UpsertWorkspaceLocalDirectory(w, localDirRequest("PUT", daemonID, map[string]any{
		"local_path": "/Users/tester/code/other",
	}))
	if w.Code != http.StatusOK {
		t.Fatalf("Upsert (move): expected 200, got %d: %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	testHandler.ListWorkspaceLocalDirectories(w, listLocalDirRequest())
	listed.Machines = nil
	if err := json.NewDecoder(w.Body).Decode(&listed); err != nil {
		t.Fatalf("decode list after move: %v", err)
	}
	found = machineByDaemon(listed.Machines, daemonID)
	if found == nil || found.Directory == nil {
		t.Fatalf("machine lost its folder after move: %+v", listed.Machines)
	}
	if found.Directory.LocalPath != "/Users/tester/code/other" {
		t.Fatalf("LocalPath = %q, want the moved path", found.Directory.LocalPath)
	}
	if count := countLocalDirRows(t, daemonID); count != 1 {
		t.Fatalf("row count for daemon = %d, want exactly 1", count)
	}

	// Clearing returns the machine to the managed per-task workdir.
	w = httptest.NewRecorder()
	testHandler.DeleteWorkspaceLocalDirectory(w, localDirRequest("DELETE", daemonID, nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("Delete: expected 204, got %d: %s", w.Code, w.Body.String())
	}
	if count := countLocalDirRows(t, daemonID); count != 0 {
		t.Fatalf("row count after delete = %d, want 0", count)
	}
}

// A path the daemon could never resolve must be refused at the boundary, not
// stored and discovered later as a failed agent run.
func TestWorkspaceLocalDirectoryRejectsBadPaths(t *testing.T) {
	const daemonID = "daemon-badpath"
	seedDaemonRuntime(t, daemonID, testUserID, "claude")

	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"relative", map[string]any{"local_path": "relative/path"}},
		{"empty", map[string]any{"local_path": "   "}},
		{"missing", map[string]any{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			testHandler.UpsertWorkspaceLocalDirectory(w, localDirRequest("PUT", daemonID, tc.body))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
			}
		})
	}

	if count := countLocalDirRows(t, daemonID); count != 0 {
		t.Fatalf("a rejected path was persisted (%d rows)", count)
	}
}

// Writing a path onto a daemon the caller does not own would turn a workspace
// membership into filesystem reach on somebody else's computer.
func TestWorkspaceLocalDirectoryRejectsForeignDaemon(t *testing.T) {
	ctx := context.Background()
	var otherUserID string
	if err := testPool.QueryRow(ctx, `
		INSERT INTO "user" (email, name) VALUES ($1, $2) RETURNING id
	`, "foreign-daemon-owner@example.com", "Foreign Owner").Scan(&otherUserID); err != nil {
		t.Fatalf("seed other user: %v", err)
	}
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `DELETE FROM "user" WHERE id = $1`, otherUserID)
	})

	const daemonID = "daemon-someone-else"
	seedDaemonRuntime(t, daemonID, otherUserID, "claude")

	w := httptest.NewRecorder()
	testHandler.UpsertWorkspaceLocalDirectory(w, localDirRequest("PUT", daemonID, map[string]any{
		"local_path": "/Users/victim/private",
	}))
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for a daemon the caller does not own, got %d: %s", w.Code, w.Body.String())
	}
	if count := countLocalDirRows(t, daemonID); count != 0 {
		t.Fatalf("wrote a folder onto a foreign daemon (%d rows)", count)
	}

	// The same daemon must also stay out of the caller's listing.
	w = httptest.NewRecorder()
	testHandler.ListWorkspaceLocalDirectories(w, listLocalDirRequest())
	var listed struct {
		Machines []WorkspaceLocalDirectoryMachineResponse `json:"machines"`
	}
	if err := json.NewDecoder(w.Body).Decode(&listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if machineByDaemon(listed.Machines, daemonID) != nil {
		t.Fatalf("another member's machine leaked into the listing: %+v", listed.Machines)
	}
}

// One machine hosts one runtime per provider; the folder is keyed by machine,
// so the listing must not repeat it once per CLI.
func TestWorkspaceLocalDirectoryCollapsesRuntimesPerMachine(t *testing.T) {
	const daemonID = "daemon-multi-provider"
	seedDaemonRuntime(t, daemonID, testUserID, "claude")
	seedDaemonRuntime(t, daemonID, testUserID, "codex")

	w := httptest.NewRecorder()
	testHandler.ListWorkspaceLocalDirectories(w, listLocalDirRequest())
	var listed struct {
		Machines []WorkspaceLocalDirectoryMachineResponse `json:"machines"`
	}
	if err := json.NewDecoder(w.Body).Decode(&listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	seen := 0
	for _, m := range listed.Machines {
		if m.DaemonID == daemonID {
			seen++
		}
	}
	if seen != 1 {
		t.Fatalf("machine appeared %d times, want 1", seen)
	}
}

func machineByDaemon(machines []WorkspaceLocalDirectoryMachineResponse, daemonID string) *WorkspaceLocalDirectoryMachineResponse {
	for i := range machines {
		if machines[i].DaemonID == daemonID {
			return &machines[i]
		}
	}
	return nil
}

func countLocalDirRows(t *testing.T, daemonID string) int {
	t.Helper()
	var count int
	if err := testPool.QueryRow(context.Background(),
		`SELECT count(*) FROM workspace_local_directory WHERE workspace_id = $1 AND daemon_id = $2`,
		testWorkspaceID, daemonID).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return count
}

// The folder is keyed by machine, so the row must name the computer — not
// whichever CLI happens to be registered on it first. Rendering "Claude
// (mac.local)" here is what made the settings list read as a provider list.
func TestMachineDisplayName(t *testing.T) {
	runtime := func(name, customName, deviceInfo string) db.AgentRuntime {
		rt := db.AgentRuntime{Name: name, DeviceInfo: deviceInfo}
		if customName != "" {
			rt.CustomName = pgtype.Text{String: customName, Valid: true}
		}
		return rt
	}

	tests := []struct {
		name     string
		runtimes []db.AgentRuntime
		want     string
	}{
		{
			name: "hostname is taken from the provider-qualified name",
			runtimes: []db.AgentRuntime{
				runtime("Claude (Imanshus-M4.local)", "", "Imanshus-M4.local · 2.1.229 (Claude Code)"),
				runtime("Codex (Imanshus-M4.local)", "", "Imanshus-M4.local · codex-cli 0.147.0"),
			},
			want: "Imanshus-M4.local",
		},
		{
			name: "a machine-level rename wins",
			runtimes: []db.AgentRuntime{
				runtime("Claude (mac.local)", "Work laptop", "mac.local · 2.1.229"),
				runtime("Codex (mac.local)", "Work laptop", "mac.local · codex"),
			},
			want: "Work laptop",
		},
		{
			// A single CLI renamed on its own describes that CLI, not the box.
			name: "a per-runtime rename does not become the machine name",
			runtimes: []db.AgentRuntime{
				runtime("Claude (mac.local)", "My Claude", "mac.local · 2.1.229"),
				runtime("Codex (mac.local)", "", "mac.local · codex"),
			},
			want: "mac.local",
		},
		{
			name:     "device_info host is the fallback",
			runtimes: []db.AgentRuntime{runtime("some-runtime", "", "mac.local · 2.1.229 (Claude Code)")},
			want:     "mac.local",
		},
		{
			name:     "device_info without a separator is used whole",
			runtimes: []db.AgentRuntime{runtime("some-runtime", "", "plain-device")},
			want:     "plain-device",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := machineDisplayName(tc.runtimes); got != tc.want {
				t.Fatalf("machineDisplayName = %q, want %q", got, tc.want)
			}
		})
	}
}
