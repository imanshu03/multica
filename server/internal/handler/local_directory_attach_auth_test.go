package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Attaching a local_directory names a machine and an absolute path on it, and
// that machine will later run agent CLIs with write access inside the folder.
// daemon_id is visible to every workspace member through the runtimes API, so
// the attach path has to authorize the machine — shape validation is not
// permission.
func TestAttachLocalDirectoryAuthorization(t *testing.T) {
	ctx := context.Background()

	var otherUserID string
	if err := testPool.QueryRow(ctx, `
		INSERT INTO "user" (email, name) VALUES ($1, $2) RETURNING id
	`, "attach-auth-owner@example.com", "Other Owner").Scan(&otherUserID); err != nil {
		t.Fatalf("seed other user: %v", err)
	}
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `DELETE FROM "user" WHERE id = $1`, otherUserID)
	})

	const foreignDaemon = "daemon-attach-foreign"
	const ownDaemon = "daemon-attach-own"
	seedDaemonRuntime(t, foreignDaemon, otherUserID, "claude")
	seedDaemonRuntime(t, ownDaemon, testUserID, "claude")
	cleanupLocalRepos(t, foreignDaemon)

	newProject := func(title string) ProjectResponse {
		t.Helper()
		w := httptest.NewRecorder()
		testHandler.CreateProject(w, newRequest("POST", "/api/projects?workspace_id="+testWorkspaceID, map[string]any{
			"title": title,
		}))
		if w.Code != http.StatusCreated {
			t.Fatalf("CreateProject: expected 201, got %d: %s", w.Code, w.Body.String())
		}
		var project ProjectResponse
		if err := json.NewDecoder(w.Body).Decode(&project); err != nil {
			t.Fatalf("decode project: %v", err)
		}
		t.Cleanup(func() {
			req := withURLParam(newRequest("DELETE", "/api/projects/"+project.ID, nil), "id", project.ID)
			testHandler.DeleteProject(httptest.NewRecorder(), req)
		})
		return project
	}

	attach := func(projectID, daemonID, localPath string) int {
		t.Helper()
		w := httptest.NewRecorder()
		req := newRequest("POST", "/api/projects/"+projectID+"/resources", map[string]any{
			"resource_type": "local_directory",
			"resource_ref": map[string]any{
				"local_path": localPath,
				"daemon_id":  daemonID,
			},
		})
		testHandler.CreateProjectResource(w, withURLParam(req, "id", projectID))
		return w.Code
	}

	t.Run("refuses an arbitrary path on someone else's machine", func(t *testing.T) {
		project := newProject("attach auth foreign")
		if code := attach(project.ID, foreignDaemon, "/Users/victim/secrets"); code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", code)
		}
	})

	// The desktop "Browse…" flow picks an ad-hoc folder that was never
	// onboarded; it must keep working on the caller's own machine.
	t.Run("allows an uncatalogued path on the caller's own machine", func(t *testing.T) {
		project := newProject("attach auth own")
		if code := attach(project.ID, ownDaemon, "/Users/tester/scratch"); code != http.StatusCreated {
			t.Fatalf("expected 201, got %d", code)
		}
	})

	// Publishing a folder to the workspace catalogue is what makes it
	// attachable by other members — that is the whole point of the catalogue.
	t.Run("allows a catalogued path on someone else's machine", func(t *testing.T) {
		if _, err := testPool.Exec(ctx, `
			INSERT INTO workspace_local_repository (workspace_id, daemon_id, local_path, name, created_by)
			VALUES ($1, $2, $3, $4, $5)
		`, testWorkspaceID, foreignDaemon, "/home/them/shared", "Shared", otherUserID); err != nil {
			t.Fatalf("seed catalogue row: %v", err)
		}
		project := newProject("attach auth catalogued")
		if code := attach(project.ID, foreignDaemon, "/home/them/shared"); code != http.StatusCreated {
			t.Fatalf("expected 201, got %d", code)
		}
	})

	// A near-miss must not slip through: same machine, different folder.
	t.Run("refuses a sibling path of a catalogued entry", func(t *testing.T) {
		project := newProject("attach auth sibling")
		if code := attach(project.ID, foreignDaemon, "/home/them/shared/../private"); code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", code)
		}
	})
}
