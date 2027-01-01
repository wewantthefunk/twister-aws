#!/usr/bin/env bash
# Smoke test: create, read and delete a temporary secret and parameter on a running Twister.
# Server loads credentials.csv; AWS CLI must use a key pair that exists there.
# The CLI signs with whatever credentials you export (or your profile); the server only
# sees the access key in Authorization and verifies the signature using the CSV secret.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

if ! command -v aws >/dev/null 2>&1; then
  echo "error: aws CLI not found (install AWS CLI v2 and ensure it is on PATH)" >&2
  exit 1
fi

# Wait until :8080 accepts connections
ready=0
for _ in $(seq 1 100); do
  if bash -c "echo >/dev/tcp/127.0.0.1/8080" 2>/dev/null; then
    ready=1
    break
  fi
  sleep 0.05
done
if [[ "${ready}" -ne 1 ]]; then
  echo "error: server did not become ready on 127.0.0.1:8080" >&2
  exit 1
fi

# set -u: use :- default so an unset key does not trip nounset; export AWS_* first if you rely on them.
echo "AWS CLI signing: AWS_ACCESS_KEY_ID='${AWS_ACCESS_KEY_ID:-}' (export to match a row in ${ROOT}/credentials.csv)" >&2

export AWS_PAGER=""
ENDPOINT="http://localhost:8080"
REGION="us-east-1"
NAME="twister-smoke-$$"
VALUE="smoke-value"

sm() { aws secretsmanager "$@" --endpoint-url "${ENDPOINT}" --region "${REGION}"; }
# SigV4 scope must be ssm (not secretsmanager) for these calls.
ssm() { aws ssm "$@" --endpoint-url "${ENDPOINT}" --region "${REGION}"; }

cleanup() {
  sm delete-secret --secret-id "${NAME}" --force-delete-without-recovery >/dev/null 2>&1 || true
  ssm delete-parameter --name "/${NAME}" >/dev/null 2>&1 || true
}
trap cleanup EXIT

expect() {
  if [[ "$2" != "${VALUE}" ]]; then
    echo "error: $1 returned '$2', expected '${VALUE}'" >&2
    exit 1
  fi
  echo "ok: $1"
}

sm create-secret --name "${NAME}" --secret-string "${VALUE}" >/dev/null
got="$(sm get-secret-value --secret-id "${NAME}" --query SecretString --output text)"
expect "Secrets Manager" "${got}"

ssm put-parameter --name "/${NAME}" --type String --value "${VALUE}" >/dev/null
got="$(ssm get-parameter --name "/${NAME}" --query Parameter.Value --output text)"
expect "SSM Parameter Store" "${got}"
