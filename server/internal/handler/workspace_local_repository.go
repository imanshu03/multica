package handler

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

// maxLocalRepositoryNameLen mirrors the workspace_local_repository.name CHECK
// constraint so an over-long name is a 400 rather than a 500.
const maxLocalRepositoryNameLen = 255

// WorkspaceLocalRepositoryResponse is a repository that already exists on disk
// on one of the workspace's machines.
type WorkspaceLocalRepositoryResponse struct {
	ID        string  `json:"id"`
	DaemonID  string  `json:"daemon_id"`
	LocalPath string  `json:"local_path"`
	Name      string  `json:"name"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
	CreatedBy *string `json:"created_by"`
	// MachineName is the human label of the machine the path lives on, resolved
	// from that daemon's runtimes. Empty when no runtime is registered for the
	// daemon any more (the row outlives a deleted runtime).
	MachineName string `json:"machine_name"`
	// CanManage is true when the caller owns the daemon and may rename or
	// remove this entry. Reads are workspace-wide; writes are not.
	CanManage bool `json:"can_manage"`
}

func workspaceLocalRepositoryToResponse(row db.WorkspaceLocalRepository, machineName string, canManage bool) WorkspaceLocalRepositoryResponse {
	return WorkspaceLocalRepositoryResponse{
		ID:          uuidToString(row.ID),
		DaemonID:    row.DaemonID,
		LocalPath:   row.LocalPath,
		Name:        row.Name,
		CreatedAt:   timestampToString(row.CreatedAt),
		UpdatedAt:   timestampToString(row.UpdatedAt),
		CreatedBy:   uuidToPtr(row.CreatedBy),
		MachineName: machineName,
		CanManage:   canManage,
	}
}

// CreateWorkspaceLocalRepositoryRequest is the body for
// POST /api/workspaces/{id}/local-repositories.
type CreateWorkspaceLocalRepositoryRequest struct {
	DaemonID  string  `json:"daemon_id"`
	LocalPath string  `json:"local_path"`
	Name      *string `json:"name"`
}

// RenameWorkspaceLocalRepositoryRequest is the body for
// PATCH /api/workspaces/{id}/local-repositories/{repoId}.
type RenameWorkspaceLocalRepositoryRequest struct {
	Name string `json:"name"`
}

// ListWorkspaceLocalRepositories returns every local repository registered in
// the workspace.
//
// Reads are workspace-wide, unlike the workspace working folder: this is a
// catalogue of repositories projects can attach, the direct counterpart of the
// git repository list, and a `local_directory` project resource already
// surfaces these paths to every member once attached. Each row carries
// can_manage so the UI can offer rename/remove only on the caller's own
// machines.
func (h *Handler) ListWorkspaceLocalRepositories(w http.ResponseWriter, r *http.Request) {
	wsUUID, ok := parseUUIDOrBadRequest(w, workspaceIDFromURL(r, "id"), "workspace id")
	if !ok {
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}

	rows, err := h.Queries.ListWorkspaceLocalRepositories(r.Context(), wsUUID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list local repositories")
		return
	}

	names, owned := h.machineNamesAndOwnership(r, wsUUID, userID)
	resp := make([]WorkspaceLocalRepositoryResponse, len(rows))
	for i, row := range rows {
		resp[i] = workspaceLocalRepositoryToResponse(row, names[row.DaemonID], owned[row.DaemonID])
	}
	writeJSON(w, http.StatusOK, map[string]any{"repositories": resp, "total": len(resp)})
}

// machineNamesAndOwnership resolves display names for every daemon in the
// workspace plus the subset the caller owns, in two queries rather than one per
// row. A failure degrades to empty maps: an unnamed, unmanageable row still
// renders its path, which beats failing the whole list.
func (h *Handler) machineNamesAndOwnership(r *http.Request, workspaceID pgtype.UUID, userID string) (names map[string]string, owned map[string]bool) {
	names = map[string]string{}
	owned = map[string]bool{}

	runtimes, err := h.Queries.ListAgentRuntimes(r.Context(), workspaceID)
	if err != nil {
		return names, owned
	}
	grouped := map[string][]db.AgentRuntime{}
	for _, rt := range runtimes {
		daemonID := strings.TrimSpace(rt.DaemonID.String)
		if !rt.DaemonID.Valid || daemonID == "" {
			continue
		}
		grouped[daemonID] = append(grouped[daemonID], rt)
	}
	for daemonID, group := range grouped {
		names[daemonID] = machineDisplayName(group)
	}

	ownerUUID, err := parseUUIDLoose(userID)
	if err != nil {
		return names, owned
	}
	for daemonID, group := range grouped {
		for _, rt := range group {
			if rt.OwnerID.Valid && uuidToString(rt.OwnerID) == uuidToString(ownerUUID) {
				owned[daemonID] = true
				break
			}
		}
	}
	return names, owned
}

// CreateWorkspaceLocalRepository registers a folder on one of the caller's
// machines as a repository the workspace's projects can attach.
func (h *Handler) CreateWorkspaceLocalRepository(w http.ResponseWriter, r *http.Request) {
	wsUUID, ok := parseUUIDOrBadRequest(w, workspaceIDFromURL(r, "id"), "workspace id")
	if !ok {
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}

	var req CreateWorkspaceLocalRepositoryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.DaemonID = strings.TrimSpace(req.DaemonID)
	if req.DaemonID == "" {
		writeError(w, http.StatusBadRequest, "daemon_id is required")
		return
	}
	if !h.requireDaemonOwnership(w, r, wsUUID, userID, req.DaemonID) {
		return
	}

	req.LocalPath = strings.TrimSpace(req.LocalPath)
	if req.LocalPath == "" {
		writeError(w, http.StatusBadRequest, "local_path is required")
		return
	}
	if len(req.LocalPath) > maxLocalDirectoryPathLen {
		writeError(w, http.StatusBadRequest, "local_path is too long")
		return
	}
	// Shape-only guard, same as the workspace working folder: the server cannot
	// see the daemon's filesystem, so existence and permissions are checked
	// daemon-side before anything runs in there.
	if !isAbsoluteLocalPath(req.LocalPath) {
		writeError(w, http.StatusBadRequest, "local_path must be an absolute path")
		return
	}

	name := ""
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
	}
	if name == "" {
		name = localPathBaseName(req.LocalPath)
	}
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if len([]rune(name)) > maxLocalRepositoryNameLen {
		writeError(w, http.StatusBadRequest, "name is too long")
		return
	}

	creator, _ := h.parseUserUUIDOrZero(userID)
	row, err := h.Queries.CreateWorkspaceLocalRepository(r.Context(), db.CreateWorkspaceLocalRepositoryParams{
		WorkspaceID: wsUUID,
		DaemonID:    req.DaemonID,
		LocalPath:   req.LocalPath,
		Name:        name,
		CreatedBy:   creator,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create local repository")
		return
	}

	names, owned := h.machineNamesAndOwnership(r, wsUUID, userID)
	resp := workspaceLocalRepositoryToResponse(row, names[row.DaemonID], owned[row.DaemonID])
	h.publish(
		protocol.EventWorkspaceLocalRepositoryChanged,
		uuidToString(wsUUID),
		"member",
		userID,
		map[string]any{"repository": resp},
	)
	writeJSON(w, http.StatusCreated, resp)
}

// RenameWorkspaceLocalRepository edits only the display name; the path and
// machine are the row's identity and are changed by removing and re-adding.
func (h *Handler) RenameWorkspaceLocalRepository(w http.ResponseWriter, r *http.Request) {
	wsUUID, row, userID, ok := h.loadOwnedLocalRepository(w, r)
	if !ok {
		return
	}

	var req RenameWorkspaceLocalRepositoryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if len([]rune(name)) > maxLocalRepositoryNameLen {
		writeError(w, http.StatusBadRequest, "name is too long")
		return
	}

	updated, err := h.Queries.RenameWorkspaceLocalRepository(r.Context(), db.RenameWorkspaceLocalRepositoryParams{
		ID:          row.ID,
		WorkspaceID: wsUUID,
		Name:        name,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to rename local repository")
		return
	}

	names, owned := h.machineNamesAndOwnership(r, wsUUID, userID)
	resp := workspaceLocalRepositoryToResponse(updated, names[updated.DaemonID], owned[updated.DaemonID])
	h.publish(
		protocol.EventWorkspaceLocalRepositoryChanged,
		uuidToString(wsUUID),
		"member",
		userID,
		map[string]any{"repository": resp},
	)
	writeJSON(w, http.StatusOK, resp)
}

// DeleteWorkspaceLocalRepository removes the entry from the catalogue. Projects
// that already attached the path keep their own local_directory resource — this
// list is where new attachments come from, not the binding itself.
func (h *Handler) DeleteWorkspaceLocalRepository(w http.ResponseWriter, r *http.Request) {
	wsUUID, row, userID, ok := h.loadOwnedLocalRepository(w, r)
	if !ok {
		return
	}
	if err := h.Queries.DeleteWorkspaceLocalRepository(r.Context(), db.DeleteWorkspaceLocalRepositoryParams{
		ID:          row.ID,
		WorkspaceID: wsUUID,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete local repository")
		return
	}
	h.publish(
		protocol.EventWorkspaceLocalRepositoryChanged,
		uuidToString(wsUUID),
		"member",
		userID,
		map[string]any{"repository_id": uuidToString(row.ID)},
	)
	w.WriteHeader(http.StatusNoContent)
}

// loadOwnedLocalRepository resolves {repoId} within the workspace and proves
// the caller owns the machine the path lives on.
func (h *Handler) loadOwnedLocalRepository(w http.ResponseWriter, r *http.Request) (pgtype.UUID, db.WorkspaceLocalRepository, string, bool) {
	wsUUID, ok := parseUUIDOrBadRequest(w, workspaceIDFromURL(r, "id"), "workspace id")
	if !ok {
		return pgtype.UUID{}, db.WorkspaceLocalRepository{}, "", false
	}
	repoUUID, ok := parseUUIDOrBadRequest(w, chi.URLParam(r, "repoId"), "repository id")
	if !ok {
		return pgtype.UUID{}, db.WorkspaceLocalRepository{}, "", false
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return pgtype.UUID{}, db.WorkspaceLocalRepository{}, "", false
	}
	row, err := h.Queries.GetWorkspaceLocalRepository(r.Context(), db.GetWorkspaceLocalRepositoryParams{
		ID:          repoUUID,
		WorkspaceID: wsUUID,
	})
	if err != nil {
		writeError(w, http.StatusNotFound, "local repository not found")
		return pgtype.UUID{}, db.WorkspaceLocalRepository{}, "", false
	}
	if !h.requireDaemonOwnership(w, r, wsUUID, userID, row.DaemonID) {
		return pgtype.UUID{}, db.WorkspaceLocalRepository{}, "", false
	}
	return wsUUID, row, userID, true
}

// requireDaemonOwnership is the shared write gate: only the owner of a machine
// may register or edit paths on it, because the daemon later runs agent CLIs
// with write access inside them. Workspace admin rights deliberately do not
// grant this — that would turn a workspace role into filesystem reach on
// someone else's computer.
func (h *Handler) requireDaemonOwnership(w http.ResponseWriter, r *http.Request, workspaceID pgtype.UUID, userID, daemonID string) bool {
	ownerUUID, ok := parseUUIDOrBadRequest(w, userID, "user id")
	if !ok {
		return false
	}
	ownsIt, err := h.daemonOwnedByUser(r.Context(), workspaceID, ownerUUID, strings.TrimSpace(daemonID))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to verify daemon ownership")
		return false
	}
	if !ownsIt {
		writeError(w, http.StatusForbidden, "you can only manage local repositories on your own machines")
		return false
	}
	return true
}

// localPathBaseName derives a default display name from the last path segment.
// It handles both separators because the server cannot know the daemon's OS —
// a Windows daemon sends `C:\src\app`, a POSIX one `/Users/me/src/app`.
func localPathBaseName(path string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(path), `/\`)
	if trimmed == "" {
		return ""
	}
	if i := strings.LastIndexAny(trimmed, `/\`); i >= 0 {
		trimmed = trimmed[i+1:]
	}
	return strings.TrimSpace(trimmed)
}

// requireAttachableLocalDirectory authorizes binding a `local_directory`
// project resource to a machine.
//
// Shape validation alone is not enough here. `daemon_id` is returned to every
// workspace member by the runtimes API, so without this check any member could
// attach an arbitrary absolute path to somebody else's daemon, and that
// person's machine would then run agent CLIs with write access inside it. That
// is precisely the reach the workspace-folder and local-repository write gates
// exist to prevent, so the project-resource path has to enforce it too.
//
// Three ways a path is legitimately attachable:
//
//  1. the caller owns the machine — covers the desktop "Browse…" flow, where an
//     ad-hoc folder was picked with the native dialog and was never onboarded;
//  2. the exact (daemon, path) pair is in the workspace's local repository
//     catalogue — its owner published it for the workspace to use;
//  3. it is that machine's configured workspace working folder — likewise
//     published by its owner.
//
// Anything else is refused. Returns true when the caller may proceed; on false
// it has already written the response.
func (h *Handler) requireAttachableLocalDirectory(w http.ResponseWriter, r *http.Request, workspaceID pgtype.UUID, userID, daemonID, localPath string) bool {
	daemonID = strings.TrimSpace(daemonID)
	localPath = strings.TrimSpace(localPath)

	if ownerUUID, err := parseUUIDLoose(userID); err == nil {
		owned, err := h.daemonOwnedByUser(r.Context(), workspaceID, ownerUUID, daemonID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to verify daemon ownership")
			return false
		}
		if owned {
			return true
		}
	}

	if _, err := h.Queries.GetWorkspaceLocalRepositoryByPath(r.Context(), db.GetWorkspaceLocalRepositoryByPathParams{
		WorkspaceID: workspaceID,
		DaemonID:    daemonID,
		LocalPath:   localPath,
	}); err == nil {
		return true
	}

	if dir := h.localDirectoryForDaemon(r.Context(), workspaceID, daemonID); dir != nil && dir.LocalPath == localPath {
		return true
	}

	writeError(w, http.StatusForbidden,
		"local_directory: that path is not on one of your machines and is not a local repository in this workspace")
	return false
}

// localDirectoryRefFrom extracts the daemon/path pair from an already-validated
// local_directory resource_ref so callers can authorize it.
func localDirectoryRefFrom(ref json.RawMessage) (daemonID, localPath string, ok bool) {
	var payload localDirectoryRef
	if err := json.Unmarshal(ref, &payload); err != nil {
		return "", "", false
	}
	return strings.TrimSpace(payload.DaemonID), strings.TrimSpace(payload.LocalPath), true
}
