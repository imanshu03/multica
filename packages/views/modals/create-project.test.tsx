import React from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithI18n } from "../test/i18n";

const longRepoUrl =
  "https://github.com/multica-ai/a-very-long-repository-name-that-needs-a-tooltip";
const apiRepoUrl = "https://github.com/multica-ai/api";
const webRepoUrl = "https://github.com/multica-ai/web";

const mockCreateProject = vi.hoisted(() => vi.fn().mockResolvedValue({ id: "p1" }));
const desktopRef = vi.hoisted(() => ({ current: false }));
const daemonRef = vi.hoisted(() => ({ current: null as string | null }));
const workspaceMachinesRef = vi.hoisted(
  () => ({ current: [] as Array<{ daemon_id: string; directory: { local_path: string } | null }> }),
);
const localReposRef = vi.hoisted(
  () => ({
    current: [] as Array<{
      id: string;
      daemon_id: string;
      local_path: string;
      name: string;
      machine_name: string;
    }>,
  }),
);
const mockPickDirectory = vi.hoisted(() => vi.fn());
const mockValidateDirectory = vi.hoisted(() => vi.fn());

vi.mock("@tanstack/react-query", () => ({
  queryOptions: (options: unknown) => options,
  useQuery: (options?: { queryKey?: readonly unknown[] }) => {
    if (options?.queryKey?.includes("local-directories")) {
      return { data: workspaceMachinesRef.current };
    }
    if (options?.queryKey?.includes("local-repositories")) {
      return { data: localReposRef.current };
    }
    return { data: [] };
  },
}));

vi.mock("@multica/core/workspace/local-directory-queries", () => ({
  workspaceLocalDirectoriesOptions: (wsId: string) => ({
    queryKey: ["workspaces", wsId, "local-directories"],
  }),
}));

vi.mock("@multica/core/workspace/local-repository-queries", () => ({
  workspaceLocalRepositoriesOptions: (wsId: string) => ({
    queryKey: ["workspaces", wsId, "local-repositories"],
  }),
}));

vi.mock("../platform/local-directory", () => ({
  isDesktopShell: () => desktopRef.current,
  pickDirectory: (...args: unknown[]) => mockPickDirectory(...args),
  validateLocalDirectory: (...args: unknown[]) => mockValidateDirectory(...args),
}));

vi.mock("../platform/use-local-daemon-status", () => ({
  useLocalDaemonStatus: () => ({
    daemonId: daemonRef.current,
    deviceName: "Test Mac",
    running: daemonRef.current !== null,
  }),
}));

vi.mock("@multica/core/projects/mutations", () => ({
  useCreateProject: () => ({ mutateAsync: mockCreateProject }),
}));

vi.mock("@multica/core/projects", () => ({
  useProjectDraftStore: (selector: (state: unknown) => unknown) =>
    selector({
      draft: {
        title: "",
        description: "",
        status: "planned",
        priority: "medium",
        leadType: undefined,
        leadId: undefined,
        icon: undefined,
      },
      setDraft: vi.fn(),
      clearDraft: vi.fn(),
    }),
}));

vi.mock("@multica/core/hooks", () => ({
  useWorkspaceId: () => "workspace-1",
}));

vi.mock("@multica/core/paths", () => ({
  useCurrentWorkspace: () => ({
    id: "workspace-1",
    name: "Test Workspace",
    slug: "test-workspace",
    repos: [{ url: longRepoUrl }, { url: apiRepoUrl }, { url: webRepoUrl }],
  }),
  useWorkspacePaths: () => ({
    projectDetail: (id: string) => `/test-workspace/projects/${id}`,
  }),
}));

vi.mock("@multica/core/workspace/queries", () => ({
  memberListOptions: () => ({ queryKey: ["members"], queryFn: vi.fn() }),
  agentListOptions: () => ({ queryKey: ["agents"], queryFn: vi.fn() }),
  // The workspace-folder prefill derives its query key from workspaceKeys.all.
  workspaceKeys: { all: (wsId: string) => ["workspaces", wsId] },
}));

vi.mock("@multica/core/workspace/hooks", () => ({
  useActorName: () => ({ getActorName: vi.fn() }),
}));

vi.mock("../navigation", () => ({
  useNavigation: () => ({ push: vi.fn() }),
}));

vi.mock("../editor", () => {
  // The modal calls descEditorRef.current.getMarkdown() inside handleSubmit, so
  // the stub has to expose that imperative handle — a bare <textarea> ref makes
  // submit throw before the create mutation is reached.
  const ContentEditor = React.forwardRef<
    { getMarkdown: () => string },
    { placeholder?: string }
  >(({ placeholder }, ref) => {
    React.useImperativeHandle(ref, () => ({ getMarkdown: () => "" }));
    return <textarea placeholder={placeholder} />;
  });
  ContentEditor.displayName = "ContentEditor";

  return {
    ContentEditor,
    TitleEditor: ({
      placeholder,
      onChange,
    }: {
      placeholder?: string;
      onChange?: (value: string) => void;
    }) => <input placeholder={placeholder} onChange={(e) => onChange?.(e.target.value)} />,
  };
});

vi.mock("../issues/components/priority-icon", () => ({
  PriorityIcon: () => <span data-testid="priority-icon" />,
}));

vi.mock("../common/actor-avatar", () => ({
  ActorAvatar: () => <span data-testid="actor-avatar" />,
}));

// Stub the date pickers so this test doesn't pull the real Calendar (and its
// buttonVariants import) into the modal's module graph; the pickers have their
// own test. The stubs render the placeholder label so the pills are assertable.
vi.mock("../projects/components/project-start-date-picker", () => ({
  ProjectStartDatePicker: () => <button type="button">Start date</button>,
}));

vi.mock("../projects/components/project-due-date-picker", () => ({
  ProjectDueDatePicker: () => <button type="button">Due date</button>,
}));

vi.mock("@multica/ui/components/ui/dialog", () => ({
  Dialog: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogTitle: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));

vi.mock("@multica/ui/components/ui/dropdown-menu", () => ({
  DropdownMenu: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  DropdownMenuTrigger: ({ render }: { render: React.ReactNode }) => <>{render}</>,
  DropdownMenuContent: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  DropdownMenuItem: ({
    children,
    onClick,
  }: {
    children: React.ReactNode;
    onClick?: () => void;
  }) => (
    <button type="button" onClick={onClick}>
      {children}
    </button>
  ),
}));

vi.mock("@multica/ui/components/ui/popover", () => ({
  Popover: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  PopoverTrigger: ({ render }: { render: React.ReactNode }) => <>{render}</>,
  PopoverContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));

vi.mock("@multica/ui/components/ui/tooltip", () => ({
  Tooltip: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  TooltipTrigger: ({ render }: { render: React.ReactNode }) => <>{render}</>,
  TooltipContent: ({ children }: { children: React.ReactNode }) => (
    <div role="tooltip">{children}</div>
  ),
}));

vi.mock("@multica/ui/components/ui/button", () => ({
  Button: ({
    children,
    disabled,
    onClick,
    type = "button",
  }: {
    children: React.ReactNode;
    disabled?: boolean;
    onClick?: () => void;
    type?: "button" | "submit" | "reset";
  }) => (
    <button type={type} disabled={disabled} onClick={onClick}>
      {children}
    </button>
  ),
}));

vi.mock("@multica/ui/components/common/emoji-picker", () => ({
  EmojiPicker: () => null,
}));

vi.mock("@multica/ui/lib/utils", () => ({
  cn: (...values: Array<string | false | null | undefined>) =>
    values.filter(Boolean).join(" "),
}));

vi.mock("sonner", () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
  },
}));

import { CreateProjectModal } from "./create-project";

describe("CreateProjectModal", () => {
  it("exposes full repository URLs in the repository picker", () => {
    render(<CreateProjectModal onClose={vi.fn()} />);

    // The Tooltip is the single reveal mechanism. A native `title` carrying the
    // same URL would stack a browser tooltip on top of it (MUL-4836).
    expect(screen.getByRole("tooltip", { name: longRepoUrl })).toBeInTheDocument();
    expect(screen.queryByTitle(longRepoUrl)).toBeNull();
  });

  it("reveals the start/due date pickers from the ⋯ overflow menu", async () => {
    const user = userEvent.setup();
    renderWithI18n(<CreateProjectModal onClose={vi.fn()} />);

    // Dates are collapsed behind the overflow by default (progressive disclosure).
    expect(screen.queryByRole("button", { name: "Start date" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Due date" })).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /Set start date/ }));
    expect(screen.getByRole("button", { name: "Start date" })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /Set due date/ }));
    expect(screen.getByRole("button", { name: "Due date" })).toBeInTheDocument();
  });

  it("filters workspace repositories by search text", async () => {
    const user = userEvent.setup();

    renderWithI18n(<CreateProjectModal onClose={vi.fn()} />);

    const repoSearchInput = screen.getByRole("textbox", { name: "Search repositories..." });

    await user.type(repoSearchInput, "api");

    expect(
      screen.getByRole("button", { name: (name) => name.includes(apiRepoUrl) }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: (name) => name.includes(webRepoUrl) }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: (name) => name.includes(longRepoUrl) }),
    ).not.toBeInTheDocument();

    await user.clear(repoSearchInput);
    await user.type(repoSearchInput, "no-match");

    expect(screen.getByText("No repositories match your search.")).toBeInTheDocument();
  });
});

describe("CreateProjectModal — local folder", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockCreateProject.mockResolvedValue({ id: "p1" });
    desktopRef.current = true;
    daemonRef.current = "daemon-a";
    workspaceMachinesRef.current = [];
    localReposRef.current = [];
  });

  async function fillTitleAndSubmit(user: ReturnType<typeof userEvent.setup>) {
    await user.type(screen.getByPlaceholderText("Project title"), "Payments");
    await user.click(screen.getByRole("button", { name: "Create Project" }));
  }

  // The workspace folder is the common answer, so a new project starts from it
  // rather than making the user re-pick the same directory every time.
  it("prefills the local folder from the workspace folder for this machine", async () => {
    const user = userEvent.setup();
    workspaceMachinesRef.current = [
      { daemon_id: "daemon-a", directory: { local_path: "/Users/me/code/multica" } },
    ];

    renderWithI18n(<CreateProjectModal onClose={vi.fn()} />);
    expect(screen.getByText("/Users/me/code/multica")).toBeInTheDocument();

    await fillTitleAndSubmit(user);
    expect(mockCreateProject).toHaveBeenCalledWith(
      expect.objectContaining({
        resources: [
          {
            resource_type: "local_directory",
            resource_ref: {
              local_path: "/Users/me/code/multica",
              daemon_id: "daemon-a",
            },
          },
        ],
      }),
    );
  });

  // On desktop the user is sitting at a specific computer. A folder registered
  // on a DIFFERENT machine of theirs must not seed the field, or the project
  // silently binds to the wrong box.
  it("does not prefill from a folder registered on a different machine", () => {
    workspaceMachinesRef.current = [
      { daemon_id: "daemon-other", directory: { local_path: "/home/them/src" } },
    ];
    renderWithI18n(<CreateProjectModal onClose={vi.fn()} />);
    expect(screen.queryByText("/home/them/src")).not.toBeInTheDocument();
  });

  // On web there is no local daemon, so "this machine" does not exist. With
  // exactly one registered folder the choice is unambiguous, and refusing to
  // prefill would leave web users with nothing.
  it("prefills from the only registered folder when there is no local daemon", () => {
    desktopRef.current = false;
    daemonRef.current = null;
    workspaceMachinesRef.current = [
      { daemon_id: "daemon-a", directory: { local_path: "/Users/me/code/multica" } },
    ];
    renderWithI18n(<CreateProjectModal onClose={vi.fn()} />);
    expect(screen.getByText("/Users/me/code/multica")).toBeInTheDocument();
  });

  // Several folders and no local daemon: any pick would be a guess.
  it("does not prefill on web when several machines have folders", () => {
    desktopRef.current = false;
    daemonRef.current = null;
    workspaceMachinesRef.current = [
      { daemon_id: "daemon-a", directory: { local_path: "/Users/me/a" } },
      { daemon_id: "daemon-b", directory: { local_path: "/Users/me/b" } },
    ];
    renderWithI18n(<CreateProjectModal onClose={vi.fn()} />);
    expect(screen.queryByText("/Users/me/a")).not.toBeInTheDocument();
    expect(screen.queryByText("/Users/me/b")).not.toBeInTheDocument();
  });

  // Clearing is a deliberate "don't pin this project"; re-seeding would fight
  // the user on the next render.
  it("keeps the folder cleared once the user clears it", async () => {
    const user = userEvent.setup();
    workspaceMachinesRef.current = [
      { daemon_id: "daemon-a", directory: { local_path: "/Users/me/code/multica" } },
    ];

    renderWithI18n(<CreateProjectModal onClose={vi.fn()} />);
    // The Clear control lives in the local pane; the popover opens on the
    // repos pane by default.
    await user.click(screen.getByRole("button", { name: "Local directory" }));
    await user.click(screen.getByRole("button", { name: "Clear" }));
    expect(screen.queryByText("/Users/me/code/multica")).not.toBeInTheDocument();

    await fillTitleAndSubmit(user);
    expect(mockCreateProject).toHaveBeenCalledWith(
      expect.objectContaining({ resources: undefined }),
    );
  });

  // The whole point of dropping the binary source mode: a project may check out
  // git repos AND run in a local directory.
  it("attaches git repos and a local folder together", async () => {
    const user = userEvent.setup();
    workspaceMachinesRef.current = [
      { daemon_id: "daemon-a", directory: { local_path: "/Users/me/code/multica" } },
    ];

    renderWithI18n(<CreateProjectModal onClose={vi.fn()} />);
    await user.click(screen.getByRole("button", { name: new RegExp(apiRepoUrl) }));
    await fillTitleAndSubmit(user);

    const payload = mockCreateProject.mock.calls[0]?.[0] as {
      resources?: Array<{ resource_type: string }>;
    };
    expect(payload.resources?.map((r) => r.resource_type)).toEqual([
      "github_repo",
      "local_directory",
    ]);
  });
});


describe("CreateProjectModal — local repositories on web", () => {
  // Once a repository is selected, the trigger pill echoes its name too, so a
  // bare /multica/ query matches two buttons. Rows are addressed by their full
  // accessible name, which includes the machine.
  const repoRow = (name: string) =>
    screen.getByRole("button", { name: `${name} Imanshus-M4.local` });

  beforeEach(() => {
    vi.clearAllMocks();
    mockCreateProject.mockResolvedValue({ id: "p1" });
    // Web: no Electron shell and no local daemon at all.
    desktopRef.current = false;
    daemonRef.current = null;
    workspaceMachinesRef.current = [];
    localReposRef.current = [
      {
        id: "repo-1",
        daemon_id: "daemon-a",
        local_path: "/Users/me/code/multica",
        name: "multica",
        machine_name: "Imanshus-M4.local",
      },
    ];
  });

  // The bug this fixes: on web the source tabs were hidden behind
  // isDesktopShell(), so sourceMode could never leave "repos" and no local
  // folder was reachable at all.
  it("offers the local pane on web", async () => {
    const user = userEvent.setup();
    renderWithI18n(<CreateProjectModal onClose={vi.fn()} />);

    await user.click(screen.getByRole("button", { name: "Local directory" }));
    expect(screen.getByText("multica")).toBeInTheDocument();
    expect(screen.getByText("Imanshus-M4.local")).toBeInTheDocument();
  });

  // An onboarded repository carries its own daemon_id, which is exactly what
  // lets a browser — with no local daemon — bind the resource to a machine.
  it("attaches a local repository using its own machine", async () => {
    const user = userEvent.setup();
    renderWithI18n(<CreateProjectModal onClose={vi.fn()} />);

    await user.click(screen.getByRole("button", { name: "Local directory" }));
    await user.click(repoRow("multica"));
    await user.type(screen.getByPlaceholderText("Project title"), "Payments");
    await user.click(screen.getByRole("button", { name: "Create Project" }));

    await waitFor(() => {
      expect(mockCreateProject).toHaveBeenCalledWith(
        expect.objectContaining({
          resources: [
            {
              resource_type: "local_directory",
              resource_ref: {
                local_path: "/Users/me/code/multica",
                daemon_id: "daemon-a",
                label: "multica",
              },
            },
          ],
        }),
      );
    });
  });

  // Only one local_directory may be attached per machine per project — the
  // server refuses a second — so a second pick must replace, never add.
  it("keeps the local selection single", async () => {
    const user = userEvent.setup();
    localReposRef.current = [
      ...localReposRef.current,
      {
        id: "repo-2",
        daemon_id: "daemon-a",
        local_path: "/Users/me/code/other",
        name: "other",
        machine_name: "Imanshus-M4.local",
      },
    ];
    renderWithI18n(<CreateProjectModal onClose={vi.fn()} />);

    await user.click(screen.getByRole("button", { name: "Local directory" }));
    await user.click(repoRow("multica"));
    await user.click(repoRow("other"));
    await user.type(screen.getByPlaceholderText("Project title"), "Payments");
    await user.click(screen.getByRole("button", { name: "Create Project" }));

    await waitFor(() => {
      const payload = mockCreateProject.mock.calls[0]?.[0] as {
        resources?: Array<{ resource_ref: { local_path: string } }>;
      };
      expect(payload.resources).toHaveLength(1);
      expect(payload.resources?.[0]?.resource_ref.local_path).toBe(
        "/Users/me/code/other",
      );
    });
  });

  // Clicking the selected repository again clears it.
  it("deselects on a second click", async () => {
    const user = userEvent.setup();
    renderWithI18n(<CreateProjectModal onClose={vi.fn()} />);

    await user.click(screen.getByRole("button", { name: "Local directory" }));
    await user.click(repoRow("multica"));
    await user.click(repoRow("multica"));
    await user.type(screen.getByPlaceholderText("Project title"), "Payments");
    await user.click(screen.getByRole("button", { name: "Create Project" }));

    await waitFor(() => {
      expect(mockCreateProject).toHaveBeenCalledWith(
        expect.objectContaining({ resources: undefined }),
      );
    });
  });
});

