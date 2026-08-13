-- name: ListWorkspaceLocalDirectories :many
SELECT * FROM workspace_local_directory
WHERE workspace_id = $1
ORDER BY created_at ASC;

-- name: GetWorkspaceLocalDirectoryForDaemon :one
SELECT * FROM workspace_local_directory
WHERE workspace_id = $1 AND daemon_id = $2;

-- name: UpsertWorkspaceLocalDirectory :one
-- One folder per (workspace, daemon): re-registering the same machine moves the
-- workspace to the new path instead of stacking a second row the daemon would
-- have to choose between.
INSERT INTO workspace_local_directory (
    workspace_id, daemon_id, local_path, label, created_by
) VALUES (
    $1, $2, $3, $4, $5
)
ON CONFLICT (workspace_id, daemon_id) DO UPDATE
SET local_path = EXCLUDED.local_path,
    label      = EXCLUDED.label,
    updated_at = now()
RETURNING *;

-- name: DeleteWorkspaceLocalDirectory :exec
DELETE FROM workspace_local_directory
WHERE workspace_id = $1 AND daemon_id = $2;

-- name: DeleteWorkspaceLocalDirectoriesByWorkspace :exec
-- Explicit dependent cleanup for workspace deletion; the table carries no
-- foreign key, so nothing removes these rows implicitly.
DELETE FROM workspace_local_directory WHERE workspace_id = $1;
