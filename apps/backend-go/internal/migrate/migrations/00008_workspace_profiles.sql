-- +goose Up
-- Persistent Business & Target Profiles (Phase 1).
-- Immutable approved versions: never UPDATE an approved row's data; approve creates a new version
-- and archives the previous approved row for the same (workspace_id, kind).

CREATE TABLE workspace_profiles (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  workspace_id varchar NOT NULL,
  kind text NOT NULL CHECK (kind IN ('business', 'customer_icp', 'investor_target', 'competitor_target', 'partner_target')),
  name text NOT NULL DEFAULT '',
  version integer NOT NULL CHECK (version >= 1),
  status text NOT NULL CHECK (status IN ('draft', 'approved', 'archived')),
  stale_context boolean NOT NULL DEFAULT false,
  parent_business_version integer,
  data jsonb NOT NULL DEFAULT '{}'::jsonb,
  approved_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (workspace_id, kind, version)
);

CREATE UNIQUE INDEX uq_workspace_profiles_one_draft
  ON workspace_profiles (workspace_id, kind)
  WHERE status = 'draft';

CREATE UNIQUE INDEX uq_workspace_profiles_one_approved
  ON workspace_profiles (workspace_id, kind)
  WHERE status = 'approved';

CREATE INDEX ix_workspace_profiles_workspace_kind_status
  ON workspace_profiles (workspace_id, kind, status);

ALTER TABLE workspace_profiles ENABLE ROW LEVEL SECURITY;
ALTER TABLE workspace_profiles FORCE ROW LEVEL SECURITY;
CREATE POLICY workspace_isolation ON workspace_profiles
  USING (workspace_id = current_setting('app.workspace_id', true))
  WITH CHECK (workspace_id = current_setting('app.workspace_id', true));

-- +goose Down
DROP POLICY IF EXISTS workspace_isolation ON workspace_profiles;
DROP TABLE IF EXISTS workspace_profiles;
