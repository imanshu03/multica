-- Workspace-scoped local working directory: the folder every agent task in a
-- workspace runs inside. It is the workspace-wide default for the same
-- mechanism the per-project `local_directory` project_resource already
-- provides, one scope up — a project resource pinned to the same daemon
-- supersedes it, and a workspace without a row keeps the managed per-task
-- workdir under the daemon's workspaces root.
--
-- Absolute paths are machine-local, so a row is keyed by (workspace_id,
-- daemon_id): each member's daemon registers its own folder for the workspace
-- and only ever receives its own row. daemon_id is deliberately the same key
-- the project-level resource uses, so the two levels stack cleanly — a project
-- folder can override the workspace folder on exactly the machine it names.
-- The unique index enforcing that pairing is created concurrently in the next
-- migration.
--
-- No foreign keys per repository policy: workspace deletion cleans these rows
-- up explicitly in application code.
CREATE TABLE workspace_local_directory (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL,
    daemon_id    TEXT NOT NULL CHECK (char_length(daemon_id) BETWEEN 1 AND 255),
    local_path   TEXT NOT NULL CHECK (char_length(local_path) BETWEEN 1 AND 4096),
    label        TEXT CHECK (label IS NULL OR char_length(label) BETWEEN 1 AND 255),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by   UUID
);
