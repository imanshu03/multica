package handler

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func seedLinkTestIssue(t *testing.T, title string) pgtype.UUID {
	t.Helper()
	ctx := context.Background()
	var issueID string
	if err := testPool.QueryRow(ctx, `
		INSERT INTO issue (workspace_id, title, creator_type, creator_id)
		VALUES ($1, $2, 'member', $3) RETURNING id
	`, testWorkspaceID, title, testUserID).Scan(&issueID); err != nil {
		t.Fatalf("seed issue: %v", err)
	}
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `DELETE FROM issue WHERE id = $1`, issueID)
	})
	return parseUUID(issueID)
}

func cleanupPR(t *testing.T, owner, repo string, number int32) {
	t.Helper()
	t.Cleanup(func() {
		testPool.Exec(context.Background(), `
			DELETE FROM github_pull_request
			WHERE workspace_id = $1 AND repo_owner = $2 AND repo_name = $3 AND pr_number = $4
		`, testWorkspaceID, owner, repo, number)
	})
}

func agentPRDescriptor(url, title string) AgentPRDescriptor {
	return AgentPRDescriptor{
		URL:         url,
		Title:       title,
		State:       "open",
		Branch:      "feat/x",
		AuthorLogin: "someone",
		CreatedAt:   "2026-08-13T09:00:00Z",
		UpdatedAt:   "2026-08-13T09:02:00Z",
		Additions:   10,
		Deletions:   2,
		ChangedFile: 3,
	}
}

// The end the feature exists for: a PR the agent opened shows up on the issue.
func TestLinkAgentPullRequestsAppearsOnIssue(t *testing.T) {
	ctx := context.Background()
	issueID := seedLinkTestIssue(t, "agent pr link renders")
	cleanupPR(t, "acme", "app", 42)

	testHandler.linkAgentPullRequests(ctx, parseUUID(testWorkspaceID), issueID, parseUUID(testUserID),
		[]AgentPRDescriptor{agentPRDescriptor("https://github.com/acme/app/pull/42", "feat: thing")})

	rows, err := testHandler.Queries.ListPullRequestsByIssue(ctx, issueID)
	if err != nil {
		t.Fatalf("list prs: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 linked PR, got %d", len(rows))
	}
	if rows[0].PrNumber != 42 || rows[0].Title != "feat: thing" {
		t.Fatalf("unexpected row: %+v", rows[0])
	}
	// reference_only would hide it from exactly this list.
	if rows[0].InstallationID != 0 {
		t.Fatalf("installation_id = %d, want the 0 sentinel", rows[0].InstallationID)
	}
}

// head_sha must stay empty. GetIssueReviewHeadSha filters `pr.head_sha <> ”`,
// and a non-empty value flips the agent-task dedup key to include the SHA.
// With no webhooks that SHA can never advance, so a pending task pinned to a
// stale SHA would swallow later review requests.
func TestLinkAgentPullRequestsLeavesHeadShaEmpty(t *testing.T) {
	ctx := context.Background()
	issueID := seedLinkTestIssue(t, "agent pr link head sha")
	cleanupPR(t, "acme", "app", 43)

	testHandler.linkAgentPullRequests(ctx, parseUUID(testWorkspaceID), issueID, parseUUID(testUserID),
		[]AgentPRDescriptor{agentPRDescriptor("https://github.com/acme/app/pull/43", "feat: thing")})

	var headSha string
	if err := testPool.QueryRow(ctx, `
		SELECT head_sha FROM github_pull_request
		WHERE workspace_id = $1 AND repo_owner = 'acme' AND repo_name = 'app' AND pr_number = 43
	`, testWorkspaceID).Scan(&headSha); err != nil {
		t.Fatalf("read head_sha: %v", err)
	}
	if headSha != "" {
		t.Fatalf("head_sha = %q, want empty", headSha)
	}

	// The query is :one and both arms filter `pr.head_sha <> ''`, so "no rows"
	// is exactly the outcome we need: the agent's PR never enters the review
	// head-sha dedup key.
	sha, err := testHandler.Queries.GetIssueReviewHeadSha(ctx, issueID)
	if err == nil {
		t.Fatalf("expected no review head sha for an agent-linked PR, got %v", sha)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("GetIssueReviewHeadSha: unexpected error %v", err)
	}
}

// The regression this design exists to avoid: an agent write landing on a
// webhook-mirrored row must not reset its installation_id (which would orphan
// it from the refresh pipeline forever) or clobber webhook-owned columns.
func TestLinkAgentPullRequestsNeverClobbersWebhookRow(t *testing.T) {
	ctx := context.Background()
	issueID := seedLinkTestIssue(t, "agent pr link webhook row")
	cleanupPR(t, "acme", "app", 44)

	if _, err := testPool.Exec(ctx, `
		INSERT INTO github_pull_request (
			workspace_id, installation_id, repo_owner, repo_name, pr_number,
			title, state, html_url, pr_created_at, pr_updated_at, head_sha
		) VALUES ($1, 987654, 'acme', 'app', 44, 'webhook title', 'merged',
			'https://github.com/acme/app/pull/44', now(), now(), 'deadbeef')
	`, testWorkspaceID); err != nil {
		t.Fatalf("seed webhook row: %v", err)
	}

	testHandler.linkAgentPullRequests(ctx, parseUUID(testWorkspaceID), issueID, parseUUID(testUserID),
		[]AgentPRDescriptor{agentPRDescriptor("https://github.com/acme/app/pull/44", "agent title")})

	var (
		installationID        int64
		title, state, headSha string
	)
	if err := testPool.QueryRow(ctx, `
		SELECT installation_id, title, state, head_sha FROM github_pull_request
		WHERE workspace_id = $1 AND repo_owner = 'acme' AND repo_name = 'app' AND pr_number = 44
	`, testWorkspaceID).Scan(&installationID, &title, &state, &headSha); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if installationID != 987654 {
		t.Fatalf("installation_id = %d, want the webhook's 987654 preserved", installationID)
	}
	if title != "webhook title" || state != "merged" || headSha != "deadbeef" {
		t.Fatalf("webhook-owned columns were clobbered: title=%q state=%q head_sha=%q", title, state, headSha)
	}
	// The link itself must still be recorded against the existing row.
	rows, err := testHandler.Queries.ListPullRequestsByIssue(ctx, issueID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("expected the issue to be linked to the existing PR, got %d rows (err %v)", len(rows), err)
	}
}

// A closing keyword in the PR body should record close intent for that issue.
func TestLinkAgentPullRequestsRecordsCloseIntent(t *testing.T) {
	ctx := context.Background()
	issueID := seedLinkTestIssue(t, "agent pr link close intent")
	cleanupPR(t, "acme", "app", 45)

	var number int32
	var prefix string
	if err := testPool.QueryRow(ctx, `
		SELECT i.number, w.issue_prefix FROM issue i
		JOIN workspace w ON w.id = i.workspace_id WHERE i.id = $1
	`, uuidToString(issueID)).Scan(&number, &prefix); err != nil {
		t.Fatalf("read identifier: %v", err)
	}

	desc := agentPRDescriptor("https://github.com/acme/app/pull/45", "feat: thing")
	desc.Body = "Closes " + prefix + "-" + strconv.Itoa(int(number)) + "."
	testHandler.linkAgentPullRequests(ctx, parseUUID(testWorkspaceID), issueID, parseUUID(testUserID), []AgentPRDescriptor{desc})

	var closeIntent, referenceOnly bool
	var linkedByType pgtype.Text
	if err := testPool.QueryRow(ctx, `
		SELECT ipr.close_intent, ipr.reference_only, ipr.linked_by_type
		FROM issue_pull_request ipr
		JOIN github_pull_request pr ON pr.id = ipr.pull_request_id
		WHERE ipr.issue_id = $1 AND pr.pr_number = 45
	`, uuidToString(issueID)).Scan(&closeIntent, &referenceOnly, &linkedByType); err != nil {
		t.Fatalf("read link: %v", err)
	}
	if !closeIntent {
		t.Fatal("close_intent = false, want true for a body that says Closes <identifier>")
	}
	if referenceOnly {
		t.Fatal("reference_only = true would hide the PR from the issue's list")
	}
	if linkedByType.String != "agent" {
		t.Fatalf("linked_by_type = %q, want agent", linkedByType.String)
	}
}

// An unparseable URL must be skipped without writing anything, not stored as a
// fabricated PR.
func TestLinkAgentPullRequestsSkipsNonPRURLs(t *testing.T) {
	ctx := context.Background()
	issueID := seedLinkTestIssue(t, "agent pr link compare url")

	testHandler.linkAgentPullRequests(ctx, parseUUID(testWorkspaceID), issueID, parseUUID(testUserID),
		[]AgentPRDescriptor{agentPRDescriptor("https://github.com/acme/app/pull/new/feat/branch", "not a pr")})

	rows, err := testHandler.Queries.ListPullRequestsByIssue(ctx, issueID)
	if err != nil {
		t.Fatalf("list prs: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("a create-a-PR link was stored as a PR: %+v", rows)
	}
}
