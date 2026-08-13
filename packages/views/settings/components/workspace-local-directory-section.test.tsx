import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nProvider } from "@multica/core/i18n/react";
import enCommon from "../../locales/en/common.json";
import enSettings from "../../locales/en/settings.json";

type Machine = {
  daemon_id: string;
  name: string;
  device_info: string;
  status: string;
  last_seen_at: string | null;
  directory: { local_path: string; label: string | null } | null;
};

const machinesRef = vi.hoisted(() => ({
  current: [] as Machine[],
  isLoading: false,
}));
const daemonRef = vi.hoisted(() => ({ current: null as string | null }));
const desktopRef = vi.hoisted(() => ({ current: false }));
const mockUpsert = vi.hoisted(() => vi.fn());
const mockDelete = vi.hoisted(() => vi.fn());
const mockPickDirectory = vi.hoisted(() => vi.fn());
const mockValidateDirectory = vi.hoisted(() => vi.fn());

vi.mock("@tanstack/react-query", () => ({
  useQuery: () => ({
    data: machinesRef.current,
    isLoading: machinesRef.isLoading,
  }),
}));

vi.mock("@multica/core/workspace/local-directory-queries", () => ({
  workspaceLocalDirectoriesOptions: (wsId: string) => ({
    queryKey: ["workspaces", wsId, "local-directories"],
  }),
  useUpsertWorkspaceLocalDirectory: () => ({
    mutateAsync: mockUpsert,
    isPending: false,
  }),
  useDeleteWorkspaceLocalDirectory: () => ({
    mutateAsync: mockDelete,
    isPending: false,
  }),
}));

vi.mock("../../platform", () => ({
  isDesktopShell: () => desktopRef.current,
  pickDirectory: (...args: unknown[]) => mockPickDirectory(...args),
  validateLocalDirectory: (...args: unknown[]) => mockValidateDirectory(...args),
  useLocalDaemonStatus: () => ({
    daemonId: daemonRef.current,
    deviceName: null,
    running: daemonRef.current !== null,
  }),
}));

vi.mock("sonner", () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}));

import { WorkspaceLocalDirectorySection } from "./workspace-local-directory-section";

const TEST_RESOURCES = { en: { common: enCommon, settings: enSettings } };

function I18nWrapper({ children }: { children: ReactNode }) {
  return (
    <I18nProvider locale="en" resources={TEST_RESOURCES}>
      {children}
    </I18nProvider>
  );
}

function machine(overrides: Partial<Machine> = {}): Machine {
  return {
    daemon_id: "daemon-a",
    name: "Alice's MacBook",
    device_info: "darwin/arm64",
    status: "online",
    last_seen_at: null,
    directory: null,
    ...overrides,
  };
}

describe("WorkspaceLocalDirectorySection", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    machinesRef.current = [];
    machinesRef.isLoading = false;
    daemonRef.current = null;
    desktopRef.current = false;
    mockUpsert.mockResolvedValue({});
    mockDelete.mockResolvedValue(undefined);
  });

  // A user who has never run a daemon has no machine to configure; an empty
  // card would be a dead end offering no action.
  it("renders nothing when the user has no machines", () => {
    const { container } = render(
      <WorkspaceLocalDirectorySection wsId="ws-1" />,
      { wrapper: I18nWrapper },
    );
    expect(container).toBeEmptyDOMElement();
  });

  it("shows the configured path and marks the current machine", () => {
    machinesRef.current = [
      machine({ directory: { local_path: "/Users/alice/code/app", label: null } }),
      machine({ daemon_id: "daemon-b", name: "Linux box", status: "offline" }),
    ];
    daemonRef.current = "daemon-a";

    render(<WorkspaceLocalDirectorySection wsId="ws-1" />, {
      wrapper: I18nWrapper,
    });

    expect(screen.getByDisplayValue("/Users/alice/code/app")).toBeTruthy();
    expect(screen.getByText("Alice's MacBook")).toBeTruthy();
    expect(screen.getByText("Linux box")).toBeTruthy();
    // Only the daemon matching this device is badged.
    expect(screen.getAllByText("This machine")).toHaveLength(1);
  });

  // Save is the whole point of the row; it must send the trimmed path scoped
  // to that row's daemon, never to whichever machine happens to be first.
  it("saves the typed path against the row's own daemon", async () => {
    const user = userEvent.setup();
    machinesRef.current = [machine({ daemon_id: "daemon-b", name: "Linux box" })];

    render(<WorkspaceLocalDirectorySection wsId="ws-1" />, {
      wrapper: I18nWrapper,
    });

    await user.type(
      screen.getByLabelText("Agent working folder path"),
      "  /home/alice/src  ",
    );
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(mockUpsert).toHaveBeenCalledWith({
        daemonId: "daemon-b",
        data: { local_path: "/home/alice/src" },
      });
    });
  });

  // Save stays disabled until the draft actually differs, so a stray click
  // can't re-PUT the value that is already stored.
  it("disables Save until the path changes", async () => {
    const user = userEvent.setup();
    machinesRef.current = [
      machine({ directory: { local_path: "/Users/alice/code/app", label: null } }),
    ];

    render(<WorkspaceLocalDirectorySection wsId="ws-1" />, {
      wrapper: I18nWrapper,
    });

    const save = screen.getByRole("button", { name: "Save" });
    expect(save.hasAttribute("disabled")).toBe(true);

    await user.type(screen.getByLabelText("Agent working folder path"), "/x");
    expect(
      screen.getByRole("button", { name: "Save" }).hasAttribute("disabled"),
    ).toBe(false);
  });

  it("clears the folder for that machine", async () => {
    const user = userEvent.setup();
    machinesRef.current = [
      machine({ directory: { local_path: "/Users/alice/code/app", label: null } }),
    ];

    render(<WorkspaceLocalDirectorySection wsId="ws-1" />, {
      wrapper: I18nWrapper,
    });

    await user.click(screen.getByRole("button", { name: "Clear" }));
    await waitFor(() => expect(mockDelete).toHaveBeenCalledWith("daemon-a"));
  });

  // Clear would be a no-op — there is nothing stored — so it must not appear.
  it("offers no Clear when nothing is configured", () => {
    machinesRef.current = [machine()];
    render(<WorkspaceLocalDirectorySection wsId="ws-1" />, {
      wrapper: I18nWrapper,
    });
    expect(screen.queryByRole("button", { name: "Clear" })).toBeNull();
  });

  // The native picker can only reach the filesystem of the machine the app is
  // running on, so Browse must not appear on a row describing another computer.
  it("only offers Browse on the desktop app for the local machine", () => {
    desktopRef.current = true;
    daemonRef.current = "daemon-a";
    machinesRef.current = [
      machine(),
      machine({ daemon_id: "daemon-b", name: "Linux box" }),
    ];

    render(<WorkspaceLocalDirectorySection wsId="ws-1" />, {
      wrapper: I18nWrapper,
    });

    expect(screen.getAllByRole("button", { name: "Browse" })).toHaveLength(1);
  });

  it("hides Browse on web even for the current machine", () => {
    desktopRef.current = false;
    daemonRef.current = "daemon-a";
    machinesRef.current = [machine()];

    render(<WorkspaceLocalDirectorySection wsId="ws-1" />, {
      wrapper: I18nWrapper,
    });

    expect(screen.queryByRole("button", { name: "Browse" })).toBeNull();
  });

  // A folder the daemon cannot use must never reach the server: the failure
  // would otherwise only surface later, as a failed agent run.
  it("does not save a picked directory that fails validation", async () => {
    const user = userEvent.setup();
    desktopRef.current = true;
    daemonRef.current = "daemon-a";
    machinesRef.current = [machine()];
    mockPickDirectory.mockResolvedValue({ ok: true, path: "/Users/alice/nope" });
    mockValidateDirectory.mockResolvedValue({ ok: false, reason: "not_writable" });

    render(<WorkspaceLocalDirectorySection wsId="ws-1" />, {
      wrapper: I18nWrapper,
    });

    await user.click(screen.getByRole("button", { name: "Browse" }));
    await waitFor(() => expect(mockValidateDirectory).toHaveBeenCalled());
    expect(mockUpsert).not.toHaveBeenCalled();
  });

  it("saves a picked directory that passes validation", async () => {
    const user = userEvent.setup();
    desktopRef.current = true;
    daemonRef.current = "daemon-a";
    machinesRef.current = [machine()];
    mockPickDirectory.mockResolvedValue({ ok: true, path: "/Users/alice/code" });
    mockValidateDirectory.mockResolvedValue({ ok: true });

    render(<WorkspaceLocalDirectorySection wsId="ws-1" />, {
      wrapper: I18nWrapper,
    });

    await user.click(screen.getByRole("button", { name: "Browse" }));
    await waitFor(() => {
      expect(mockUpsert).toHaveBeenCalledWith({
        daemonId: "daemon-a",
        data: { local_path: "/Users/alice/code" },
      });
    });
  });

  // Cancelling the OS dialog is a normal outcome, not an error.
  it("does nothing when the picker is cancelled", async () => {
    const user = userEvent.setup();
    desktopRef.current = true;
    daemonRef.current = "daemon-a";
    machinesRef.current = [machine()];
    mockPickDirectory.mockResolvedValue({ ok: false, reason: "cancelled" });

    render(<WorkspaceLocalDirectorySection wsId="ws-1" />, {
      wrapper: I18nWrapper,
    });

    await user.click(screen.getByRole("button", { name: "Browse" }));
    await waitFor(() => expect(mockPickDirectory).toHaveBeenCalled());
    expect(mockValidateDirectory).not.toHaveBeenCalled();
    expect(mockUpsert).not.toHaveBeenCalled();
  });
});
