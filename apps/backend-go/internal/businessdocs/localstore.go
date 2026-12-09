package businessdocs

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/sysfiles"
)

// LocalStore stores originals under dataDir/workspaces/<ws>/business_docs/<doc_id>/<filename>.
type LocalStore struct {
	FS *sysfiles.FS
}

func (s *LocalStore) require() error {
	if s == nil || s.FS == nil {
		return fmt.Errorf("businessdocs: local DocStore not configured")
	}
	return nil
}

func sanitizeFilename(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "document"
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 32 || r == 127:
			continue
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "document"
	}
	if len(out) > 180 {
		out = out[:180]
	}
	return out
}

func (s *LocalStore) relPath(workspaceID, docID, filename string) (string, error) {
	ws := strings.TrimSpace(workspaceID)
	id := strings.TrimSpace(docID)
	if ws == "" || id == "" {
		return "", ErrEmptyWorkspace
	}
	if strings.Contains(ws, "..") || strings.Contains(id, "..") || strings.ContainsAny(ws+id, `/\`) {
		return "", ErrForbiddenPath
	}
	return path.Join("workspaces", ws, "business_docs", id, sanitizeFilename(filename)), nil
}

func (s *LocalStore) assertOwned(workspaceID, storagePath string) error {
	wantPrefix := path.Join("workspaces", strings.TrimSpace(workspaceID), "business_docs") + "/"
	p := path.Clean("/" + strings.ReplaceAll(storagePath, "\\", "/"))
	p = strings.TrimPrefix(p, "/")
	if !strings.HasPrefix(p, wantPrefix) {
		return ErrForbiddenPath
	}
	if strings.Contains(p, "..") {
		return ErrForbiddenPath
	}
	return nil
}

func (s *LocalStore) Put(_ context.Context, workspaceID, docID, filename string, r io.Reader, size int64) (string, error) {
	if err := s.require(); err != nil {
		return "", err
	}
	if size < 0 || size > MaxUploadBytes {
		return "", ErrTooLarge
	}
	rel, err := s.relPath(workspaceID, docID, filename)
	if err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxUploadBytes+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > MaxUploadBytes {
		return "", ErrTooLarge
	}
	if size > 0 && int64(len(data)) != size {
		// Allow callers that pass size=0 (unknown); otherwise require exact match.
		if size <= MaxUploadBytes {
			return "", ErrInvalidUpload
		}
	}
	if err := s.FS.WriteFile(rel, data, 0o644); err != nil {
		return "", err
	}
	return rel, nil
}

func (s *LocalStore) Open(_ context.Context, workspaceID, storagePath string) (io.ReadCloser, int64, error) {
	if err := s.require(); err != nil {
		return nil, 0, err
	}
	if err := s.assertOwned(workspaceID, storagePath); err != nil {
		return nil, 0, err
	}
	abs, st, err := s.FS.Open(storagePath)
	if err != nil {
		if err == sysfiles.ErrNotFound || err == sysfiles.ErrAccessDenied {
			return nil, 0, ErrNotFound
		}
		return nil, 0, err
	}
	fh, err := os.Open(abs)
	if err != nil {
		return nil, 0, err
	}
	return fh, st.Size(), nil
}

func (s *LocalStore) Delete(_ context.Context, workspaceID, storagePath string) error {
	if err := s.require(); err != nil {
		return err
	}
	if err := s.assertOwned(workspaceID, storagePath); err != nil {
		return err
	}
	// Remove the file first, then try the doc directory.
	if err := s.FS.Delete(storagePath); err != nil && err != sysfiles.ErrNotFound {
		return err
	}
	dir := path.Dir(strings.ReplaceAll(storagePath, "\\", "/"))
	_ = s.FS.Delete(dir) // ignore non-empty / missing
	return nil
}
