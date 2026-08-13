package daemon

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// prDetectTimeout bounds the whole detection pass. Detection is a nicety
// attached to a finished run: it must never delay the terminal report
// noticeably, and it must never be the reason a task looks stuck.
const prDetectTimeout = 15 * time.Second

// repoBaseline is the (branch, HEAD) of one git work tree, sampled BEFORE the
// agent runs.
//
// The baseline is what keeps detection honest. A task frequently starts on a
// branch left over from earlier work — especially in local_directory mode,
// where the agent runs in place on whatever branch the user's checkout is on.
// Without a baseline, every run on such a branch would re-link the previous
// issue's PR to the current issue. Only a branch switch or an advanced HEAD
// counts as "this run produced work".
type repoBaseline struct {
	dir    string
	branch string
	head   string
}

// snapshotRepoBaselines records the branch and HEAD of each git work tree under
// root. Returns nil when git is unavailable or root is not a repo — detection
// then simply finds nothing, which is the correct degradation.
func snapshotRepoBaselines(ctx context.Context, root string) []repoBaseline {
	dirs := gitWorkTreesUnder(root)
	out := make([]repoBaseline, 0, len(dirs))
	for _, dir := range dirs {
		out = append(out, repoBaseline{
			dir:    dir,
			branch: gitOutput(ctx, dir, "branch", "--show-current"),
			head:   gitOutput(ctx, dir, "rev-parse", "HEAD"),
		})
	}
	return out
}

// detectPullRequests returns the pull requests opened from the branches this
// run actually advanced.
//
// Requires the `gh` CLI, authenticated as the user. When it is missing or
// unauthenticated the result is empty and no error surfaces — the run's outcome
// must never depend on PR detection. `multica issue link-pr` is the escape
// hatch for hosts without `gh`.
func detectPullRequests(ctx context.Context, baselines []repoBaseline, logger *slog.Logger) []PRDescriptor {
	if len(baselines) == 0 {
		return nil
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, prDetectTimeout)
	defer cancel()

	seen := map[string]struct{}{}
	out := []PRDescriptor{}
	for _, base := range baselines {
		branch := gitOutput(ctx, base.dir, "branch", "--show-current")
		if branch == "" {
			// Detached HEAD: no branch for `gh pr list --head` to match.
			continue
		}
		head := gitOutput(ctx, base.dir, "rev-parse", "HEAD")
		if branch == base.branch && head == base.head {
			// Nothing moved in this repo, so any PR on this branch predates the
			// run and belongs to whatever issue created it.
			continue
		}

		for _, pr := range ghPullRequestsForBranch(ctx, base.dir, branch, logger) {
			if pr.URL == "" {
				continue
			}
			if _, dup := seen[pr.URL]; dup {
				continue
			}
			seen[pr.URL] = struct{}{}
			out = append(out, pr)
		}
	}
	return out
}

// ghPullRequest mirrors the subset of `gh pr list --json` this needs.
type ghPullRequest struct {
	Number      int32  `json:"number"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	URL         string `json:"url"`
	State       string `json:"state"`
	IsDraft     bool   `json:"isDraft"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
	HeadRefName string `json:"headRefName"`
	Additions   int32  `json:"additions"`
	Deletions   int32  `json:"deletions"`
	ChangedFile int32  `json:"changedFiles"`
	Author      struct {
		Login string `json:"login"`
	} `json:"author"`
}

func ghPullRequestsForBranch(ctx context.Context, dir, branch string, logger *slog.Logger) []PRDescriptor {
	cmd := exec.CommandContext(ctx, "gh", "pr", "list",
		"--head", branch,
		"--state", "all",
		"--limit", "10",
		"--json", "number,title,body,url,state,isDraft,createdAt,updatedAt,headRefName,additions,deletions,changedFiles,author",
	)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		// Not an error worth surfacing: no gh auth, no remote, a repo GitHub
		// does not host, or simply no PR for this branch.
		if logger != nil {
			logger.Debug("pr detect: gh pr list failed", "dir", dir, "branch", branch, "error", err)
		}
		return nil
	}

	var prs []ghPullRequest
	if err := json.Unmarshal(out, &prs); err != nil {
		if logger != nil {
			logger.Debug("pr detect: parse gh output failed", "error", err)
		}
		return nil
	}

	descriptors := make([]PRDescriptor, 0, len(prs))
	for _, pr := range prs {
		state := strings.ToLower(pr.State)
		if pr.IsDraft && state == "open" {
			state = "draft"
		}
		descriptors = append(descriptors, PRDescriptor{
			URL:         pr.URL,
			Title:       pr.Title,
			Body:        pr.Body,
			State:       state,
			Branch:      pr.HeadRefName,
			AuthorLogin: pr.Author.Login,
			CreatedAt:   pr.CreatedAt,
			UpdatedAt:   pr.UpdatedAt,
			Additions:   pr.Additions,
			Deletions:   pr.Deletions,
			ChangedFile: pr.ChangedFile,
		})
	}
	return descriptors
}

// gitWorkTreesUnder returns root plus its immediate subdirectories that are git
// work trees. One level is enough for every workdir layout the daemon builds
// (a single checkout, or one directory per repo), and it keeps this from
// walking a large user tree in local_directory mode.
func gitWorkTreesUnder(root string) []string {
	if strings.TrimSpace(root) == "" {
		return nil
	}
	dirs := []string{}
	if isGitWorkTreeDir(root) {
		dirs = append(dirs, root)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return dirs
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		child := filepath.Join(root, entry.Name())
		if isGitWorkTreeDir(child) {
			dirs = append(dirs, child)
		}
	}
	return dirs
}

func isGitWorkTreeDir(dir string) bool {
	// A linked worktree has .git as a FILE, so stat rather than test for a dir.
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		return true
	}
	return false
}

func gitOutput(ctx context.Context, dir string, args ...string) string {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
