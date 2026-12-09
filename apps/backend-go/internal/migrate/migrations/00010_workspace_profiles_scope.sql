-- +goose Up
-- Phase 2: scoped Target Strategies (per product/module for customers; company-level for investors).
-- Existing rows keep scope_key='' for backward compatibility (one strategy per kind).

ALTER TABLE workspace_profiles
  ADD COLUMN IF NOT EXISTS scope_key text NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS product_id text,
  ADD COLUMN IF NOT EXISTS module_id text;

-- Replace UNIQUE(workspace_id, kind, version) with scoped uniqueness.
ALTER TABLE workspace_profiles
  DROP CONSTRAINT IF EXISTS workspace_profiles_workspace_id_kind_version_key;

ALTER TABLE workspace_profiles
  ADD CONSTRAINT workspace_profiles_workspace_id_kind_scope_version_key
  UNIQUE (workspace_id, kind, scope_key, version);

DROP INDEX IF EXISTS uq_workspace_profiles_one_draft;
DROP INDEX IF EXISTS uq_workspace_profiles_one_approved;

CREATE UNIQUE INDEX uq_workspace_profiles_one_draft
  ON workspace_profiles (workspace_id, kind, scope_key)
  WHERE status = 'draft';

CREATE UNIQUE INDEX uq_workspace_profiles_one_approved
  ON workspace_profiles (workspace_id, kind, scope_key)
  WHERE status = 'approved';

CREATE INDEX IF NOT EXISTS ix_workspace_profiles_workspace_kind_scope_status
  ON workspace_profiles (workspace_id, kind, scope_key, status);

CREATE INDEX IF NOT EXISTS ix_workspace_profiles_workspace_product_module
  ON workspace_profiles (workspace_id, product_id, module_id);

-- +goose Down
DROP INDEX IF EXISTS ix_workspace_profiles_workspace_product_module;
DROP INDEX IF EXISTS ix_workspace_profiles_workspace_kind_scope_status;
DROP INDEX IF EXISTS uq_workspace_profiles_one_approved;
DROP INDEX IF EXISTS uq_workspace_profiles_one_draft;

ALTER TABLE workspace_profiles
  DROP CONSTRAINT IF EXISTS workspace_profiles_workspace_id_kind_scope_version_key;

ALTER TABLE workspace_profiles
  ADD CONSTRAINT workspace_profiles_workspace_id_kind_version_key
  UNIQUE (workspace_id, kind, version);

CREATE UNIQUE INDEX uq_workspace_profiles_one_draft
  ON workspace_profiles (workspace_id, kind)
  WHERE status = 'draft';

CREATE UNIQUE INDEX uq_workspace_profiles_one_approved
  ON workspace_profiles (workspace_id, kind)
  WHERE status = 'approved';

ALTER TABLE workspace_profiles
  DROP COLUMN IF EXISTS module_id,
  DROP COLUMN IF EXISTS product_id,
  DROP COLUMN IF EXISTS scope_key;
