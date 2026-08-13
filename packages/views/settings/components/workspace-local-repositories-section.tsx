"use client";

import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { FolderOpen, Plus, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@multica/ui/components/ui/button";
import { Input } from "@multica/ui/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@multica/ui/components/ui/select";
import { workspaceLocalDirectoriesOptions } from "@multica/core/workspace/local-directory-queries";
import {
  useCreateWorkspaceLocalRepository,
  useDeleteWorkspaceLocalRepository,
  workspaceLocalRepositoriesOptions,
} from "@multica/core/workspace/local-repository-queries";
import type { WorkspaceLocalRepository } from "@multica/core/types";
import {
  isDesktopShell,
  pickDirectory,
  useLocalDaemonStatus,
  validateLocalDirectory,
} from "../../platform";
import { useT } from "../../i18n";
import { SettingsCard, SettingsSection } from "./settings-layout";

/**
 * Settings → Repositories → "Local repositories".
 *
 * The on-disk counterpart of the workspace's git repositories: folders that
 * already exist on one of the user's machines, onboarded once here so any
 * project can attach them without re-picking a path.
 *
 * Deliberately not admin-gated the way the git repository list is. A local path
 * is meaningful only on the machine that registered it, so the server lets the
 * machine's owner manage it and nobody else — an admin cannot point a
 * teammate's daemon at a directory. Every member sees the catalogue (a project
 * resource already surfaces these paths once attached); `can_manage` decides
 * who gets the remove control.
 */
export function WorkspaceLocalRepositoriesSection({ wsId }: { wsId: string }) {
  const { t } = useT("settings");
  const [adding, setAdding] = useState(false);

  const { data: repositories = [], isLoading } = useQuery({
    ...workspaceLocalRepositoriesOptions(wsId),
    enabled: Boolean(wsId),
  });
  // The caller's own machines, reused as the machine picker for the add form.
  const { data: machines = [] } = useQuery({
    ...workspaceLocalDirectoriesOptions(wsId),
    enabled: Boolean(wsId),
  });

  return (
    <SettingsSection
      title={t(($) => $.local_repositories.section_title)}
      description={t(($) => $.local_repositories.section_description)}
      action={
        machines.length > 0 && !adding ? (
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => setAdding(true)}
          >
            <Plus className="h-4 w-4" />
            {t(($) => $.local_repositories.add)}
          </Button>
        ) : null
      }
    >
      <SettingsCard>
        {adding && (
          <AddLocalRepositoryRow
            wsId={wsId}
            machines={machines}
            onDone={() => setAdding(false)}
          />
        )}

        {isLoading ? (
          <div className="px-4 py-3 text-caption text-muted-foreground">
            {t(($) => $.local_repositories.loading)}
          </div>
        ) : repositories.length === 0 && !adding ? (
          <div className="px-4 py-8 text-center text-caption text-muted-foreground">
            {machines.length === 0
              ? t(($) => $.local_repositories.no_machines)
              : t(($) => $.local_repositories.empty)}
          </div>
        ) : (
          repositories.map((repo) => (
            <LocalRepositoryRow key={repo.id} wsId={wsId} repository={repo} />
          ))
        )}
      </SettingsCard>
    </SettingsSection>
  );
}

function LocalRepositoryRow({
  wsId,
  repository,
}: {
  wsId: string;
  repository: WorkspaceLocalRepository;
}) {
  const { t } = useT("settings");
  const remove = useDeleteWorkspaceLocalRepository(wsId);

  return (
    <div className="flex min-h-16 items-start justify-between gap-4 px-4 py-3.5">
      <div className="flex min-w-0 items-start gap-3">
        <FolderOpen className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground" />
        <div className="min-w-0">
          <div className="truncate text-body font-medium">{repository.name}</div>
          <div className="truncate font-mono text-caption text-muted-foreground">
            {repository.local_path}
          </div>
          <div className="text-caption text-muted-foreground">
            {repository.machine_name || repository.daemon_id}
          </div>
        </div>
      </div>
      {repository.can_manage === true ? (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          disabled={remove.isPending}
          aria-label={t(($) => $.local_repositories.remove)}
          onClick={async () => {
            try {
              await remove.mutateAsync(repository.id);
              toast.success(t(($) => $.local_repositories.toast_removed));
            } catch {
              toast.error(t(($) => $.local_repositories.toast_remove_failed));
            }
          }}
        >
          <Trash2 className="h-4 w-4" />
        </Button>
      ) : null}
    </div>
  );
}

function AddLocalRepositoryRow({
  wsId,
  machines,
  onDone,
}: {
  wsId: string;
  machines: Array<{ daemon_id: string; name: string }>;
  onDone: () => void;
}) {
  const { t } = useT("settings");
  const daemon = useLocalDaemonStatus();
  const create = useCreateWorkspaceLocalRepository(wsId);

  const [daemonId, setDaemonId] = useState(
    () =>
      machines.find((m) => m.daemon_id === daemon.daemonId)?.daemon_id ??
      machines[0]?.daemon_id ??
      "",
  );
  const [path, setPath] = useState("");

  // The native picker can only reach the filesystem of the machine the app runs
  // on, so it is offered only when the selected machine IS this one.
  const canBrowse =
    isDesktopShell() && daemon.daemonId !== null && daemon.daemonId === daemonId;
  const trimmed = path.trim();

  async function handleBrowse() {
    const picked = await pickDirectory(trimmed || undefined);
    if (!picked.ok) {
      if (picked.reason && picked.reason !== "cancelled") {
        toast.error(picked.error ?? t(($) => $.local_repositories.toast_pick_failed));
      }
      return;
    }
    const chosen = picked.path ?? "";
    const validation = await validateLocalDirectory(chosen);
    if (!validation.ok) {
      toast.error(t(($) => $.local_repositories.toast_invalid_dir));
      return;
    }
    setPath(chosen);
  }

  async function handleAdd() {
    if (!daemonId || !trimmed) return;
    try {
      await create.mutateAsync({ daemon_id: daemonId, local_path: trimmed });
      toast.success(t(($) => $.local_repositories.toast_added));
      onDone();
    } catch (err) {
      toast.error(
        err instanceof Error && err.message
          ? err.message
          : t(($) => $.local_repositories.toast_add_failed),
      );
    }
  }

  return (
    <div className="flex flex-col gap-3 px-4 py-3.5">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
        <Select
          items={machines.map((machine) => ({
            value: machine.daemon_id,
            label: machine.name || machine.daemon_id,
          }))}
          value={daemonId}
          onValueChange={(value) => setDaemonId(value ?? "")}
        >
          <SelectTrigger
            className="sm:w-56"
            aria-label={t(($) => $.local_repositories.machine_label)}
          >
            <SelectValue placeholder={t(($) => $.local_repositories.machine_label)} />
          </SelectTrigger>
          <SelectContent>
            {machines.map((machine) => (
              <SelectItem key={machine.daemon_id} value={machine.daemon_id}>
                {machine.name || machine.daemon_id}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Input
          value={path}
          spellCheck={false}
          autoComplete="off"
          className="flex-1"
          placeholder={t(($) => $.local_repositories.path_placeholder)}
          aria-label={t(($) => $.local_repositories.path_aria)}
          onChange={(e) => setPath(e.target.value)}
        />
        {canBrowse ? (
          <Button type="button" variant="outline" size="sm" onClick={handleBrowse}>
            <FolderOpen className="h-4 w-4" />
            {t(($) => $.local_repositories.browse)}
          </Button>
        ) : null}
      </div>
      <div className="flex items-center gap-2">
        <Button
          type="button"
          size="sm"
          disabled={!daemonId || !trimmed || create.isPending}
          onClick={handleAdd}
        >
          {t(($) => $.local_repositories.add_confirm)}
        </Button>
        <Button type="button" variant="ghost" size="sm" onClick={onDone}>
          {t(($) => $.local_repositories.cancel)}
        </Button>
      </div>
    </div>
  );
}
