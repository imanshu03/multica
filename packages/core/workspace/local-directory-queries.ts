import { queryOptions, useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "../api";
import type {
  ListWorkspaceLocalDirectoriesResponse,
  UpsertWorkspaceLocalDirectoryRequest,
} from "../types";
import { workspaceKeys } from "./queries";

export const workspaceLocalDirectoryKeys = {
  list: (wsId: string) =>
    [...workspaceKeys.all(wsId), "local-directories"] as const,
};

/**
 * The caller's own machines in this workspace, each with the folder its agent
 * tasks run inside. The server never returns another member's machine, so this
 * is safe to render for any workspace member.
 */
export function workspaceLocalDirectoriesOptions(wsId: string) {
  return queryOptions({
    queryKey: workspaceLocalDirectoryKeys.list(wsId),
    queryFn: () => api.listWorkspaceLocalDirectories(wsId),
    select: (data: ListWorkspaceLocalDirectoriesResponse) => data.machines,
  });
}

/**
 * Points a machine at a folder. Deliberately not optimistic: the daemon
 * validates the path (exists, is a directory, readable/writable, not a
 * protected root) only when it next runs a task, so the server response is the
 * first honest confirmation the value was accepted at all.
 */
export function useUpsertWorkspaceLocalDirectory(wsId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      daemonId,
      data,
    }: {
      daemonId: string;
      data: UpsertWorkspaceLocalDirectoryRequest;
    }) => api.upsertWorkspaceLocalDirectory(wsId, daemonId, data),
    onSettled: () => {
      qc.invalidateQueries({
        queryKey: workspaceLocalDirectoryKeys.list(wsId),
      });
    },
  });
}

/** Clears a machine's folder; its tasks fall back to the managed workdir,
 *  unless their project pins its own local_directory for the same machine. */
export function useDeleteWorkspaceLocalDirectory(wsId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (daemonId: string) =>
      api.deleteWorkspaceLocalDirectory(wsId, daemonId),
    onSettled: () => {
      qc.invalidateQueries({
        queryKey: workspaceLocalDirectoryKeys.list(wsId),
      });
    },
  });
}
