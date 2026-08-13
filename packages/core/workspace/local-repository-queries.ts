import { queryOptions, useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "../api";
import type {
  CreateWorkspaceLocalRepositoryRequest,
  ListWorkspaceLocalRepositoriesResponse,
} from "../types";
import { workspaceKeys } from "./queries";

export const workspaceLocalRepositoryKeys = {
  list: (wsId: string) =>
    [...workspaceKeys.all(wsId), "local-repositories"] as const,
};

/**
 * The workspace's local repositories — folders already on disk, listed next to
 * the git repositories a project can attach. Workspace-wide: each entry carries
 * `can_manage` so the UI offers rename/remove only on the caller's own
 * machines.
 */
export function workspaceLocalRepositoriesOptions(wsId: string) {
  return queryOptions({
    queryKey: workspaceLocalRepositoryKeys.list(wsId),
    queryFn: () => api.listWorkspaceLocalRepositories(wsId),
    select: (data: ListWorkspaceLocalRepositoriesResponse) => data.repositories,
  });
}

/**
 * Registers a folder as a local repository. Not optimistic: the server derives
 * the default name from the path and can refuse the daemon outright, so its
 * response is the first accurate view of the row.
 */
export function useCreateWorkspaceLocalRepository(wsId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: CreateWorkspaceLocalRepositoryRequest) =>
      api.createWorkspaceLocalRepository(wsId, data),
    onSettled: () => {
      qc.invalidateQueries({ queryKey: workspaceLocalRepositoryKeys.list(wsId) });
    },
  });
}

export function useRenameWorkspaceLocalRepository(wsId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ repositoryId, name }: { repositoryId: string; name: string }) =>
      api.renameWorkspaceLocalRepository(wsId, repositoryId, name),
    onSettled: () => {
      qc.invalidateQueries({ queryKey: workspaceLocalRepositoryKeys.list(wsId) });
    },
  });
}

/** Removes the catalogue entry. Projects that already attached the path keep
 *  their own local_directory resource — this list is where new attachments come
 *  from, not the binding itself. */
export function useDeleteWorkspaceLocalRepository(wsId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (repositoryId: string) =>
      api.deleteWorkspaceLocalRepository(wsId, repositoryId),
    onSettled: () => {
      qc.invalidateQueries({ queryKey: workspaceLocalRepositoryKeys.list(wsId) });
    },
  });
}
