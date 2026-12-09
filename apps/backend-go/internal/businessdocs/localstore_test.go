package businessdocs

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/sysfiles"
)

func TestLocalStorePutOpenDeleteIsolation(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		tmp = t.TempDir()
	}
	fs := sysfiles.New(tmp)
	store := &LocalStore{FS: fs}
	data := []byte("hello product brochure")
	path, err := store.Put(t.Context(), "ws-a", "doc-1", "brochure.txt", bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(path, "workspaces/ws-a/business_docs/doc-1/") {
		t.Fatalf("path=%q", path)
	}
	rc, n, err := store.Open(t.Context(), "ws-a", path)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, n)
	_, _ = rc.Read(buf)
	_ = rc.Close()
	if string(buf) != string(data) {
		t.Fatalf("got %q", buf)
	}
	if _, _, err := store.Open(t.Context(), "ws-b", path); err == nil {
		t.Fatal("expected cross-workspace open denied")
	}
	if err := store.Delete(t.Context(), "ws-a", path); err != nil {
		t.Fatal(err)
	}
}

func TestSanitizeFilename(t *testing.T) {
	if got := sanitizeFilename(`..\..\etc\passwd`); got == "" || strings.Contains(got, "..") {
		t.Fatalf("got %q", got)
	}
	if got := sanitizeFilename("ok name.pdf"); got != "ok name.pdf" {
		t.Fatalf("got %q", got)
	}
}
