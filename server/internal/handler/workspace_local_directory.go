package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

// maxLocalDirectoryPathLen mirrors the workspace_local_directory.local_path
// CHECK constraint so an over-long path is a 400 with a readable message
// instead of a constraint violation surfacing as a 500.
const maxLocalDirectoryPathLen = 4096

// maxLocalDirectoryLabelLen mirrors the label CHECK constraint.
const maxLocalDirectoryLabelLen = 255

// WorkspaceLocalDirectoryResponse is the configured folder for one machine.
type WorkspaceLocalDirectoryResponse struct {
	DaemonID  string  `json:"daemon_id"`
	LocalPath string  `json:"local_path"`
	Label     *string `json:"label"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
	CreatedBy *string `json:"created_by"`
}

// WorkspaceLocalDirectoryMachineResponse pairs one of the caller's machines
// with the folder configured for it, so the settings UI renders the whole
// section from a single request. Directory is null when this machine has no
// folder yet and agent tasks still run in the daemon-managed workdir.
type WorkspaceLocalDirectoryMachineResponse struct {
	DaemonID   string                           `json:"daemon_id"`
	Name       string                           `json:"name"`
	DeviceInfo string                           `json:"device_info"`
	Status     string                           `json:"status"`
	LastSeenAt *string                          `json:"last_seen_at"`
	Directory  *WorkspaceLocalDirectoryResponse `json:"directory"`
}

func workspaceLocalDirectoryToResponse(row db.WorkspaceLocalDirectory) WorkspaceLocalDirectoryResponse {
	return WorkspaceLocalDirectoryResponse{
		DaemonID:  row.DaemonID,
		LocalPath: row.LocalPath,
		Label:     textToPtr(row.Label),
		CreatedAt: timestampToString(row.CreatedAt),
		UpdatedAt: timestampToString(row.UpdatedAt),
		CreatedBy: uuidToPtr(row.CreatedBy),
	}
}

// UpsertWorkspaceLocalDirectoryRequest is the body for
// PUT /api/workspaces/{id}/local-directories/{daemonId}.
type UpsertWorkspaceLocalDirectoryRequest struct {
	LocalPath string  `json:"local_path"`
	Label     *string `json:"label"`
}

// ListWorkspaceLocalDirectories returns the caller's own machines in this
// workspace, each with its configured folder.
//
// The listing is deliberately scoped to daemons the caller owns rather than
// the whole workspace: local_path is an absolute path on somebody's personal
// machine, and a workspace member has no reason to read a teammate's home
// directory layout.
func (h *Handler) ListWorkspaceLocalDirectories(w http.ResponseWriter, r *http.Request) {
	wsUUID, ok := parseUUIDOrBadRequest(w, workspaceIDFromURL(r, "id"), "workspace id")
	if !ok {
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	ownerUUID, ok := parseUUIDOrBadRequest(w, userID, "user id")
	if !ok {
		return
	}

	runtimes, err := h.Queries.ListAgentRuntimesByOwner(r.Context(), db.ListAgentRuntimesByOwnerParams{
		WorkspaceID: wsUUID,
		OwnerID:     ownerUUID,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list runtimes")
		return
	}
	rows, err := h.Queries.ListWorkspaceLocalDirectories(r.Context(), wsUUID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list workspace local directories")
		return
	}
	byDaemon := make(map[string]db.WorkspaceLocalDirectory, len(rows))
	for _, row := range rows {
		byDaemon[row.DaemonID] = row
	}

	// Group by daemon first: one machine hosts one runtime per provider, and
	// the folder is keyed by daemon_id, so the row must describe the machine
	// (a Mac) rather than any one CLI on it (claude, codex).
	order := make([]string, 0, len(runtimes))
	grouped := make(map[string][]db.AgentRuntime, len(runtimes))
	for _, rt := range runtimes {
		daemonID := strings.TrimSpace(rt.DaemonID.String)
		if !rt.DaemonID.Valid || daemonID == "" {
			continue
		}
		if _, seen := grouped[daemonID]; !seen {
			order = append(order, daemonID)
		}
		grouped[daemonID] = append(grouped[daemonID], rt)
	}

	machines := make([]WorkspaceLocalDirectoryMachineResponse, 0, len(order))
	for _, daemonID := range order {
		group := grouped[daemonID]
		entry := WorkspaceLocalDirectoryMachineResponse{
			DaemonID:   daemonID,
			Name:       machineDisplayName(group),
			DeviceInfo: group[0].DeviceInfo,
			Status:     "offline",
			LastSeenAt: timestampToPtr(group[0].LastSeenAt),
		}
		// The machine is reachable if any CLI on it is.
		for _, rt := range group {
			if rt.Status == "online" {
				entry.Status = "online"
				break
			}
		}
		if row, found := byDaemon[daemonID]; found {
			resp := workspaceLocalDirectoryToResponse(row)
			entry.Directory = &resp
		}
		machines = append(machines, entry)
	}

	writeJSON(w, http.StatusOK, map[string]any{"machines": machines, "total": len(machines)})
}

// machineDisplayName labels a machine from the runtimes registered on it,
// mirroring the rule the Runtimes page uses (packages/views/runtimes/
// components/runtime-machines.ts) so the same Mac reads the same in both
// places. Order:
//
//  1. a custom name shared by every runtime on the daemon — a machine-level
//     rename stamps all of them, so a shared value is the machine's name; a
//     one-off rename of a single CLI is ignored rather than allowed to
//     masquerade as the whole machine;
//  2. the hostname inside the daemon-proposed name, e.g. "Claude (mac.local)"
//     → "mac.local". Taking the raw name here is what made a machine render
//     as "Claude (mac.local)" — the provider, not the computer;
//  3. the host segment of device_info ("mac.local · 2.1.229 (Claude Code)");
//  4. the daemon id, so a row is never blank.
func machineDisplayName(runtimes []db.AgentRuntime) string {
	if shared := sharedCustomName(runtimes); shared != "" {
		return shared
	}
	for _, rt := range runtimes {
		if host := hostnameFromRuntimeName(rt.Name); host != "" {
			return host
		}
	}
	for _, rt := range runtimes {
		if host, _, found := strings.Cut(rt.DeviceInfo, "·"); found {
			if trimmed := strings.TrimSpace(host); trimmed != "" {
				return trimmed
			}
		} else if trimmed := strings.TrimSpace(rt.DeviceInfo); trimmed != "" {
			return trimmed
		}
	}
	if len(runtimes) > 0 {
		return strings.TrimSpace(runtimes[0].DaemonID.String)
	}
	return ""
}

// sharedCustomName returns the custom name every runtime on the machine
// carries, or "" when they disagree or none is set.
func sharedCustomName(runtimes []db.AgentRuntime) string {
	if len(runtimes) == 0 {
		return ""
	}
	first := strings.TrimSpace(runtimes[0].CustomName.String)
	if !runtimes[0].CustomName.Valid || first == "" {
		return ""
	}
	for _, rt := range runtimes[1:] {
		if !rt.CustomName.Valid || strings.TrimSpace(rt.CustomName.String) != first {
			return ""
		}
	}
	return first
}

// hostnameFromRuntimeName extracts the host from the daemon-proposed
// "<Provider> (<hostname>)" shape. Returns "" when the name doesn't match, so
// callers fall through to device_info.
func hostnameFromRuntimeName(name string) string {
	trimmed := strings.TrimSpace(name)
	if !strings.HasSuffix(trimmed, ")") {
		return ""
	}
	open := strings.LastIndex(trimmed, "(")
	if open <= 0 {
		return ""
	}
	host := strings.TrimSpace(trimmed[open+1 : len(trimmed)-1])
	if host == "" || strings.TrimSpace(trimmed[:open]) == "" {
		return ""
	}
	return host
}

// UpsertWorkspaceLocalDirectory sets the folder every agent task in this
// workspace runs inside on one machine.
func (h *Handler) UpsertWorkspaceLocalDirectory(w http.ResponseWriter, r *http.Request) {
	wsUUID, ok := parseUUIDOrBadRequest(w, workspaceIDFromURL(r, "id"), "workspace id")
	if !ok {
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	daemonID, ok := h.requireOwnedDaemon(w, r, wsUUID, userID)
	if !ok {
		return
	}

	var req UpsertWorkspaceLocalDirectoryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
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
	// Same typo guard the local_directory project resource applies: the server
	// cannot know the daemon's OS, so accept any absolute form. The daemon
	// re-validates existence, directory-ness, read/write access and the
	// protected-root blacklist before it runs anything in there.
	if !isAbsoluteLocalPath(req.LocalPath) {
		writeError(w, http.StatusBadRequest, "local_path must be an absolute path")
		return
	}
	var label pgtype.Text
	if req.Label != nil {
		trimmed := strings.TrimSpace(*req.Label)
		if len([]rune(trimmed)) > maxLocalDirectoryLabelLen {
			writeError(w, http.StatusBadRequest, "label is too long")
			return
		}
		if trimmed != "" {
			label = pgtype.Text{String: trimmed, Valid: true}
		}
	}

	creator, _ := h.parseUserUUIDOrZero(userID)
	row, err := h.Queries.UpsertWorkspaceLocalDirectory(r.Context(), db.UpsertWorkspaceLocalDirectoryParams{
		WorkspaceID: wsUUID,
		DaemonID:    daemonID,
		LocalPath:   req.LocalPath,
		Label:       label,
		CreatedBy:   creator,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save workspace local directory")
		return
	}

	resp := workspaceLocalDirectoryToResponse(row)
	h.publish(
		protocol.EventWorkspaceLocalDirectoryUpdated,
		uuidToString(wsUUID),
		"member",
		userID,
		map[string]any{"directory": resp},
	)
	writeJSON(w, http.StatusOK, resp)
}

// DeleteWorkspaceLocalDirectory clears a machine's folder. Tasks claimed by
// that daemon fall back to the managed per-task workdir, unless their project
// carries its own local_directory for the same machine.
func (h *Handler) DeleteWorkspaceLocalDirectory(w http.ResponseWriter, r *http.Request) {
	wsUUID, ok := parseUUIDOrBadRequest(w, workspaceIDFromURL(r, "id"), "workspace id")
	if !ok {
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	daemonID, ok := h.requireOwnedDaemon(w, r, wsUUID, userID)
	if !ok {
		return
	}

	if err := h.Queries.DeleteWorkspaceLocalDirectory(r.Context(), db.DeleteWorkspaceLocalDirectoryParams{
		WorkspaceID: wsUUID,
		DaemonID:    daemonID,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete workspace local directory")
		return
	}

	h.publish(
		protocol.EventWorkspaceLocalDirectoryDeleted,
		uuidToString(wsUUID),
		"member",
		userID,
		map[string]any{"daemon_id": daemonID},
	)
	w.WriteHeader(http.StatusNoContent)
}

// requireOwnedDaemon resolves the {daemonId} path param and proves the caller
// owns that machine in this workspace.
//
// Ownership — not workspace admin rights — is the gate on purpose. The value
// being written is an absolute path on a specific person's computer, and the
// daemon runs agent CLIs with write access inside it. Letting an admin point
// a teammate's daemon at an arbitrary directory would turn a workspace
// permission into filesystem reach on someone else's machine.
func (h *Handler) requireOwnedDaemon(w http.ResponseWriter, r *http.Request, workspaceID pgtype.UUID, userID string) (string, bool) {
	daemonID := strings.TrimSpace(chi.URLParam(r, "daemonId"))
	if daemonID == "" {
		writeError(w, http.StatusBadRequest, "daemon id is required")
		return "", false
	}
	ownerUUID, ok := parseUUIDOrBadRequest(w, userID, "user id")
	if !ok {
		return "", false
	}
	owned, err := h.daemonOwnedByUser(r.Context(), workspaceID, ownerUUID, daemonID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to verify daemon ownership")
		return "", false
	}
	if !owned {
		// 404 rather than 403: the caller has no way to tell whether the
		// daemon exists on someone else's account, and shouldn't.
		writeError(w, http.StatusNotFound, "runtime not found for this daemon")
		return "", false
	}
	return daemonID, true
}

func (h *Handler) daemonOwnedByUser(ctx context.Context, workspaceID, ownerID pgtype.UUID, daemonID string) (bool, error) {
	runtimes, err := h.Queries.ListAgentRuntimesByOwner(ctx, db.ListAgentRuntimesByOwnerParams{
		WorkspaceID: workspaceID,
		OwnerID:     ownerID,
	})
	if err != nil {
		return false, err
	}
	for _, rt := range runtimes {
		if rt.DaemonID.Valid && strings.TrimSpace(rt.DaemonID.String) == daemonID {
			return true, nil
		}
	}
	return false, nil
}

// localDirectoryForDaemon returns the workspace folder configured for one
// daemon, or nil when the machine has none. Used by the task claim path to
// stamp the assignment onto the outgoing task.
func (h *Handler) localDirectoryForDaemon(ctx context.Context, workspaceID pgtype.UUID, daemonID string) *db.WorkspaceLocalDirectory {
	daemonID = strings.TrimSpace(daemonID)
	if !workspaceID.Valid || daemonID == "" {
		return nil
	}
	row, err := h.Queries.GetWorkspaceLocalDirectoryForDaemon(ctx, db.GetWorkspaceLocalDirectoryForDaemonParams{
		WorkspaceID: workspaceID,
		DaemonID:    daemonID,
	})
	if err != nil {
		return nil
	}
	return &row
}
