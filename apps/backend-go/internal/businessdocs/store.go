package businessdocs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/tenancy"
)

// Store persists business_documents under FORCE RLS via tenancy.InWorkspace.
type Store struct {
	Pool *pgxpool.Pool
}

func (s *Store) require() error {
	if s == nil || s.Pool == nil {
		return errors.New("businessdocs store not configured")
	}
	return nil
}

const docCols = `id, workspace_id, business_profile_id, product_id, module_id, filename, content_type,
 byte_size, sha256, storage_path, extracted_char_count, extraction_status, error_message, created_at, updated_at`

func scanDoc(row pgx.Row) (Document, error) {
	var d Document
	var profileID *string
	var productID, moduleID *string
	err := row.Scan(
		&d.ID, &d.WorkspaceID, &profileID, &productID, &moduleID, &d.Filename, &d.ContentType,
		&d.ByteSize, &d.SHA256, &d.StoragePath, &d.ExtractedCharCount, &d.ExtractionStatus,
		&d.ErrorMessage, &d.CreatedAt, &d.UpdatedAt,
	)
	if err != nil {
		return Document{}, err
	}
	d.BusinessProfileID = profileID
	if productID != nil {
		d.ProductID = *productID
	}
	if moduleID != nil {
		d.ModuleID = *moduleID
	}
	return d, nil
}

// Insert creates a metadata row. Caller must already have written bytes to DocStore.
func (s *Store) Insert(ctx context.Context, workspaceID string, d Document) (Document, error) {
	if err := s.require(); err != nil {
		return Document{}, err
	}
	if workspaceID == "" {
		return Document{}, ErrEmptyWorkspace
	}
	if d.ID == "" {
		d.ID = uuid.NewString()
	}
	d.WorkspaceID = workspaceID
	if d.ExtractionStatus == "" {
		d.ExtractionStatus = StatusPending
	}
	now := time.Now().UTC()
	d.CreatedAt, d.UpdatedAt = now, now

	var out Document
	err := tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		var profile any
		if d.BusinessProfileID != nil && *d.BusinessProfileID != "" {
			profile = *d.BusinessProfileID
		}
		var product, module any
		if d.ProductID != "" {
			product = d.ProductID
		}
		if d.ModuleID != "" {
			module = d.ModuleID
		}
		row := tx.QueryRow(ctx, `
			INSERT INTO business_documents (
			  id, workspace_id, business_profile_id, product_id, module_id, filename, content_type,
			  byte_size, sha256, storage_path, extracted_char_count, extraction_status, error_message, created_at, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
			RETURNING `+docCols,
			d.ID, workspaceID, profile, product, module, d.Filename, d.ContentType,
			d.ByteSize, d.SHA256, d.StoragePath, d.ExtractedCharCount, d.ExtractionStatus, d.ErrorMessage,
			d.CreatedAt, d.UpdatedAt,
		)
		scanned, err := scanDoc(row)
		if err != nil {
			return err
		}
		out = scanned
		return nil
	})
	return out, err
}

// GetByID returns a document in the workspace.
func (s *Store) GetByID(ctx context.Context, workspaceID, id string) (Document, error) {
	if err := s.require(); err != nil {
		return Document{}, err
	}
	if workspaceID == "" || id == "" {
		return Document{}, ErrNotFound
	}
	var out Document
	err := tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		d, err := scanDoc(tx.QueryRow(ctx,
			`SELECT `+docCols+` FROM business_documents WHERE id=$1 AND workspace_id=$2`, id, workspaceID))
		if err != nil {
			return err
		}
		out = d
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Document{}, ErrNotFound
	}
	return out, err
}

// List returns documents newest-first.
func (s *Store) List(ctx context.Context, workspaceID string, limit int) ([]Document, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	if workspaceID == "" {
		return nil, ErrEmptyWorkspace
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var out []Document
	err := tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT `+docCols+` FROM business_documents
			WHERE workspace_id=$1
			ORDER BY created_at DESC
			LIMIT $2`, workspaceID, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			d, err := scanDoc(rows)
			if err != nil {
				return err
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}

// UpdateExtraction updates extraction fields after parse/LLM.
func (s *Store) UpdateExtraction(ctx context.Context, workspaceID, id, status string, charCount int, errMsg string) (Document, error) {
	if err := s.require(); err != nil {
		return Document{}, err
	}
	switch status {
	case StatusPending, StatusExtracted, StatusFailed:
	default:
		return Document{}, fmt.Errorf("invalid extraction status %q", status)
	}
	var out Document
	err := tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `
			UPDATE business_documents
			SET extraction_status=$3, extracted_char_count=$4, error_message=$5, updated_at=now()
			WHERE id=$1 AND workspace_id=$2
			RETURNING `+docCols, id, workspaceID, status, charCount, errMsg)
		d, err := scanDoc(row)
		if err != nil {
			return err
		}
		out = d
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Document{}, ErrNotFound
	}
	return out, err
}

// Delete removes the metadata row.
func (s *Store) Delete(ctx context.Context, workspaceID, id string) error {
	if err := s.require(); err != nil {
		return err
	}
	return tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM business_documents WHERE id=$1 AND workspace_id=$2`, id, workspaceID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// GetBySHA returns an existing doc with the same content hash (dedupe).
func (s *Store) GetBySHA(ctx context.Context, workspaceID, sha string) (Document, error) {
	if err := s.require(); err != nil {
		return Document{}, err
	}
	var out Document
	err := tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		d, err := scanDoc(tx.QueryRow(ctx,
			`SELECT `+docCols+` FROM business_documents WHERE workspace_id=$1 AND sha256=$2`, workspaceID, sha))
		if err != nil {
			return err
		}
		out = d
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Document{}, ErrNotFound
	}
	return out, err
}
