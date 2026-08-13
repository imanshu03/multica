"use client";

import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { FolderOpen, Loader2 } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@multica/ui/components/ui/button";
import { Input } from "@multica/ui/components/ui/input";
import {
  useDeleteWorkspaceLocalDirectory,
  useUpsertWorkspaceLocalDirectory,
  workspaceLocalDirectoriesOptions,
} from "@multica/core/workspace/local-directory-queries";
import type { WorkspaceLocalDirectoryMachine } from "@multica/core/types";
import {
  isDesktopShell,
  pickDirectory,
  useLocalDaemonStatus,
  validateLocalDirectory,
  type ValidateLocalDirectoryResult,
} from "../../platform";
import { useT } from "../../i18n";
import { SettingsCard, SettingsRow, SettingsSection } from "./settings-layout";

/**
 * Settings → General → "Agent working folder".
 *
 * Sets the folder every agent task in this workspace runs inside. Absolute
 * paths are machine-local, so the list is one row per machine the current user
 * has registered a runtime from, and each row edits only that machine's
 * folder. A machine with no folder keeps the default behaviour: the daemon
 * prepares a fresh per-task workdir under its workspaces root.
 *
 * This is the workspace-level default. A project that pins its own
 * `local_directory` resource to the same machine supersedes it for tasks in
 * that project.
 */
export function WorkspaceLocalDirectorySection({ wsId }: { wsId: string }) {
  const { t } = useT("settings");
  const { data: machines = [], isLoading } = useQuery({
    ...workspaceLocalDirectoriesOptions(wsId),
    enabled: Boolean(wsId),
  });

  // Nothing to configure until the user has run a daemon somewhere. Hiding
  // beats rendering an empty card that offers no action.
  if (!isLoading && machines.length === 0) return null;

  return (
    <SettingsSection
      title={t(($) => $.local_directory.section_title)}
      description={t(($) => $.local_directory.section_description)}
    >
      <SettingsCard>
        {isLoading ? (
          <div className="px-4 py-3 text-caption text-muted-foreground">
            {t(($) => $.local_directory.loading)}
          </div>
        ) : (
          machines.map((machine) => (
            <MachineRow key={machine.daemon_id} wsId={wsId} machine={machine} />
          ))
        )}
      </SettingsCard>
    </SettingsSection>
  );
}

function MachineRow({
  wsId,
  machine,
}: {
  wsId: string;
  machine: WorkspaceLocalDirectoryMachine;
}) {
  const { t } = useT("settings");
  const daemon = useLocalDaemonStatus();
  const upsert = useUpsertWorkspaceLocalDirectory(wsId);
  const remove = useDeleteWorkspaceLocalDirectory(wsId);

  const saved = machine.directory?.local_path ?? "";
  const [draft, setDraft] = useState(saved);
  const [seededFor, setSeededFor] = useState(saved);
  if (saved !== seededFor) {
    // Server value changed under us (another window, a fresh fetch). Adopt it
    // rather than keeping a stale draft — render-phase state sync, no effect.
    setSeededFor(saved);
    setDraft(saved);
  }

  const isThisMachine =
    daemon.daemonId !== null && daemon.daemonId === machine.daemon_id;
  const canBrowse = isDesktopShell() && isThisMachine;
  const trimmed = draft.trim();
  const dirty = trimmed !== saved;
  const busy = upsert.isPending || remove.isPending;

  async function save(path: string) {
    const next = path.trim();
    if (!next) return;
    try {
      await upsert.mutateAsync({
        daemonId: machine.daemon_id,
        data: { local_path: next },
      });
      toast.success(t(($) => $.local_directory.toast_saved));
    } catch {
      toast.error(t(($) => $.local_directory.toast_save_failed));
    }
  }

  async function handleBrowse() {
    const picked = await pickDirectory(saved || undefined);
    if (!picked.ok) {
      if (picked.reason && picked.reason !== "cancelled") {
        toast.error(picked.error ?? t(($) => $.local_directory.toast_pick_failed));
      }
      return;
    }
    const path = picked.path ?? "";
    const validation = await validateLocalDirectory(path);
    if (!validation.ok) {
      toast.error(
        validationMessage(validation, {
          not_absolute: t(($) => $.local_directory.validate_not_absolute),
          not_found: t(($) => $.local_directory.validate_not_found),
          not_a_directory: t(($) => $.local_directory.validate_not_a_directory),
          not_readable: t(($) => $.local_directory.validate_not_readable),
          not_writable: t(($) => $.local_directory.validate_not_writable),
          fallback: t(($) => $.local_directory.toast_pick_failed),
        }),
      );
      return;
    }
    await save(path);
  }

  async function handleClear() {
    try {
      await remove.mutateAsync(machine.daemon_id);
      toast.success(t(($) => $.local_directory.toast_cleared));
    } catch {
      toast.error(t(($) => $.local_directory.toast_clear_failed));
    }
  }

  return (
    <SettingsRow
      align="start"
      size="text"
      label={
        <span className="inline-flex flex-wrap items-center gap-2">
          {machine.name || machine.daemon_id}
          {isThisMachine ? (
            <span className="rounded-sm bg-muted px-1.5 py-0.5 text-caption font-normal text-muted-foreground">
              {t(($) => $.local_directory.this_machine)}
            </span>
          ) : null}
        </span>
      }
      description={
        saved
          ? t(($) => $.local_directory.row_description_set)
          : t(($) => $.local_directory.row_description_unset)
      }
    >
      <div className="flex flex-col gap-2">
        <div className="flex items-center gap-2">
          <Input
            value={draft}
            spellCheck={false}
            autoComplete="off"
            disabled={busy}
            placeholder={t(($) => $.local_directory.path_placeholder)}
            aria-label={t(($) => $.local_directory.path_aria)}
            onChange={(e) => setDraft(e.target.value)}
          />
          {canBrowse ? (
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={busy}
              onClick={handleBrowse}
            >
              <FolderOpen className="h-4 w-4" />
              {t(($) => $.local_directory.browse)}
            </Button>
          ) : null}
        </div>
        <div className="flex items-center gap-2">
          <Button
            type="button"
            size="sm"
            disabled={!dirty || !trimmed || busy}
            onClick={() => save(trimmed)}
          >
            {upsert.isPending ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : null}
            {t(($) => $.local_directory.save)}
          </Button>
          {saved ? (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={busy}
              onClick={handleClear}
            >
              {t(($) => $.local_directory.clear)}
            </Button>
          ) : null}
        </div>
      </div>
    </SettingsRow>
  );
}

/** Maps the desktop preload's validation reason onto a translated message.
 *  Mirrors the project resource flow so the same bad folder reads the same in
 *  both places. */
function validationMessage(
  result: ValidateLocalDirectoryResult,
  strings: {
    not_absolute: string;
    not_found: string;
    not_a_directory: string;
    not_readable: string;
    not_writable: string;
    fallback: string;
  },
): string {
  switch (result.reason) {
    case "not_absolute":
      return strings.not_absolute;
    case "not_found":
      return strings.not_found;
    case "not_a_directory":
      return strings.not_a_directory;
    case "not_readable":
      return strings.not_readable;
    case "not_writable":
      return strings.not_writable;
    default:
      return strings.fallback;
  }
}
