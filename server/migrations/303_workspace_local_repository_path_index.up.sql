CREATE UNIQUE INDEX CONCURRENTLY idx_workspace_local_repository_ws_daemon_path
    ON workspace_local_repository (workspace_id, daemon_id, local_path);
