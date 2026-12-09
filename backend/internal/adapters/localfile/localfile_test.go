package localfile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
)

func ref(t *testing.T, path string) ports.SpecRef {
	t.Helper()
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return ports.SpecRef{Source: domain.SourceFile, Path: abs}
}

func write(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFetchMarkdown(t *testing.T) {
	got, err := Source{}.Fetch(context.Background(), ref(t, "testdata/spec.md"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "Local spec" || !strings.Contains(string(got.Content), "read from disk") || len(got.ContentHash) != 64 {
		t.Fatalf("spec = %+v", got)
	}
}

func TestHashChangesWithContent(t *testing.T) {
	p := write(t, "a.md", "# A\n\none\n")
	first, err := Source{}.Fetch(context.Background(), ref(t, p))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("# A\n\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := Source{}.Fetch(context.Background(), ref(t, p))
	if err != nil {
		t.Fatal(err)
	}
	if first.ContentHash == second.ContentHash {
		t.Fatal("editing the file must change its content hash (cache invalidation)")
	}
}

func TestTitleFallsBackToFileName(t *testing.T) {
	got, err := Source{}.Fetch(context.Background(), ref(t, write(t, "payments-rfc.markdown", "No heading here.\n## Only h2\n")))
	if err != nil || got.Title != "payments-rfc" {
		t.Fatalf("title = %q, %v", got.Title, err)
	}
}

func TestFetchErrors(t *testing.T) {
	dir := t.TempDir()
	big := write(t, "big.md", strings.Repeat("x", MaxSize+1))
	tests := []struct {
		name    string
		ref     ports.SpecRef
		wantIs  error
		wantMsg string
	}{
		{name: "missing", ref: ref(t, filepath.Join(dir, "nope.md")), wantIs: ports.ErrNotFound},
		{name: "pdf", ref: ref(t, write(t, "s.pdf", "%PDF-1.7")), wantIs: ErrUnsupportedFormat},
		{name: "other extension", ref: ref(t, write(t, "s.docx", "x")), wantIs: ErrUnsupportedFormat},
		{name: "relative path", ref: ports.SpecRef{Source: domain.SourceFile, Path: "spec.md"}, wantMsg: "absolute"},
		{name: "not a file source", ref: ports.SpecRef{Source: domain.SourcePR, Path: "/x.md"}, wantMsg: "not a file"},
		{name: "directory", ref: ref(t, mkdir(t, filepath.Join(dir, "d.md"))), wantMsg: "directory"},
		{name: "too large", ref: ref(t, big), wantMsg: "larger than"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Source{}.Fetch(context.Background(), tt.ref)
			if err == nil {
				t.Fatal("want an error")
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Fatalf("err = %v, want %v", err, tt.wantIs)
			}
			if tt.wantMsg != "" && !strings.Contains(err.Error(), tt.wantMsg) {
				t.Fatalf("err = %v, want it to mention %q", err, tt.wantMsg)
			}
		})
	}
}

func TestFetchCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Source{}).Fetch(ctx, ref(t, "testdata/spec.md")); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func mkdir(t *testing.T, p string) string {
	t.Helper()
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}
