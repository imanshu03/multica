-- Local repositories: repository checkouts that already live on a user's disk,
-- onboarded alongside the git repositories in workspace.repos so a project can
-- reference either kind.
--
-- Deliberately NOT stored inside workspace.repos. That column is normalized
-- through a {url, description} struct that drops unknown keys on every save and
-- rejects an empty url, its entries are deduped by url, and the daemon derives
-- its repos_version from the url set — none of which a path-based entry can
-- satisfy. workspace.repos is also workspace-wide admin-managed config, while a
-- local path is meaningful only on one person's machine.
--
-- Keyed by daemon_id for the same reason workspace_local_directory is: an
-- absolute path only means something on the machine that registered it, and
-- only that machine's owner may write one. Unlike the workspace working folder
-- (exactly one row per machine), a machine may register many repositories, so
-- the unique index in the next migration covers the path too.
--
-- No foreign keys per repository policy: workspace deletion cleans these rows
-- up explicitly in application code.
CREATE TABLE workspace_local_repository (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL,
    daemon_id    TEXT NOT NULL CHECK (char_length(daemon_id) BETWEEN 1 AND 255),
    local_path   TEXT NOT NULL CHECK (char_length(local_path) BETWEEN 1 AND 4096),
    name         TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 255),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by   UUID
);
