#!/usr/bin/env bash
# Runs Go PostgreSQL integration tests against yupcha_test.
# Expects POSTGRES_USER / POSTGRES_PASSWORD in the environment (e.g. via --env-file).
set -euo pipefail
export PATH=/usr/local/go/bin:${PATH:-/usr/bin:/bin}
USER_NAME="${POSTGRES_USER:-yupcha}"
if [[ -z "${POSTGRES_PASSWORD:-}" ]]; then
  echo "POSTGRES_PASSWORD is required" >&2
  exit 1
fi
export TEST_DATABASE_URL="postgresql://${USER_NAME}:${POSTGRES_PASSWORD}@postgres:5432/yupcha_test"
echo "Running PG integration tests against yupcha_test as ${USER_NAME} (password redacted)"
go test ./internal/companyintel/ ./internal/wsprofiles/ ./internal/testpg/ -count=1 -timeout 5m
