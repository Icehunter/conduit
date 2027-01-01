package tool

import (
	"context"
	"path/filepath"
	"testing"
)

func TestResolvePath_Cleans(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "work", "repo")
	ctx := WithCwd(context.Background(), cwd)
	tests := []struct{ in, want string }{
		{"", ""},
		{"src/x.go", filepath.Join(cwd, "src/x.go")},
		{"g/../x", filepath.Join(cwd, "x")},
		{filepath.Join(root, "abs") + "/g/../x", filepath.Join(root, "abs", "x")},
		{"http://host/x", "http://host/x"},
		{"issue:/x/y/2", "issue:/x/y/2"},
		{"./a//b", filepath.Join(cwd, "a/b")},
	}
	for _, tc := range tests {
		if got := ResolvePath(ctx, tc.in); got != tc.want {
			t.Errorf("ResolvePath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
