# Customer Discovery Ground-Truth Labelling Guide

This 1-page guide defines consistent human labelling rules for evaluating OpenGTM Customer discovery runs (e.g., **iCloudEMS / QBMS** targeting Indian Higher Education).

> **Important:** Always label rows **by hand** (or by your sales team). Never auto-label with an LLM. Keep ~30 rows marked `split = frozen_holdout` untouched for unbiased evaluation.

---

## 1. `label_target` Definitions

| Value | When to Use | Examples |
|---|---|---|
| **`good_target`** | A real, degree-granting Indian higher-education institution (university, deemed-to-be-university, autonomous college, engineering/law/management/medical college, or genuine UGC/AICTE-recognized Indian campus of a foreign university) that could realistically evaluate/buy the pinned product/module. | *IIT Bombay*, *REVA University*, *MIT World Peace University*, *University of Mumbai*, *AISSMS College of Engineering*, *University of Southampton Delhi Campus* |
| **`not_target`** | Not an eligible buyer for this product/market: K-12 schools, coaching/test-prep centres, EdTech marketplaces/directories, regulatory bodies, or foreign representative/admissions offices with no Indian campus. | *IE University - India & South Asia Office*, *College Board*, *Higher Education School*, coaching centres |
| **`wrong_entity`** | The stored record name/website is corrupted, conflated with a different institution, or points to an unrelated organization. | *Company Profile & FundingPrist University* (if uncleaned/corrupted), or a lead whose website belongs to a completely different entity |

---

## 2. Edge-Case Rules (Keep Consistent)

1. **Deemed-to-be-Universities & Autonomous Colleges:** Label as `good_target` (they run their own examinations and question banks).
2. **Department / Sub-Unit Pages on Official Domains:** If the discovered entity is a legitimate university (e.g. *University of Mumbai*) even if Maps linked a sub-page (`mu.ac.in/...`), label as `good_target` (so false rejections at `quality_gate` are measured honestly).
3. **Foreign Institutions in India:**
   - **Representative / Regional Admissions Office** (e.g., *IE University - India & South Asia Office*): **`not_target`** (`label_reason = foreign_rep_office`).
   - **Genuine Indian Campus** (degree-granting campus in India): **`good_target`**.
4. **Duplicates:** If the same institution appears twice in the sheet under different URLs/spellings, label the cleaner primary row normally and mark the duplicate row `not_target` with `label_reason = duplicate`.

---

## 3. Contact & Fit Columns

- **`has_role_mailbox`**: `yes` / `no` — Does the institution publish a usable official role mailbox (e.g., `coe@`, `registrar@`, `principal@`, `admissions@`, `info@`)?
- **`has_phone`**: `yes` / `no` — Is there a valid Indian institutional phone number?
- **`has_named_decision_maker`**: `yes` / `no` — Is a real target persona named (`Controller of Examinations`, `Dean of Academics`, `Registrar`, `Principal`, `HOD`)?
- **`product_fit_expected`**: Your sales judgement of QBMS / module need: `high`, `medium`, `low`, or `unknown`.
