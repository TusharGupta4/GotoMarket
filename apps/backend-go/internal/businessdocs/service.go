package businessdocs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/aicol"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadweb"
	"github.com/debpalash/OpenGTM/apps/backend-go/internal/wsprofiles"
)

// Service orchestrates upload, confined storage, parsing, and draft profile merges.
type Service struct {
	Store  *Store
	Docs   DocStore
	Profiles *wsprofiles.Store
	LLM    LLMExtract
	Fetcher *leadweb.Fetcher
	Log    *slog.Logger
}

// Upload validates, stores, and records a business document. Duplicate SHA returns the existing row.
func (s *Service) Upload(ctx context.Context, workspaceID, filename string, r io.Reader, meta UploadMeta) (Document, error) {
	if s == nil || s.Store == nil || s.Docs == nil {
		return Document{}, fmt.Errorf("businessdocs service not configured")
	}
	if strings.TrimSpace(workspaceID) == "" {
		return Document{}, ErrEmptyWorkspace
	}
	filename = sanitizeFilename(filename)
	data, err := io.ReadAll(io.LimitReader(r, MaxUploadBytes+1))
	if err != nil {
		return Document{}, err
	}
	if len(data) == 0 {
		return Document{}, fmt.Errorf("%w: empty file", ErrInvalidUpload)
	}
	if len(data) > MaxUploadBytes {
		return Document{}, ErrTooLarge
	}
	kind, ct, err := DetectType(filename, data)
	if err != nil {
		return Document{}, err
	}
	_ = kind
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	if existing, err := s.Store.GetBySHA(ctx, workspaceID, sha); err == nil {
		return existing, nil
	}

	docID := uuid.NewString()
	storagePath, err := s.Docs.Put(ctx, workspaceID, docID, filename, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Document{}, err
	}
	var profilePtr *string
	if id := strings.TrimSpace(meta.BusinessProfileID); id != "" {
		profilePtr = &id
	}
	doc := Document{
		ID:                docID,
		WorkspaceID:       workspaceID,
		BusinessProfileID: profilePtr,
		ProductID:         strings.TrimSpace(meta.ProductID),
		ModuleID:          strings.TrimSpace(meta.ModuleID),
		Filename:          filename,
		ContentType:       ct,
		ByteSize:          int64(len(data)),
		SHA256:            sha,
		StoragePath:       storagePath,
		ExtractionStatus:  StatusPending,
	}
	out, err := s.Store.Insert(ctx, workspaceID, doc)
	if err != nil {
		_ = s.Docs.Delete(ctx, workspaceID, storagePath)
		return Document{}, err
	}
	return out, nil
}

// ReadBytes loads original bytes for download or parse.
func (s *Service) ReadBytes(ctx context.Context, workspaceID, id string) (Document, []byte, error) {
	doc, err := s.Store.GetByID(ctx, workspaceID, id)
	if err != nil {
		return Document{}, nil, err
	}
	rc, _, err := s.Docs.Open(ctx, workspaceID, doc.StoragePath)
	if err != nil {
		return doc, nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, MaxUploadBytes+1))
	if err != nil {
		return doc, nil, err
	}
	if len(data) > MaxUploadBytes {
		return doc, nil, ErrTooLarge
	}
	return doc, data, nil
}

// Delete removes metadata and storage object.
func (s *Service) Delete(ctx context.Context, workspaceID, id string) error {
	doc, err := s.Store.GetByID(ctx, workspaceID, id)
	if err != nil {
		return err
	}
	if err := s.Store.Delete(ctx, workspaceID, id); err != nil {
		return err
	}
	_ = s.Docs.Delete(ctx, workspaceID, doc.StoragePath)
	return nil
}

// ExtractDocument parses the stored file, runs guarded LLM extraction, and merges into the business draft.
func (s *Service) ExtractDocument(ctx context.Context, workspaceID, id string) (Document, []wsprofiles.Product, error) {
	doc, data, err := s.ReadBytes(ctx, workspaceID, id)
	if err != nil {
		return Document{}, nil, err
	}
	text, _, err := ExtractText(doc.Filename, data)
	if err != nil {
		updated, _ := s.Store.UpdateExtraction(ctx, workspaceID, id, StatusFailed, 0, err.Error())
		return updated, nil, err
	}
	meta := UploadMeta{
		ProductID: doc.ProductID,
		ModuleID:  doc.ModuleID,
	}
	if doc.BusinessProfileID != nil {
		meta.BusinessProfileID = *doc.BusinessProfileID
	}
	products, err := ExtractProductsFromText(ctx, s.LLM, text, "business_document:"+doc.Filename, meta, doc.Filename, doc.ID, "")
	if err != nil {
		updated, _ := s.Store.UpdateExtraction(ctx, workspaceID, id, StatusFailed, len([]rune(text)), err.Error())
		return updated, nil, err
	}
	if err := s.mergeIntoDraft(ctx, workspaceID, products); err != nil {
		updated, _ := s.Store.UpdateExtraction(ctx, workspaceID, id, StatusFailed, len([]rune(text)), err.Error())
		return updated, products, err
	}
	updated, err := s.Store.UpdateExtraction(ctx, workspaceID, id, StatusExtracted, len([]rune(text)), "")
	return updated, products, err
}

// ExtractWebsite crawls a company site (bounded), guards untrusted text, and merges products into the draft.
func (s *Service) ExtractWebsite(ctx context.Context, workspaceID, website string) ([]wsprofiles.Product, error) {
	website = strings.TrimSpace(website)
	if website == "" {
		return nil, fmt.Errorf("%w: website required", ErrInvalidUpload)
	}
	text := s.crawlWebsiteText(ctx, website)
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("%w: no crawlable website text", ErrInvalidUpload)
	}
	products, err := ExtractProductsFromText(ctx, s.LLM, text, "website:"+website, UploadMeta{}, "", "", website)
	if err != nil {
		return nil, err
	}
	if err := s.mergeIntoDraft(ctx, workspaceID, products); err != nil {
		return products, err
	}
	return products, nil
}

func (s *Service) mergeIntoDraft(ctx context.Context, workspaceID string, products []wsprofiles.Product) error {
	if s.Profiles == nil || len(products) == 0 {
		return nil
	}
	draft, err := s.Profiles.CurrentDraft(ctx, workspaceID, wsprofiles.KindBusiness)
	data := wsprofiles.BusinessData{}
	name := "Business Profile"
	switch {
	case err == nil:
		name = draft.Name
		data, _ = wsprofiles.DecodeBusiness(draft.Data)
	case errors.Is(err, wsprofiles.ErrNotFound):
		if approved, aerr := s.Profiles.CurrentApproved(ctx, workspaceID, wsprofiles.KindBusiness); aerr == nil {
			name = approved.Name
			data, _ = wsprofiles.DecodeBusiness(approved.Data)
		} else if !errors.Is(aerr, wsprofiles.ErrNotFound) {
			return aerr
		}
	default:
		return err
	}
	MergeProducts(&data, products)
	raw, err := wsprofiles.MarshalData(data)
	if err != nil {
		return err
	}
	_, err = s.Profiles.UpsertDraft(ctx, workspaceID, wsprofiles.UpsertDraftRequest{
		Kind: wsprofiles.KindBusiness,
		Name: name,
		Data: raw,
	})
	return err
}

func (s *Service) crawlWebsiteText(ctx context.Context, website string) string {
	if s == nil || s.Fetcher == nil {
		return ""
	}
	crawl := leadweb.CrawlSite(ctx, s.Fetcher, website, leadweb.CrawlOptions{
		MaxPages:       6,
		MaxDepth:       1,
		PerPageTimeout: 5 * time.Second,
		SiteBudget:     12 * time.Second,
		SeedPaths:      []string{"/", "/product", "/products", "/platform", "/solutions", "/features", "/about", "/pricing"},
	})
	guard := aicol.Guard{On: true}
	var b strings.Builder
	const maxChars = 12000
	for _, p := range crawl.Pages {
		if b.Len() >= maxChars {
			break
		}
		chunk := strings.TrimSpace(strings.Join([]string{p.Cleaned.Title, p.Cleaned.MetaDesc, p.Cleaned.CleanText}, " "))
		if chunk == "" {
			continue
		}
		fenced := guard.Untrusted(trimRunes(chunk, 2500), p.SourceURL)
		entry := fmt.Sprintf("[SOURCE_URL: %s]\n%s\n\n", p.SourceURL, fenced)
		if b.Len()+len(entry) > maxChars {
			rem := maxChars - b.Len()
			if rem > 0 {
				b.WriteString(trimRunes(entry, rem))
			}
			break
		}
		b.WriteString(entry)
	}
	return strings.TrimSpace(b.String())
}
