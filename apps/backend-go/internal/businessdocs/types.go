// Package businessdocs owns workspace-scoped business document metadata, confined
// storage (DocStore), bounded parsing, and guarded product/module extraction.
package businessdocs

import (
	"errors"
	"time"
)

const (
	StatusPending   = "pending"
	StatusExtracted = "extracted"
	StatusFailed    = "failed"

	MaxUploadBytes    = 10 << 20 // 10 MiB
	MaxExtractedChars = 200_000
)

// Zip and PDF expansion caps (mutable for tests).
var (
	MaxZipEntryBytes        int64 = 50 << 20
	MaxZipTotalBytes        int64 = 80 << 20
	MaxZipEntries                 = 512
	MaxZipExpandRatio       int64 = 20
	MaxPDFStreamBytes       int64 = 4 << 20
	MaxPDFTotalDecodedBytes int64 = 16 << 20
	MaxPDFStreams                 = 512
	MaxExtractChunkChars          = 4000
	ExtractChunkOverlap           = 300
)

var (
	ErrNotFound          = errors.New("business document not found")
	ErrInvalidUpload     = errors.New("invalid upload")
	ErrTooLarge          = errors.New("upload exceeds size limit")
	ErrUnsupported       = errors.New("unsupported document type")
	ErrEmptyWorkspace    = errors.New("workspace id required")
	ErrForbiddenPath     = errors.New("storage path denied")
	ErrInvalidExtraction = errors.New("invalid extraction output")
)

// Document is one business_documents row.
type Document struct {
	ID                 string    `json:"id"`
	WorkspaceID        string    `json:"workspace_id"`
	BusinessProfileID  *string   `json:"business_profile_id,omitempty"`
	ProductID          string    `json:"product_id,omitempty"`
	ModuleID           string    `json:"module_id,omitempty"`
	Filename           string    `json:"filename"`
	ContentType        string    `json:"content_type"`
	ByteSize           int64     `json:"byte_size"`
	SHA256             string    `json:"sha256"`
	StoragePath        string    `json:"storage_path"`
	ExtractedCharCount int       `json:"extracted_char_count"`
	ExtractionStatus   string    `json:"extraction_status"`
	ErrorMessage       string    `json:"error_message,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// UploadMeta is optional linkage supplied with an upload.
type UploadMeta struct {
	BusinessProfileID string
	ProductID         string
	ModuleID          string
}
