package outboundguard

import (
	"slices"
	"testing"
)

func TestCommandFirst(t *testing.T) {
	for _, tc := range []struct{ in, want []string }{
		{[]string{"pr", "merge", "3"}, []string{"pr", "merge", "3"}},
		{[]string{"pr", "-R", "o/r", "merge", "3"}, []string{"pr", "merge", "-R", "o/r", "3"}},
		{[]string{"-R", "o/r", "pr", "merge", "3"}, []string{"pr", "merge", "-R", "o/r", "3"}},
		{[]string{"pr", "--squash=true", "merge", "3"}, []string{"pr", "merge", "--squash=true", "3"}},
		{[]string{"pr", "-sd", "merge", "3"}, []string{"pr", "merge", "-sd", "3"}},
		{[]string{"", "pr", "merge", "3"}, []string{"pr", "merge", "", "3"}},
		{[]string{"pr", "--squash", "merge", "3"}, []string{"pr", "3", "--squash", "merge"}},
		{[]string{"pr", "--help", "merge"}, []string{"pr", "merge", "--help"}},
		{[]string{"api", "--silent", "--input", "body.json", "repos/o/r/issues/1/comments"}, []string{"api", "--silent", "--input", "body.json", "repos/o/r/issues/1/comments"}},
		{[]string{"api", "-i", "-F", "body=@f", "repos/o/r/issues/1/comments"}, []string{"api", "-i", "-F", "body=@f", "repos/o/r/issues/1/comments"}},
	} {
		if got := commandFirst(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("commandFirst(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPushedRepo(t *testing.T) {
	for _, tc := range []struct{ url, host, slug string }{
		{"ssh://git@github.com/o/r", "github.com", "o/r"},
		{"git@github.com:o/r.git", "github.com", "o/r"},
		{"https://github.com/o/r.git", "github.com", "o/r"},
		{"ssh://git@ghe.example.com:2222/o/r.git", "ghe.example.com", "o/r"},
		{"https://x-access-token:secret@github.com/o/r.git", "github.com", "o/r"},
		{"/srv/git/r.git", "", ""},
		{"file:///srv/git/o/r.git", "", ""},
		{"../o/r.git", "", ""},
		{"repos/o/r.git", "", ""},
		{"github.com/o/r", "", ""},
	} {
		host, slug, ok := pushedRepo(tc.url)
		if host != tc.host || slug != tc.slug || ok != (tc.slug != "") {
			t.Errorf("pushedRepo(%q) = %q, %q, %v; want %q, %q", tc.url, host, slug, ok, tc.host, tc.slug)
		}
	}
}
