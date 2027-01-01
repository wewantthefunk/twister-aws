#!/usr/bin/env bash
# From repo: test/test-aws-python.sh — venv, boto3 smoke tests against Twister
# (Secrets Manager get-secret, then SSM get-parameter).
# Picks the first data row (after optional header) from data/credentials.csv and exports
# AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY (same path rules as a server using data/ for creds).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CRED_CSV="${ROOT}/data/credentials.csv"

if [[ ! -f "$CRED_CSV" ]]; then
  echo "error: credentials file not found: ${CRED_CSV}" >&2
  echo "  (expected path: <repo>/data/credentials.csv relative to this script in test/)" >&2
  exit 1
fi

# shellcheck disable=SC2016,SC2091,SC2312
set +e
export_script="$(python3 - "$CRED_CSV" <<'PY'
import csv, shlex, sys

path = sys.argv[1]
with open(path, newline="") as f:
    rows = list(csv.reader(f))
start = 0
if len(rows) > 0 and len(rows[0]) >= 2:
    h = rows[0][0].strip().lower()
    if h in ("access_key_id", "access key id"):
        start = 1
for row in rows[start:]:
    if len(row) < 2:
        continue
    ak, sk = row[0].strip(), row[1].strip()
    if ak and sk:
        print(f"export AWS_ACCESS_KEY_ID={shlex.quote(ak)}")
        print(f"export AWS_SECRET_ACCESS_KEY={shlex.quote(sk)}")
        sys.exit(0)
sys.exit(1)
PY
)"
py_ec=$?
set -e
if [[ $py_ec -ne 0 || -z "$export_script" ]]; then
  echo "error: no valid access_key_id,secret row in ${CRED_CSV}" >&2
  exit 1
fi
eval "$export_script"
unset export_script

cd "$ROOT"
if [[ ! -d .venv ]]; then
  python3 -m venv .venv
fi
# shellcheck source=/dev/null
. .venv/bin/activate
pip install --disable-pip-version-check -q -r "${ROOT}/test/requirements.txt"

ENDPOINT="http://127.0.0.1:8080"
REGION="us-east-1"
NAME="twister-smoke-$$"

# Create or delete the temporary secret and parameter that the example scripts read.
fixtures() {
  python3 - "$1" "${ENDPOINT}" "${REGION}" "${NAME}" <<'PY'
import sys
import boto3

action, endpoint, region, name = sys.argv[1:]
sm = boto3.client("secretsmanager", endpoint_url=endpoint, region_name=region)
ssm = boto3.client("ssm", endpoint_url=endpoint, region_name=region)
if action == "create":
    sm.create_secret(Name=name, SecretString="smoke-value")
    ssm.put_parameter(Name=f"/{name}", Value="smoke-value", Type="String")
else:
    sm.delete_secret(SecretId=name, ForceDeleteWithoutRecovery=True)
    ssm.delete_parameter(Name=f"/{name}")
PY
}
trap 'fixtures delete >/dev/null 2>&1 || true' EXIT
fixtures create

echo "=== get_secret_value (${REGION}, ${NAME}) ===" >&2
"${ROOT}/test/get_secret_boto3.py" --endpoint-url "${ENDPOINT}" --secret-id "${NAME}" --region "${REGION}"

echo "=== get_parameter (${REGION}, /${NAME}) ===" >&2
"${ROOT}/test/get_parameter_boto3.py" --endpoint-url "${ENDPOINT}" --name "/${NAME}" --region "${REGION}"
