//go:build integration

package businessdocs

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/sysfiles"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/testpg"
)

func TestBusinessDocumentsRLSIsolation(t *testing.T) {
	pool := testpg.NewAppPool(t, 4)
	tmp := t.TempDir()
	svcA := &Service{
		Store: &Store{Pool: pool},
		Docs:  &LocalStore{FS: sysfiles.New(tmp)},
	}
	wsA, wsB := "ws-docs-a-"+t.Name(), "ws-docs-b-"+t.Name()

	doc, err := svcA.Upload(t.Context(), wsA, "brochure.txt", bytes.NewReader([]byte("Academics Management Module")), UploadMeta{})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if _, err := svcA.Store.GetByID(t.Context(), wsB, doc.ID); err == nil {
		t.Fatal("workspace B must not read workspace A document metadata")
	}
	if _, _, err := svcA.ReadBytes(t.Context(), wsB, doc.ID); err == nil {
		t.Fatal("workspace B must not download workspace A bytes via metadata id")
	}
	// Cross-workspace DocStore path refusal even with known storage_path.
	if _, _, err := svcA.Docs.Open(t.Context(), wsB, doc.StoragePath); err == nil {
		t.Fatal("workspace B must not open workspace A storage path")
	}
	if err := svcA.Delete(t.Context(), wsB, doc.ID); err == nil {
		t.Fatal("workspace B must not delete workspace A document")
	}
	// Owner can still read.
	if _, err := svcA.Store.GetByID(t.Context(), wsA, doc.ID); err != nil {
		t.Fatalf("owner read: %v", err)
	}
	_ = filepath.Base(doc.StoragePath)
}
