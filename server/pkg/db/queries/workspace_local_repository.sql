-- name: ListWorkspaceLocalRepositories :many
SELECT * FROM workspace_local_repository
WHERE workspace_id = $1
ORDER BY name ASC, created_at ASC;

-- name: GetWorkspaceLocalRepository :one
SELECT * FROM workspace_local_repository
WHERE id = $1 AND workspace_id = $2;

-- name: CreateWorkspaceLocalRepository :one
-- Re-adding the same path on the same machine renames it in place instead of
-- creating a duplicate the project picker would show twice.
INSERT INTO workspace_local_repository (
    workspace_id, daemon_id, local_path, name, created_by
) VALUES (
    $1, $2, $3, $4, $5
)
ON CONFLICT (workspace_id, daemon_id, local_path) DO UPDATE
SET name       = EXCLUDED.name,
    updated_at = now()
RETURNING *;

-- name: RenameWorkspaceLocalRepository :one
UPDATE workspace_local_repository
SET name = $3, updated_at = now()
WHERE id = $1 AND workspace_id = $2
RETURNING *;

-- name: DeleteWorkspaceLocalRepository :exec
DELETE FROM workspace_local_repository
WHERE id = $1 AND workspace_id = $2;

-- name: DeleteWorkspaceLocalRepositoriesByWorkspace :exec
-- Explicit dependent cleanup for workspace deletion; the table carries no
-- foreign key, so nothing removes these rows implicitly.
DELETE FROM workspace_local_repository WHERE workspace_id = $1;

-- name: GetWorkspaceLocalRepositoryByPath :one
-- Used to authorize attaching a local_directory project resource: a path that
-- is in the workspace catalogue is attachable by any member, even on a machine
-- they do not own.
SELECT * FROM workspace_local_repository
WHERE workspace_id = $1 AND daemon_id = $2 AND local_path = $3;
