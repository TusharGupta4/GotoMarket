package wsprofiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/tenancy"
)

var (
	ErrNotFound              = errors.New("workspace profile not found")
	ErrImmutable             = errors.New("approved profiles are immutable")
	ErrInvalidKind           = errors.New("invalid profile kind")
	ErrInvalidStatus         = errors.New("invalid profile status transition")
	ErrEmptyWorkspace        = errors.New("workspace id required")
	ErrStaleRequiresReapprove = errors.New("stale strategies require review and re-approval; acknowledging alone does not clear the gate")
	ErrStrategyNotUsable     = errors.New("no approved non-stale target strategy for scope")
	ErrInvalidTargetScope    = errors.New("invalid product or module scope")
)

// Store persists workspace_profiles under FORCE RLS via tenancy.InWorkspace.
type Store struct {
	Pool *pgxpool.Pool
}

func (s *Store) require() error {
	if s == nil || s.Pool == nil {
		return errors.New("wsprofiles store not configured")
	}
	return nil
}

func scanProfile(row pgx.Row) (Profile, error) {
	var p Profile
	var parent *int
	var approvedAt *time.Time
	var data []byte
	var productID, moduleID *string
	err := row.Scan(
		&p.ID, &p.WorkspaceID, &p.Kind, &p.Name, &p.Version, &p.Status,
		&p.StaleContext, &p.ScopeKey, &productID, &moduleID, &parent, &data,
		&approvedAt, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return Profile{}, err
	}
	p.ParentBusinessVersion = parent
	p.ApprovedAt = approvedAt
	if productID != nil {
		p.ProductID = *productID
	}
	if moduleID != nil {
		p.ModuleID = *moduleID
	}
	if len(data) == 0 {
		p.Data = json.RawMessage(`{}`)
	} else {
		p.Data = json.RawMessage(data)
	}
	return p, nil
}

const profileCols = `id, workspace_id, kind, name, version, status, stale_context,
 scope_key, product_id, module_id, parent_business_version, data, approved_at, created_at, updated_at`

// GetByID returns a profile by id within the workspace.
func (s *Store) GetByID(ctx context.Context, workspaceID, id string) (Profile, error) {
	if err := s.require(); err != nil {
		return Profile{}, err
	}
	if workspaceID == "" || id == "" {
		return Profile{}, ErrNotFound
	}
	var out Profile
	err := tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		p, err := scanProfile(tx.QueryRow(ctx,
			`SELECT `+profileCols+` FROM workspace_profiles WHERE id=$1 AND workspace_id=$2`, id, workspaceID))
		if err != nil {
			return err
		}
		out = p
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, ErrNotFound
	}
	return out, err
}

// ListOptions filters List results. Empty fields are ignored.
// FilterScope, when true, restricts to ExactScopeKey (including empty company scope).
type ListOptions struct {
	Kind           string
	Status         string
	FilterScope    bool
	ExactScopeKey  string
}

// List returns profiles for a workspace with optional filters.
func (s *Store) List(ctx context.Context, workspaceID, kind, status string) ([]Profile, error) {
	return s.ListOpts(ctx, workspaceID, ListOptions{Kind: kind, Status: status})
}

// ListOpts returns profiles for a workspace with structured filters.
func (s *Store) ListOpts(ctx context.Context, workspaceID string, opt ListOptions) ([]Profile, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	if workspaceID == "" {
		return nil, ErrEmptyWorkspace
	}
	var out []Profile
	err := tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		q := `SELECT ` + profileCols + ` FROM workspace_profiles WHERE workspace_id=$1`
		args := []any{workspaceID}
		n := 2
		if opt.Kind != "" {
			q += fmt.Sprintf(` AND kind=$%d`, n)
			args = append(args, opt.Kind)
			n++
		}
		if opt.Status != "" {
			q += fmt.Sprintf(` AND status=$%d`, n)
			args = append(args, opt.Status)
			n++
		}
		if opt.FilterScope {
			q += fmt.Sprintf(` AND scope_key=$%d`, n)
			args = append(args, opt.ExactScopeKey)
			n++
		}
		_ = n
		q += ` ORDER BY kind ASC, scope_key ASC, version DESC`
		rows, err := tx.Query(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			p, err := scanProfile(rows)
			if err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	return out, err
}

// CurrentApproved returns the approved profile for a kind+scope, or ErrNotFound.
func (s *Store) CurrentApproved(ctx context.Context, workspaceID, kind string) (Profile, error) {
	return s.CurrentApprovedScoped(ctx, workspaceID, kind, "")
}

// CurrentApprovedScoped returns the approved profile for kind+scope_key.
func (s *Store) CurrentApprovedScoped(ctx context.Context, workspaceID, kind, scopeKey string) (Profile, error) {
	if err := s.require(); err != nil {
		return Profile{}, err
	}
	var out Profile
	err := tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		p, err := scanProfile(tx.QueryRow(ctx,
			`SELECT `+profileCols+` FROM workspace_profiles
			 WHERE workspace_id=$1 AND kind=$2 AND scope_key=$3 AND status='approved'`,
			workspaceID, kind, scopeKey))
		if err != nil {
			return err
		}
		out = p
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, ErrNotFound
	}
	return out, err
}

// CurrentDraft returns the draft for a kind at company scope, or ErrNotFound.
func (s *Store) CurrentDraft(ctx context.Context, workspaceID, kind string) (Profile, error) {
	return s.CurrentDraftScoped(ctx, workspaceID, kind, "")
}

// CurrentDraftScoped returns the draft for kind+scope_key.
func (s *Store) CurrentDraftScoped(ctx context.Context, workspaceID, kind, scopeKey string) (Profile, error) {
	if err := s.require(); err != nil {
		return Profile{}, err
	}
	var out Profile
	err := tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		p, err := scanProfile(tx.QueryRow(ctx,
			`SELECT `+profileCols+` FROM workspace_profiles
			 WHERE workspace_id=$1 AND kind=$2 AND scope_key=$3 AND status='draft'`,
			workspaceID, kind, scopeKey))
		if err != nil {
			return err
		}
		out = p
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, ErrNotFound
	}
	return out, err
}

// UpsertDraft creates or updates the single draft for a kind+scope. Never touches approved rows.
func (s *Store) UpsertDraft(ctx context.Context, workspaceID string, req UpsertDraftRequest) (Profile, error) {
	if err := s.require(); err != nil {
		return Profile{}, err
	}
	if workspaceID == "" {
		return Profile{}, ErrEmptyWorkspace
	}
	if !ValidKind(req.Kind) {
		return Profile{}, ErrInvalidKind
	}
	scopeKey, productID, moduleID, err := NormalizeScopeFields(req.Kind, req.ScopeKey, req.ProductID, req.ModuleID)
	if err != nil {
		return Profile{}, err
	}
	data := req.Data
	if len(data) == 0 {
		data = json.RawMessage(`{}`)
	}
	name := req.Name
	if name == "" {
		name = defaultName(req.Kind)
	}
	var out Profile
	err = tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		var existingID string
		var existingData []byte
		err := tx.QueryRow(ctx,
			`SELECT id, data FROM workspace_profiles
			 WHERE workspace_id=$1 AND kind=$2 AND scope_key=$3 AND status='draft'`,
			workspaceID, req.Kind, scopeKey).Scan(&existingID, &existingData)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// Business drafts: preserve module intelligence across partial saves.
		if req.Kind == KindBusiness {
			merged, mErr := PreserveBusinessModuleIntelligence(data, existingData)
			if mErr != nil {
				return mErr
			}
			data = merged
		}
		var productAny, moduleAny any
		if productID != "" {
			productAny = productID
		}
		if moduleID != "" {
			moduleAny = moduleID
		}
		if existingID != "" {
			_, err = tx.Exec(ctx, `
				UPDATE workspace_profiles
				SET name=$1, data=$2, parent_business_version=$3, product_id=$4, module_id=$5, updated_at=now()
				WHERE id=$6 AND workspace_id=$7 AND status='draft'`,
				name, []byte(data), req.ParentBusinessVersion, productAny, moduleAny, existingID, workspaceID)
			if err != nil {
				return err
			}
			p, err := scanProfile(tx.QueryRow(ctx,
				`SELECT `+profileCols+` FROM workspace_profiles WHERE id=$1`, existingID))
			if err != nil {
				return err
			}
			out = p
			return nil
		}
		nextVer := 1
		err = tx.QueryRow(ctx,
			`SELECT COALESCE(MAX(version), 0) + 1 FROM workspace_profiles
			 WHERE workspace_id=$1 AND kind=$2 AND scope_key=$3`,
			workspaceID, req.Kind, scopeKey).Scan(&nextVer)
		if err != nil {
			return err
		}
		id := uuid.NewString()
		_, err = tx.Exec(ctx, `
			INSERT INTO workspace_profiles
			  (id, workspace_id, kind, name, version, status, stale_context, scope_key, product_id, module_id,
			   parent_business_version, data, created_at, updated_at)
			VALUES ($1,$2,$3,$4,$5,'draft',false,$6,$7,$8,$9,$10,now(),now())`,
			id, workspaceID, req.Kind, name, nextVer, scopeKey, productAny, moduleAny,
			req.ParentBusinessVersion, []byte(data))
		if err != nil {
			return err
		}
		p, err := scanProfile(tx.QueryRow(ctx,
			`SELECT `+profileCols+` FROM workspace_profiles WHERE id=$1`, id))
		if err != nil {
			return err
		}
		out = p
		return nil
	})
	return out, err
}

// ApproveDraft promotes a draft to approved, archives the previous approved row for the same scope,
// stamps parent_business_version from the current approved Business Profile, and when kind=business
// marks all target profiles stale_context=true.
func (s *Store) ApproveDraft(ctx context.Context, workspaceID, draftID string) (Profile, error) {
	if err := s.require(); err != nil {
		return Profile{}, err
	}
	var out Profile
	err := tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		draft, err := scanProfile(tx.QueryRow(ctx,
			`SELECT `+profileCols+` FROM workspace_profiles
			 WHERE id=$1 AND workspace_id=$2 FOR UPDATE`, draftID, workspaceID))
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if draft.Status != StatusDraft {
			return ErrInvalidStatus
		}

		parentBiz := draft.ParentBusinessVersion
		if draft.Kind != KindBusiness {
			var bizVer int
			berr := tx.QueryRow(ctx, `
				SELECT version FROM workspace_profiles
				WHERE workspace_id=$1 AND kind=$2 AND scope_key='' AND status='approved'`,
				workspaceID, KindBusiness).Scan(&bizVer)
			if berr == nil {
				parentBiz = &bizVer
			}
		}

		_, err = tx.Exec(ctx, `
			UPDATE workspace_profiles
			SET status='archived', updated_at=now()
			WHERE workspace_id=$1 AND kind=$2 AND scope_key=$3 AND status='approved'`,
			workspaceID, draft.Kind, draft.ScopeKey)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE workspace_profiles
			SET status='approved', approved_at=now(), stale_context=false,
			    parent_business_version=$3, updated_at=now()
			WHERE id=$1 AND workspace_id=$2 AND status='draft'`,
			draftID, workspaceID, parentBiz)
		if err != nil {
			return err
		}
		if draft.Kind == KindBusiness {
			_, err = tx.Exec(ctx, `
				UPDATE workspace_profiles
				SET stale_context=true, updated_at=now()
				WHERE workspace_id=$1
				  AND kind IN ('customer_icp','investor_target','competitor_target','partner_target')
				  AND status IN ('draft','approved')`,
				workspaceID)
			if err != nil {
				return err
			}
		}
		p, err := scanProfile(tx.QueryRow(ctx,
			`SELECT `+profileCols+` FROM workspace_profiles WHERE id=$1`, draftID))
		if err != nil {
			return err
		}
		out = p
		return nil
	})
	return out, err
}

// AcknowledgeStale records that a human saw the stale banner but does NOT clear
// stale_context on approved target strategies (V4.1: ack alone never bypasses the gate).
// For drafts it may clear the flag so editing can continue; discovery still requires approval.
func (s *Store) AcknowledgeStale(ctx context.Context, workspaceID, id string) (Profile, error) {
	if err := s.require(); err != nil {
		return Profile{}, err
	}
	var out Profile
	err := tenancy.InWorkspace(ctx, s.Pool, workspaceID, func(tx pgx.Tx) error {
		p, err := scanProfile(tx.QueryRow(ctx,
			`SELECT `+profileCols+` FROM workspace_profiles WHERE id=$1 AND workspace_id=$2 FOR UPDATE`,
			id, workspaceID))
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if IsTargetKind(p.Kind) && p.Status == StatusApproved && p.StaleContext {
			return ErrStaleRequiresReapprove
		}
		_, err = tx.Exec(ctx, `
			UPDATE workspace_profiles
			SET stale_context=false, updated_at=now()
			WHERE id=$1 AND workspace_id=$2 AND status='draft'`, id, workspaceID)
		if err != nil {
			return err
		}
		p2, err := scanProfile(tx.QueryRow(ctx,
			`SELECT `+profileCols+` FROM workspace_profiles WHERE id=$1`, id))
		if err != nil {
			return err
		}
		out = p2
		return nil
	})
	return out, err
}

// RequireUsableTargetStrategy returns the approved, non-stale strategy for kind+scope
// that is compatible with the current approved Business Profile version.
func (s *Store) RequireUsableTargetStrategy(ctx context.Context, workspaceID, kind, scopeKey string) (Profile, error) {
	p, err := s.CurrentApprovedScoped(ctx, workspaceID, kind, scopeKey)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Profile{}, ErrStrategyNotUsable
		}
		return Profile{}, err
	}
	if p.StaleContext {
		return Profile{}, ErrStrategyNotUsable
	}
	biz, berr := s.CurrentApprovedScoped(ctx, workspaceID, KindBusiness, "")
	if berr == nil && p.ParentBusinessVersion != nil && *p.ParentBusinessVersion != biz.Version {
		return Profile{}, ErrStrategyNotUsable
	}
	return p, nil
}

func defaultName(kind string) string {
	switch kind {
	case KindBusiness:
		return "Business Profile"
	case KindCustomerICP:
		return "Customer Target Strategy"
	case KindInvestorTarget:
		return "Investor Target Strategy"
	case KindCompetitorTarget:
		return "Competitor Target"
	case KindPartnerTarget:
		return "Partner Target"
	default:
		return "Profile"
	}
}
