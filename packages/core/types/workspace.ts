export type MemberRole = "owner" | "admin" | "member";

export interface WorkspaceRepo {
  url: string;
  description?: string;
}

export interface Workspace {
  id: string;
  name: string;
  slug: string;
  description: string | null;
  context: string | null;
  settings: Record<string, unknown>;
  repos: WorkspaceRepo[];
  issue_prefix: string;
  avatar_url: string | null;
  created_at: string;
  updated_at: string;
}

export interface Member {
  id: string;
  workspace_id: string;
  user_id: string;
  role: MemberRole;
  created_at: string;
}

export interface User {
  id: string;
  name: string;
  email: string;
  avatar_url: string | null;
  onboarded_at: string | null;
  /**
   * JSONB payload from the server. Typed as `unknown` here so this module
   * stays independent of the questionnaire shape — the onboarding views
   * cast into `Partial<QuestionnaireAnswers>` when reading. Server always
   * returns an object (defaults to `{}`), never null.
   */
  onboarding_questionnaire: Record<string, unknown>;
  /**
   * Legacy column from the removed starter-content dialog. The column is
   * still written to (always 'imported' for new accounts after the
   * mark-onboarded paths run) so older desktop builds — which still render
   * the dialog on NULL — don't show it to anyone created on a newer server.
   * Kept as `string | null` for forward compatibility.
   */
  starter_content_state: string | null;
  /** Preferred UI language. null means "follow client/system". */
  language: string | null;
  /**
   * Free-form self-description (role, stack, preferences). Injected into
   * the agent brief so coding agents have cheap, durable context about
   * who is requesting the work. Server always returns a string —
   * NOT NULL DEFAULT '' at the column level, empty when unset.
   */
  profile_description: string;
  /** Pinned IANA tz; null means "use browser-detected tz at render time". */
  timezone: string | null;
  created_at: string;
  updated_at: string;
}

export interface MemberWithUser {
  id: string;
  workspace_id: string;
  user_id: string;
  role: MemberRole;
  created_at: string;
  name: string;
  email: string;
  avatar_url: string | null;
}

export interface Invitation {
  id: string;
  workspace_id: string;
  inviter_id: string;
  invitee_email: string;
  invitee_user_id: string | null;
  role: MemberRole;
  status: "pending" | "accepted" | "declined" | "expired";
  created_at: string;
  updated_at: string;
  expires_at: string;
  inviter_name?: string;
  inviter_email?: string;
  workspace_name?: string;
}

/** The folder every agent task in a workspace runs inside on one machine.
 *  Absolute paths are machine-local, so a folder is always scoped to the
 *  daemon that registered it. A project `local_directory` resource pinned to
 *  the same daemon supersedes this for tasks in that project. */
export interface WorkspaceLocalDirectory {
  daemon_id: string;
  local_path: string;
  label: string | null;
  created_at: string;
  updated_at: string;
  created_by: string | null;
}

/** One of the caller's machines in this workspace, paired with the folder
 *  configured for it. `directory` is null when the machine has none and its
 *  agent tasks still run in the daemon-managed per-task workdir. */
export interface WorkspaceLocalDirectoryMachine {
  daemon_id: string;
  name: string;
  device_info: string;
  status: string;
  last_seen_at: string | null;
  directory: WorkspaceLocalDirectory | null;
}

export interface ListWorkspaceLocalDirectoriesResponse {
  machines: WorkspaceLocalDirectoryMachine[];
  total: number;
}

export interface UpsertWorkspaceLocalDirectoryRequest {
  local_path: string;
  label?: string | null;
}

/** A repository that already exists on disk on one of the workspace's machines,
 *  onboarded alongside the git repositories in `Workspace.repos` so a project
 *  can attach either kind. Absolute paths are machine-local, so every entry is
 *  scoped to the daemon that registered it. */
export interface WorkspaceLocalRepository {
  id: string;
  daemon_id: string;
  local_path: string;
  name: string;
  created_at: string;
  updated_at: string;
  created_by: string | null;
  /** Display label of the machine the path lives on; empty when that machine no
   *  longer has a registered runtime. */
  machine_name: string;
  /** True when the caller owns the machine and may rename or remove the entry.
   *  Reads are workspace-wide; writes are restricted to the machine's owner. */
  can_manage: boolean;
}

export interface ListWorkspaceLocalRepositoriesResponse {
  repositories: WorkspaceLocalRepository[];
  total: number;
}

export interface CreateWorkspaceLocalRepositoryRequest {
  daemon_id: string;
  local_path: string;
  name?: string;
}
