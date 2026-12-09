package copilot

import (
	"context"
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/leadsread"
)

// prompt.tmpl is services/copilot/prompt.py's f-string with its three holes ({{ICP}}, {{STATS}}, {{OPENUI}}),
// extracted from the recorded prompt (testdata/native_prompt.json pins the bytes).
//
//go:embed prompt.tmpl
var promptTemplate string

// openui_system_prompt.txt is a copy of the repository's data/openui_system_prompt.txt, which Python reads at
// every chat turn from its working directory (/app/data in the image). TestOpenUISpecMatchesData keeps them equal.
//
//go:embed openui_system_prompt.txt
var openUISpec string

// icpText is the ICP block rendered from services/leadgen/config.py ICP (a constant).
const icpText = "**Value Proposition:** Yupcha Superadmin Console — Unified multi-database CRM for candidate tracking, attendance, client management, and automated reporting\n" +
	"**Target Industries:** HR Services, IT Staffing, Recruitment, Workforce Solutions, Payroll, Recruitment Process Outsourcing, Contract Staffing, Executive Search\n" +
	"**Target Cities:** Bangalore, Mumbai, Delhi, Hyderabad, Pune, Chennai, Noida, Gurgaon\n" +
	"**Preferred Size:** 10+ employees\n" +
	"**Preferred Specializations:** IT Staffing, Workforce Management, Recruitment Process Outsourcing, HR SaaS, Staffing & Payroll"

// PromptStats is the part of get_stats() the prompt reads. Nil means no store (Python's store=None).
type PromptStats struct {
	Total  int64
	ByTier map[string]int64
}

// RenderSystemPrompt is build_system_prompt. err != nil renders "Pipeline stats unavailable".
// Uses the legacy hardcoded ICP block (vector parity). Prefer RenderSystemPromptWithICP
// when a workspace Business Profile is available.
func RenderSystemPrompt(st *PromptStats, err error) string {
	return RenderSystemPromptWithICP(st, err, "")
}

// RenderSystemPromptWithICP renders the system prompt with an optional ICP override.
// Empty icp falls back to the legacy Yupcha constant for backward compatibility.
func RenderSystemPromptWithICP(st *PromptStats, err error, icp string) string {
	if strings.TrimSpace(icp) == "" {
		icp = icpText
	}
	var stats string
	if err != nil {
		stats = "Pipeline stats unavailable"
	} else {
		if st == nil {
			st = &PromptStats{}
		}
		tier := func(k string) string { return strconv.FormatInt(st.ByTier[k], 10) }
		stats = "**Total Leads:** " + strconv.FormatInt(st.Total, 10) + "\n" +
			"**By Tier:** Hot: " + tier("hot") + ", Warm: " + tier("warm") + ", Cold: " + tier("cold") +
			", Unqualified: " + tier("unqualified")
	}
	return strings.NewReplacer("{{ICP}}", icp, "{{STATS}}", stats, "{{OPENUI}}", openUISpec).Replace(promptTemplate)
}

// SystemPrompt builds the workspace system prompt from the lead store bound to tx (the
// /internal/copilot/system-prompt RPC). A stats failure is rendered, never returned, like Python.
// When an approved Business Profile exists under RLS, it replaces the hardcoded ICP block.
func SystemPrompt(ctx context.Context, tx pgx.Tx) string {
	s, err := leadsread.Stats(ctx, tx)
	icp := loadBusinessICPBlock(ctx, tx)
	if err != nil {
		return RenderSystemPromptWithICP(nil, err, icp)
	}
	ps := &PromptStats{Total: s.Total, ByTier: map[string]int64{}}
	for _, c := range s.ByTier {
		if !c.Null {
			ps.ByTier[c.Key] = c.N
		}
	}
	return RenderSystemPromptWithICP(ps, nil, icp)
}

func loadBusinessICPBlock(ctx context.Context, tx pgx.Tx) string {
	var data []byte
	err := tx.QueryRow(ctx, `
		SELECT data FROM workspace_profiles
		WHERE kind='business' AND status='approved'
		ORDER BY version DESC LIMIT 1`).Scan(&data)
	if err != nil || len(data) == 0 {
		return ""
	}
	var d struct {
		CompanyName      string   `json:"company_name"`
		Website          string   `json:"website"`
		OneLiner         string   `json:"one_liner"`
		ProductSummary   string   `json:"product_summary"`
		ValueProposition string   `json:"value_proposition"`
		Industries       []string `json:"industries"`
		Geography        []string `json:"geography"`
		IdealCustomer    string   `json:"ideal_customer_note"`
		Fundraising      string   `json:"fundraising_note"`
	}
	if json.Unmarshal(data, &d) != nil {
		return ""
	}
	vp := d.ValueProposition
	if vp == "" {
		vp = d.OneLiner
	}
	if vp == "" {
		vp = d.ProductSummary
	}
	var b strings.Builder
	if vp != "" {
		b.WriteString("**Value Proposition:** " + vp + "\n")
	}
	if d.CompanyName != "" {
		b.WriteString("**Company:** " + d.CompanyName + "\n")
	}
	if d.Website != "" {
		b.WriteString("**Website:** " + d.Website + "\n")
	}
	if len(d.Industries) > 0 {
		b.WriteString("**Target Industries:** " + strings.Join(d.Industries, ", ") + "\n")
	}
	if len(d.Geography) > 0 {
		b.WriteString("**Geography:** " + strings.Join(d.Geography, ", ") + "\n")
	}
	if d.IdealCustomer != "" {
		b.WriteString("**Ideal Customer:** " + d.IdealCustomer + "\n")
	}
	if d.Fundraising != "" {
		b.WriteString("**Fundraising:** " + d.Fundraising + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
