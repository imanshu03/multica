package handler

import (
	"context"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

// AgentPRDescriptor is a pull request the daemon observed the agent open during
// a task, reported on the task's terminal payload. It exists so a deployment
// with no GitHub App still links an agent's PR to the issue it came from: the
// daemon has `gh` and the workdir, the server has neither.
type AgentPRDescriptor struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Body        string `json:"body,omitempty"`
	State       string `json:"state"`
	Branch      string `json:"branch,omitempty"`
	AuthorLogin string `json:"author_login,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
	Additions   int32  `json:"additions,omitempty"`
	Deletions   int32  `json:"deletions,omitempty"`
	ChangedFile int32  `json:"changed_files,omitempty"`
}

// prURLRe matches a pull request URL and nothing else.
//
// The `\d+` and the terminator are load bearing. Agents routinely hand off with
// GitHub's *create a PR* link — `https://github.com/o/r/pull/new/my-branch` —
// alongside the real one; a looser pattern turns that into a fabricated PR with
// a branch name where the number should be.
var prURLRe = regexp.MustCompile(`^https?://github\.com/([^/\s]+)/([^/\s]+)/pull/(\d+)(?:[/?#].*)?$`)

// parseGitHubPRURL splits a pull request URL into its addressing parts.
func parseGitHubPRURL(raw string) (owner, repo string, number int32, ok bool) {
	m := prURLRe.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return "", "", 0, false
	}
	n, err := strconv.Atoi(m[3])
	if err != nil || n <= 0 {
		return "", "", 0, false
	}
	return m[1], strings.TrimSuffix(m[2], ".git"), int32(n), true
}

// normalizeAgentPRState maps a reported state onto the values the
// github_pull_request CHECK constraint allows. Anything unrecognised becomes
// "open": the row exists because the agent just opened the PR, and a wrong
// guess here is visible in the UI rather than a constraint violation that loses
// the link entirely.
func normalizeAgentPRState(state string, isDraft bool) string {
	if isDraft {
		return "draft"
	}
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "closed":
		return "closed"
	case "merged":
		return "merged"
	case "draft":
		return "draft"
	default:
		return "open"
	}
}

func parseAgentPRTime(value string) pgtype.Timestamptz {
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(value)); err == nil {
		return pgtype.Timestamptz{Time: t, Valid: true}
	}
	return pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true}
}

// linkAgentPullRequests records the PRs an agent opened during a task and links
// them to the task's issue.
//
// Best-effort by contract: every failure logs and returns without an error.
// The only caller is the task-completion path, and returning an error there
// would fail the terminal callback and send the daemon into its retry loop —
// re-running a whole task because a link row could not be written would be
// wildly disproportionate.
func (h *Handler) linkAgentPullRequests(ctx context.Context, workspaceID, issueID, agentID pgtype.UUID, descriptors []AgentPRDescriptor) {
	if len(descriptors) == 0 || !workspaceID.Valid || !issueID.Valid {
		return
	}
	// RFC MUL-2414 §4.8 classifies link rows as a gated side-effect. A
	// workspace that turned auto-link off must not get links from this second
	// path either.
	if !h.workspaceAutoLinkPRsEnabled(ctx, workspaceID) {
		return
	}

	issue, err := h.Queries.GetIssue(ctx, issueID)
	if err != nil {
		slog.Warn("agent pr link: load issue failed", "issue_id", uuidToString(issueID), "error", err)
		return
	}
	identifier := ""
	if ws, err := h.Queries.GetWorkspace(ctx, workspaceID); err == nil {
		identifier = strings.ToUpper(ws.IssuePrefix) + "-" + strconv.Itoa(int(issue.Number))
	}

	linked := make([]string, 0, len(descriptors))
	var last db.GithubPullRequest
	for _, desc := range descriptors {
		owner, repo, number, ok := parseGitHubPRURL(desc.URL)
		if !ok {
			slog.Warn("agent pr link: unparseable pull request url", "url", desc.URL)
			continue
		}
		title := strings.TrimSpace(desc.Title)
		if title == "" {
			// title is NOT NULL and the card renders it with no fallback.
			title = owner + "/" + repo + "#" + strconv.Itoa(int(number))
		}

		pr, err := h.Queries.UpsertAgentPullRequest(ctx, db.UpsertAgentPullRequestParams{
			WorkspaceID:  workspaceID,
			RepoOwner:    owner,
			RepoName:     repo,
			PrNumber:     number,
			Title:        title,
			State:        normalizeAgentPRState(desc.State, false),
			HtmlUrl:      strings.TrimSpace(desc.URL),
			Branch:       textOrNull(desc.Branch),
			AuthorLogin:  textOrNull(desc.AuthorLogin),
			PrCreatedAt:  parseAgentPRTime(desc.CreatedAt),
			PrUpdatedAt:  parseAgentPRTime(desc.UpdatedAt),
			Additions:    desc.Additions,
			Deletions:    desc.Deletions,
			ChangedFiles: desc.ChangedFile,
		})
		if err != nil {
			slog.Warn("agent pr link: upsert pull request failed", "url", desc.URL, "error", err)
			continue
		}

		// Closing keywords are read from title and body only — never the
		// branch, which is not a natural-language field (see
		// extractClosingIdentifiers).
		closeIntent := false
		if identifier != "" {
			for _, ident := range extractClosingIdentifiers(desc.Title, desc.Body) {
				if strings.EqualFold(ident, identifier) {
					closeIntent = true
					break
				}
			}
		}

		if err := h.Queries.LinkIssueToPullRequest(ctx, db.LinkIssueToPullRequestParams{
			IssueID:       issueID,
			PullRequestID: pr.ID,
			CloseIntent:   closeIntent,
			LinkedByType:  pgtype.Text{String: "agent", Valid: agentID.Valid},
			LinkedByID:    agentID,
			// The agent's own run produced this PR, so it is never a bare
			// mention. reference_only = true would hide it from
			// ListPullRequestsByIssue — the surface this exists to populate.
			ReferenceOnly:       false,
			PreserveCloseIntent: false,
		}); err != nil {
			slog.Warn("agent pr link: link failed", "url", desc.URL, "error", err)
			continue
		}
		linked = append(linked, desc.URL)
		last = pr
	}

	if len(linked) == 0 {
		return
	}
	slog.Info("agent pr link: linked pull requests to issue",
		"issue_id", uuidToString(issueID), "count", len(linked))
	h.publish(
		protocol.EventPullRequestLinked,
		uuidToString(workspaceID),
		"agent",
		uuidToString(agentID),
		map[string]any{
			"pull_request":     githubPullRequestToResponse(last, false),
			"linked_issue_ids": []string{uuidToString(issueID)},
		},
	)
}

func textOrNull(v string) pgtype.Text {
	trimmed := strings.TrimSpace(v)
	return pgtype.Text{String: trimmed, Valid: trimmed != ""}
}
