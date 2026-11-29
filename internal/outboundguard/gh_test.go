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
