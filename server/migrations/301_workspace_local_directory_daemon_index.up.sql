CREATE UNIQUE INDEX CONCURRENTLY idx_workspace_local_directory_workspace_daemon
    ON workspace_local_directory (workspace_id, daemon_id);
