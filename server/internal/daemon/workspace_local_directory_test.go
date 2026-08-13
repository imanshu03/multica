package daemon

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

const testDaemonID = "daemon-abc"

func projectLocalDirectoryResource(t *testing.T, path, daemonID string) ProjectResourceData {
	t.Helper()
	ref, err := json.Marshal(localDirectoryRef{LocalPath: path, DaemonID: daemonID})
	if err != nil {
		t.Fatalf("marshal local_directory ref: %v", err)
	}
	return ProjectResourceData{
		ID:           "resource-1",
		ResourceType: localDirectoryResourceType,
		ResourceRef:  ref,
	}
}

// TestWorkspaceLocalDirectoryUsedWhenNoProjectResource is the core of the
// feature: a task whose project carries no local_directory still runs in the
// workspace folder.
func TestWorkspaceLocalDirectoryUsedWhenNoProjectResource(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	task := Task{
		WorkspaceLocalDirectory: &WorkspaceLocalDirectoryData{
			LocalPath: dir,
			DaemonID:  testDaemonID,
		},
	}

	assignment, err := localDirectoryAssignmentForTask(task, testDaemonID)
	if err != nil {
		t.Fatalf("resolve assignment: %v", err)
	}
	if assignment == nil {
		t.Fatal("expected the workspace folder to produce an assignment, got nil")
	}
	if assignment.AbsPath != filepath.Clean(dir) {
		t.Fatalf("AbsPath = %q, want %q", assignment.AbsPath, filepath.Clean(dir))
	}
	if assignment.RealPath == "" {
		t.Fatal("RealPath must be set so the path mutex has a key")
	}
	if assignment.Ref.DaemonID != testDaemonID {
		t.Fatalf("Ref.DaemonID = %q, want %q", assignment.Ref.DaemonID, testDaemonID)
	}
}

// TestProjectResourceOverridesWorkspaceLocalDirectory pins the precedence the
// feature was specified with: the more specific scope wins, so an existing
// project local_directory keeps working unchanged after a workspace folder is
// introduced.
func TestProjectResourceOverridesWorkspaceLocalDirectory(t *testing.T) {
	t.Parallel()

	projectDir := t.TempDir()
	workspaceDir := t.TempDir()
	task := Task{
		ProjectResources: []ProjectResourceData{
			projectLocalDirectoryResource(t, projectDir, testDaemonID),
		},
		WorkspaceLocalDirectory: &WorkspaceLocalDirectoryData{
			LocalPath: workspaceDir,
			DaemonID:  testDaemonID,
		},
	}

	assignment, err := localDirectoryAssignmentForTask(task, testDaemonID)
	if err != nil {
		t.Fatalf("resolve assignment: %v", err)
	}
	if assignment == nil {
		t.Fatal("expected an assignment, got nil")
	}
	if assignment.AbsPath != filepath.Clean(projectDir) {
		t.Fatalf("AbsPath = %q, want the project resource path %q", assignment.AbsPath, filepath.Clean(projectDir))
	}
}

// TestWorkspaceLocalDirectoryUsedWhenProjectResourceIsForAnotherDaemon covers
// the mixed case: the project has a local_directory, but it belongs to a
// different machine. This daemon must fall through to the workspace folder
// rather than treating the foreign resource as "a project folder exists".
func TestWorkspaceLocalDirectoryUsedWhenProjectResourceIsForAnotherDaemon(t *testing.T) {
	t.Parallel()

	workspaceDir := t.TempDir()
	task := Task{
		ProjectResources: []ProjectResourceData{
			projectLocalDirectoryResource(t, "/somewhere/else", "daemon-other"),
		},
		WorkspaceLocalDirectory: &WorkspaceLocalDirectoryData{
			LocalPath: workspaceDir,
			DaemonID:  testDaemonID,
		},
	}

	assignment, err := localDirectoryAssignmentForTask(task, testDaemonID)
	if err != nil {
		t.Fatalf("resolve assignment: %v", err)
	}
	if assignment == nil {
		t.Fatal("expected the workspace folder to apply, got nil")
	}
	if assignment.AbsPath != filepath.Clean(workspaceDir) {
		t.Fatalf("AbsPath = %q, want %q", assignment.AbsPath, filepath.Clean(workspaceDir))
	}
}

// TestWorkspaceLocalDirectoryIgnoredForOtherDaemon guards the fail-safe: a
// folder stamped for a different daemon must never be used, because the path
// describes a directory on someone else's machine.
func TestWorkspaceLocalDirectoryIgnoredForOtherDaemon(t *testing.T) {
	t.Parallel()

	task := Task{
		WorkspaceLocalDirectory: &WorkspaceLocalDirectoryData{
			LocalPath: t.TempDir(),
			DaemonID:  "daemon-other",
		},
	}

	assignment, err := localDirectoryAssignmentForTask(task, testDaemonID)
	if err != nil {
		t.Fatalf("resolve assignment: %v", err)
	}
	if assignment != nil {
		t.Fatalf("expected no assignment for a foreign daemon, got %q", assignment.AbsPath)
	}
}

// TestWorkspaceLocalDirectorySkippedForLeaderTask keeps squad leaders out of
// the user's tree for the same reason project resources already do: a leader
// coordinates, and must not hold the path mutex while its workers want it.
func TestWorkspaceLocalDirectorySkippedForLeaderTask(t *testing.T) {
	t.Parallel()

	task := Task{
		IsLeaderTask: true,
		WorkspaceLocalDirectory: &WorkspaceLocalDirectoryData{
			LocalPath: t.TempDir(),
			DaemonID:  testDaemonID,
		},
	}

	assignment, err := localDirectoryAssignmentForTask(task, testDaemonID)
	if err != nil {
		t.Fatalf("resolve assignment: %v", err)
	}
	if assignment != nil {
		t.Fatalf("leader task must not bind a local directory, got %q", assignment.AbsPath)
	}
}

// TestWorkspaceLocalDirectoryRejectsRelativePath surfaces a malformed stored
// path on the task instead of silently running somewhere else — the user set a
// folder and is entitled to find out it was unusable.
func TestWorkspaceLocalDirectoryRejectsRelativePath(t *testing.T) {
	t.Parallel()

	task := Task{
		WorkspaceLocalDirectory: &WorkspaceLocalDirectoryData{
			LocalPath: "relative/path",
			DaemonID:  testDaemonID,
		},
	}

	if _, err := localDirectoryAssignmentForTask(task, testDaemonID); err == nil {
		t.Fatal("expected an error for a relative workspace folder")
	} else if !strings.Contains(err.Error(), "must be absolute") {
		t.Fatalf("error = %v, want an absolute-path complaint", err)
	}
}

// TestWorkspaceLocalDirectoryMissingDaemonIDErrors: an unscoped path is not
// safe to guess at, because there is no way to tell whose machine it describes.
func TestWorkspaceLocalDirectoryMissingDaemonIDErrors(t *testing.T) {
	t.Parallel()

	task := Task{
		WorkspaceLocalDirectory: &WorkspaceLocalDirectoryData{
			LocalPath: t.TempDir(),
			DaemonID:  "  ",
		},
	}

	if _, err := localDirectoryAssignmentForTask(task, testDaemonID); err == nil {
		t.Fatal("expected an error when the workspace folder carries no daemon_id")
	}
}

// TestWorkspaceLocalDirectoryVetoesPriorWorkdirReuse: reuse is only valid for
// daemon-managed workdirs. A task running in the user's own folder must take
// the same non-reuse path a project local_directory already takes, or the GC
// loop loses the envRoot association.
func TestWorkspaceLocalDirectoryVetoesPriorWorkdirReuse(t *testing.T) {
	t.Parallel()

	workspaceDir := t.TempDir()
	task := Task{
		PriorWorkDir: t.TempDir(),
		WorkspaceLocalDirectory: &WorkspaceLocalDirectoryData{
			LocalPath: workspaceDir,
			DaemonID:  testDaemonID,
		},
	}
	assignment, err := localDirectoryAssignmentForTask(task, testDaemonID)
	if err != nil {
		t.Fatalf("resolve assignment: %v", err)
	}
	if shouldReusePriorWorkdir(task, assignment, t.TempDir()) {
		t.Fatal("a workspace-folder task must not reuse a prior managed workdir")
	}
}
