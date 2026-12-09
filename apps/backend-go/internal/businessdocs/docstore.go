package businessdocs

import (
	"context"
	"io"
)

// DocStore persists original uploaded business documents behind a swappable backend.
// Phase 1–4 single-node uses LocalStore (sysfiles / dataDir). Multi-node requires S3.
type DocStore interface {
	// Put writes bytes to the workspace-scoped path for docID/filename and returns the relative storage path.
	Put(ctx context.Context, workspaceID, docID, filename string, r io.Reader, size int64) (storagePath string, err error)
	// Open returns a reader for an existing storage path.
	Open(ctx context.Context, workspaceID, storagePath string) (io.ReadCloser, int64, error)
	// Delete removes the document object (and empty parent when possible).
	Delete(ctx context.Context, workspaceID, storagePath string) error
}
