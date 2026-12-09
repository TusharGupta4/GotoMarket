-- +goose Up
-- Business document metadata for Phase 1 secure ingestion (FORCE RLS).
-- Original bytes live on disk under dataDir via DocStore; this table tracks metadata + extraction status.

CREATE TABLE business_documents (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  workspace_id varchar NOT NULL,
  business_profile_id uuid REFERENCES workspace_profiles(id) ON DELETE SET NULL,
  product_id text,
  module_id text,
  filename text NOT NULL,
  content_type text NOT NULL DEFAULT '',
  byte_size bigint NOT NULL CHECK (byte_size >= 0),
  sha256 text NOT NULL,
  storage_path text NOT NULL,
  extracted_char_count integer NOT NULL DEFAULT 0 CHECK (extracted_char_count >= 0),
  extraction_status text NOT NULL DEFAULT 'pending'
    CHECK (extraction_status IN ('pending', 'extracted', 'failed')),
  error_message text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX ix_business_documents_workspace_created
  ON business_documents (workspace_id, created_at DESC);

CREATE INDEX ix_business_documents_workspace_profile
  ON business_documents (workspace_id, business_profile_id);

CREATE UNIQUE INDEX uq_business_documents_workspace_sha
  ON business_documents (workspace_id, sha256);

ALTER TABLE business_documents ENABLE ROW LEVEL SECURITY;
ALTER TABLE business_documents FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON business_documents
  USING (workspace_id = current_setting('app.workspace_id', true))
  WITH CHECK (workspace_id = current_setting('app.workspace_id', true));

-- +goose Down
DROP POLICY IF EXISTS workspace_isolation ON business_documents;
DROP TABLE IF EXISTS business_documents;
