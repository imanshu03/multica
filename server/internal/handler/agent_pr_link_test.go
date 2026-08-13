package handler

import "testing"

// The create-a-PR link GitHub prints after a push (`/pull/new/<branch>`) sits
// in the same agent hand-off as the real PR URL. Treating it as a PR would
// fabricate a row whose "number" is a branch name, so the parser must reject
// everything that is not /pull/<digits>.
func TestParseGitHubPRURL(t *testing.T) {
	tests := []struct {
		name   string
		url    string
		owner  string
		repo   string
		number int32
		wantOK bool
	}{
		{name: "canonical", url: "https://github.com/MagicPlug/legit-e2e-platform/pull/135", owner: "MagicPlug", repo: "legit-e2e-platform", number: 135, wantOK: true},
		{name: "http scheme", url: "http://github.com/o/r/pull/7", owner: "o", repo: "r", number: 7, wantOK: true},
		{name: "trailing slash", url: "https://github.com/o/r/pull/7/", owner: "o", repo: "r", number: 7, wantOK: true},
		{name: "files tab", url: "https://github.com/o/r/pull/7/files", owner: "o", repo: "r", number: 7, wantOK: true},
		{name: "anchor", url: "https://github.com/o/r/pull/7#issuecomment-1", owner: "o", repo: "r", number: 7, wantOK: true},
		{name: "surrounding whitespace", url: "  https://github.com/o/r/pull/7  ", owner: "o", repo: "r", number: 7, wantOK: true},
		{name: "repo with .git", url: "https://github.com/o/r.git/pull/7", owner: "o", repo: "r", number: 7, wantOK: true},

		// The whole reason this parser exists.
		{name: "compare link", url: "https://github.com/MagicPlug/legit-e2e-platform/pull/new/feat/notification-toggle"},
		{name: "issue not pr", url: "https://github.com/o/r/issues/7"},
		{name: "repo root", url: "https://github.com/o/r"},
		{name: "zero number", url: "https://github.com/o/r/pull/0"},
		{name: "non-numeric", url: "https://github.com/o/r/pull/abc"},
		{name: "other host", url: "https://gitlab.com/o/r/pull/7"},
		{name: "empty", url: ""},
		{name: "prose containing a url", url: "see https://github.com/o/r/pull/7 for details"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			owner, repo, number, ok := parseGitHubPRURL(tc.url)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (url %q)", ok, tc.wantOK, tc.url)
			}
			if !tc.wantOK {
				return
			}
			if owner != tc.owner || repo != tc.repo || number != tc.number {
				t.Fatalf("got (%q, %q, %d), want (%q, %q, %d)", owner, repo, number, tc.owner, tc.repo, tc.number)
			}
		})
	}
}

// state is CHECK-constrained to open/closed/merged/draft; an unmapped value
// would fail the insert and lose the link entirely.
func TestNormalizeAgentPRState(t *testing.T) {
	tests := []struct {
		state   string
		isDraft bool
		want    string
	}{
		{state: "OPEN", want: "open"},
		{state: "open", want: "open"},
		{state: "CLOSED", want: "closed"},
		{state: "MERGED", want: "merged"},
		{state: "draft", want: "draft"},
		{state: "open", isDraft: true, want: "draft"},
		{state: "", want: "open"},
		{state: "something-new", want: "open"},
	}
	for _, tc := range tests {
		if got := normalizeAgentPRState(tc.state, tc.isDraft); got != tc.want {
			t.Errorf("normalizeAgentPRState(%q, %v) = %q, want %q", tc.state, tc.isDraft, got, tc.want)
		}
	}
}
