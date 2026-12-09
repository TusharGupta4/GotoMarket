#!/usr/bin/env python3
"""Step 1 Ground-Truth Export & Customer Discovery Benchmark Evaluator.

Stdlib-only script that exports stored leads and quality_gate rejections from
Main Postgres into docs/benchmarks/customer_eval_ground_truth.csv, and computes
baseline + post-fix precision, false-rejection, recall, contactability,
Product Fit, and per-strategy metrics.

Usage:
  python scripts/eval_customer_benchmark.py --export-template
  python scripts/eval_customer_benchmark.py
"""

from __future__ import annotations

import argparse
import csv
import json
import subprocess
import sys
from collections import Counter
from pathlib import Path
from urllib.parse import urlparse

DEFAULT_CSV = Path("docs/benchmarks/customer_eval_ground_truth.csv")
DEFAULT_WORKSPACE = "ed5d4ca8-7437-4ca4-a17f-80ddeb5bb58c"
BENCHMARK_JOBS = (
    "verifycust_p01_20261207",
    "verifycust_p01_20261207_v2",
    "verifycust_p02_20261207",
    "verifycust_ab_20261207",
)

CSV_COLUMNS = [
    "id",
    "split",
    "institution_name",
    "official_domain",
    "city",
    "state",
    "source",
    "collection_job_id",
    "pipeline_status",
    "pipeline_reason",
    "pipeline_score",
    "pipeline_product_fit",
    "pipeline_email",
    "pipeline_phone",
    "pipeline_has_dm",
    "label_target",
    "label_reason",
    "has_role_mailbox",
    "has_phone",
    "has_named_decision_maker",
    "product_fit_expected",
]


def run_psql(sql: str, container: str = "opengtm-postgres-1") -> str:
    cmd = ["docker", "exec", "-i", container, "psql", "-v", "ON_ERROR_STOP=1", "-U", "yupcha", "-d", "yupcha", "-t", "-A", "-F", "\t"]
    res = subprocess.run(cmd, input=sql, capture_output=True, text=True, encoding="utf-8", check=True)
    return res.stdout


def extract_domain(url: str) -> str:
    u = (url or "").strip()
    if not u:
        return ""
    if "://" not in u:
        u = "https://" + u
    host = (urlparse(u).hostname or "").lower()
    if host.startswith("www."):
        host = host[4:]
    return host


def load_existing_labels(path: Path) -> dict[str, dict[str, str]]:
    if not path.exists():
        return {}
    existing: dict[str, dict[str, str]] = {}
    with path.open("r", encoding="utf-8", newline="") as f:
        for row in csv.DictReader(f):
            key = f"{row.get('source', '')}::{row.get('institution_name', '').strip().lower()}"
            existing[key] = row
    return existing


def export_template(out_path: Path, workspace_id: str, container: str) -> None:
    existing = load_existing_labels(out_path)
    jobs_sql = ", ".join(f"'{j}'" for j in BENCHMARK_JOBS)

    stored_sql = f"""
    SELECT
        l.id::text,
        replace(coalesce(l.company, ''), chr(9), ' '),
        replace(coalesce(l.website, ''), chr(9), ' '),
        replace(coalesce(l.city, ''), chr(9), ' '),
        replace(coalesce(l.state, ''), chr(9), ' '),
        coalesce(l.collection_job_id, ''),
        coalesce(l.score::text, '0'),
        coalesce(CASE WHEN coalesce(l.field_provenance, '') LIKE '{{%' THEN (l.field_provenance::jsonb)->>'product_fit_status' END, ''),
        coalesce(CASE WHEN coalesce(l.field_provenance, '') LIKE '{{%' THEN (l.field_provenance::jsonb)->>'product_fit_score' END, ''),
        replace(coalesce(l.email, ''), chr(9), ' '),
        replace(coalesce(l.phone, ''), chr(9), ' '),
        CASE WHEN coalesce(l.decision_makers, '') NOT IN ('', '[]', 'null') THEN 'yes' ELSE 'no' END
    FROM leads l
    LEFT JOIN collection_jobs cj ON cj.id = l.collection_job_id
    WHERE l.workspace_id = '{workspace_id}'
      AND (
        l.collection_job_id IN ({jobs_sql})
        OR (cj.query ILIKE '%Universities%' OR cj.query ILIKE '%Higher Education%')
      )
    ORDER BY
      CASE WHEN l.collection_job_id IN ({jobs_sql}) THEN 0 ELSE 1 END,
      l.id DESC
    LIMIT 120;
    """

    rows: list[dict[str, str]] = []
    seen_names: set[str] = set()

    for line in run_psql(stored_sql, container).splitlines():
        if not line.strip():
            continue
        parts = line.split("\t")
        if len(parts) < 12:
            continue
        lid, company, website, city, state, job_id, score, pf_status, pf_score, email, phone, has_dm = parts[:12]
        norm_key = company.strip().lower()
        if not norm_key or norm_key in seen_names:
            continue
        seen_names.add(norm_key)
        pf_val = pf_score if pf_score else (pf_status or "null")
        rows.append({
            "id": f"lead:{lid}",
            "institution_name": company.strip(),
            "official_domain": extract_domain(website),
            "city": city.strip(),
            "state": state.strip(),
            "source": "stored_lead",
            "collection_job_id": job_id.strip(),
            "pipeline_status": "stored",
            "pipeline_reason": "",
            "pipeline_score": score.strip(),
            "pipeline_product_fit": pf_val,
            "pipeline_email": email.strip(),
            "pipeline_phone": phone.strip(),
            "pipeline_has_dm": has_dm.strip(),
        })
        if len(rows) >= 60:
            break

    rej_sql = f"""
    SELECT job_id, details
    FROM collection_job_stages
    WHERE job_id IN ({jobs_sql}) AND stage = 'quality_gate'
    ORDER BY id DESC;
    """
    for line in run_psql(rej_sql, container).splitlines():
        if not line.strip() or "\t" not in line:
            continue
        job_id, details_raw = line.split("\t", 1)
        try:
            details = json.loads(details_raw)
        except json.JSONDecodeError:
            continue
        for item in details.get("rejected_details") or []:
            comp = (item.get("company") or "").strip()
            norm_key = comp.lower()
            if not norm_key or norm_key in seen_names:
                continue
            seen_names.add(norm_key)
            rows.append({
                "id": f"rej:{job_id}:{len(rows)+1}",
                "institution_name": comp,
                "official_domain": extract_domain(item.get("website") or ""),
                "city": "",
                "state": "",
                "source": "quality_gate_rejection",
                "collection_job_id": job_id.strip(),
                "pipeline_status": "rejected",
                "pipeline_reason": (item.get("reason") or "").strip(),
                "pipeline_score": "0",
                "pipeline_product_fit": "null",
                "pipeline_email": "",
                "pipeline_phone": "",
                "pipeline_has_dm": "no",
            })

    out_path.parent.mkdir(parents=True, exist_ok=True)
    with out_path.open("w", encoding="utf-8", newline="") as f:
        writer = csv.DictWriter(f, fieldnames=CSV_COLUMNS)
        writer.writeheader()
        for idx, r in enumerate(rows):
            # Deterministic ~30% frozen holdout split (every 3rd row, capped around 30 rows)
            default_split = "frozen_holdout" if (idx % 3 == 2 and idx < 90) else "dev"
            prev_key = f"{r['source']}::{r['institution_name'].lower()}"
            prev = existing.get(prev_key, {})
            r["split"] = prev.get("split") or default_split
            for col in ("label_target", "label_reason", "has_role_mailbox", "has_phone", "has_named_decision_maker", "product_fit_expected"):
                r[col] = prev.get(col, "")
            writer.writerow(r)

    print(f"Exported {len(rows)} rows to {out_path} (stored={sum(1 for r in rows if r['source']=='stored_lead')}, rejected={sum(1 for r in rows if r['source']=='quality_gate_rejection')}).")


def print_strategy_metrics(container: str) -> None:
    jobs_sql = ", ".join(f"'{j}'" for j in BENCHMARK_JOBS)
    sql = f"""
    SELECT job_id, details
    FROM collection_job_stages
    WHERE job_id IN ({jobs_sql}) AND stage = 'store'
    ORDER BY id;
    """
    try:
        out = run_psql(sql, container)
    except subprocess.CalledProcessError:
        print("\n[Strategy Metrics] Postgres unavailable; skipping live strategy_metrics lookup.")
        return

    print("\n=== Per-Strategy Contribution (Live Benchmark Runs) ===")
    for line in out.splitlines():
        if not line.strip() or "\t" not in line:
            continue
        job_id, details_raw = line.split("\t", 1)
        try:
            sm = json.loads(details_raw).get("strategy_metrics")
        except json.JSONDecodeError:
            sm = None
        if not isinstance(sm, dict):
            continue
        non_empty = {
            k: v for k, v in sm.items()
            if isinstance(v, dict) and (v.get("raw_results", 0) > 0 or v.get("stored_candidates", 0) > 0)
        }
        print(f"- {job_id}:")
        for strat, m in sorted(non_empty.items()):
            print(
                f"    {strat:18s} raw={m.get('raw_results',0):2d} sub={m.get('submitted',0):2d} "
                f"uniq={m.get('unique_candidates',0):2d} qg_rej={m.get('quality_gate_rejected',0):2d} "
                f"stored={m.get('stored_candidates',0):2d}"
            )


def pct(num: int, den: int) -> str:
    return f"{(100.0 * num / den):.1f}% ({num}/{den})" if den > 0 else "N/A (0/0)"


def report(csv_path: Path, container: str) -> None:
    if not csv_path.exists():
        print(f"Ground-truth CSV not found at {csv_path}. Run with --export-template first.", file=sys.stderr)
        sys.exit(1)

    with csv_path.open("r", encoding="utf-8", newline="") as f:
        rows = list(csv.DictReader(f))

    stored = [r for r in rows if r.get("pipeline_status") == "stored"]
    rejected = [r for r in rows if r.get("pipeline_status") == "rejected"]
    splits = Counter(r.get("split", "dev") for r in rows)

    print("=== Step 1 Customer Discovery Baseline Report ===")
    print(f"CSV: {csv_path} | Total rows: {len(rows)} | stored={len(stored)}, rejected={len(rejected)} | splits={dict(splits)}")

    # Structural metrics (work immediately, before manual labels)
    has_email = sum(1 for r in stored if (r.get("pipeline_email") or "").strip())
    has_phone = sum(1 for r in stored if (r.get("pipeline_phone") or "").strip())
    has_dm = sum(1 for r in stored if (r.get("pipeline_has_dm") or "").strip().lower() == "yes")
    has_any_contact = sum(
        1 for r in stored
        if (r.get("pipeline_email") or "").strip()
        or (r.get("pipeline_phone") or "").strip()
        or (r.get("pipeline_has_dm") or "").strip().lower() == "yes"
    )
    non_null_pf = sum(
        1 for r in stored
        if (r.get("pipeline_product_fit") or "").strip().lower() not in ("", "null", "unknown", "none")
    )

    print("\n=== Structural Pipeline Metrics (Stored Leads) ===")
    print(f"  Email present:           {pct(has_email, len(stored))}")
    print(f"  Phone present:           {pct(has_phone, len(stored))}")
    print(f"  Named DM present:        {pct(has_dm, len(stored))}")
    print(f"  Any actionable contact:  {pct(has_any_contact, len(stored))}")
    print(f"  Non-null Product Fit:    {pct(non_null_pf, len(stored))}")

    # Labelled evaluation metrics
    labelled = [r for r in rows if (r.get("label_target") or "").strip()]
    print(f"\n=== Ground-Truth Labelled Metrics ({len(labelled)}/{len(rows)} rows labelled) ===")
    if not labelled:
        print("  No human labels yet. Fill `label_target` in the CSV per docs/benchmarks/LABELLING_GUIDE.md and re-run.")
    else:
        for subset_name, subset in [
            ("ALL", labelled),
            ("DEV", [r for r in labelled if r.get("split") != "frozen_holdout"]),
            ("FROZEN_HOLDOUT", [r for r in labelled if r.get("split") == "frozen_holdout"]),
        ]:
            if not subset:
                continue
            lab_stored = [r for r in subset if r.get("pipeline_status") == "stored"]
            lab_good = [r for r in subset if r.get("label_target") == "good_target"]
            stored_good = [r for r in lab_stored if r.get("label_target") == "good_target"]
            rej_good = [r for r in lab_good if r.get("pipeline_status") == "rejected"]
            print(f"  [{subset_name}] rows={len(subset)}")
            print(f"    Precision (stored good / stored):        {pct(len(stored_good), len(lab_stored))}")
            print(f"    False Rejection (rej good / all good):   {pct(len(rej_good), len(lab_good))}")
            print(f"    Recall (stored good / all good):         {pct(len(stored_good), len(lab_good))}")

    print_strategy_metrics(container)


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--csv", type=Path, default=DEFAULT_CSV)
    ap.add_argument("--workspace-id", default=DEFAULT_WORKSPACE)
    ap.add_argument("--container", default="opengtm-postgres-1")
    ap.add_argument("--export-template", action="store_true")
    args = ap.parse_args()

    if args.export_template:
        export_template(args.csv, args.workspace_id, args.container)
    report(args.csv, args.container)


if __name__ == "__main__":
    main()
