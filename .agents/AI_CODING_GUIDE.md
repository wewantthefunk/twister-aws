# Twister: guide for AI coding assistants

This document tells humans and **AI coding assistants** how to work on **Twister** in a way that matches project intent, keeps quality high, and documents changes for the user.

---

## 1. Purpose of the project

**Twister** is a small **Go** HTTP service that emulates a subset of **real AWS service wire protocols** (SigV4, JSON 1.1, IAM Query form/XML) so clients can point the **AWS CLI or SDK** at Twister with `--endpoint-url` and exercise flows locally (or in controlled environments).

- **In scope today:** **Secrets Manager** and **SSM** (`X-Amz-Target`, JSON 1.1; Secrets Manager includes create/describe/put/update/delete, tags, and resource policy; SSM includes get/put/delete/describe and parameter tags), **S3** path-style REST (scope `s3`: buckets + objects under `s3DataPath/{region}/…`; HeadBucket, location, ACL, tagging, and S3 Control bucket tags for Terraform), **SQS** (scope `sqs`), **STS** `GetCallerIdentity` (scope `sts`, Query form/XML), **Lambda**-compatible control/invoke (scope `lambda`, rest-json `/2015-03-31/...` plus JSON 1.1 `X-Amz-Target` `Lambda_20150331.*`, Docker; see **`docs/LAMBDA.md`**), **EC2** Query API subset (scope `ec2`, form + XML, Docker-backed `RunInstances`; VPC/subnet/security group/key pair/instance lifecycle, tags, and attributes used by Terraform; **`internal/ec2`**, AMI catalog JSON), **IAM** users and access keys (form, XML; `credentials.csv` + `iam.json`), shared **SigV4**, file-backed data (`dataPath` / env).
- **Not a goal:** full parity with every AWS API, production-grade multi-tenant hardening, or reimplementing the entire AWS surface area unless explicitly asked.

When adding a feature, prefer matching **AWS’s documented** request/response shape where practical so the **official AWS CLI** keeps working with `--endpoint-url`.

---

## 2. Repository layout and patterns

| Area | Pattern |
|------|--------|
| **Entry** | `cmd/twister` — `main` wires `config`, `credentials`, `secretstore`, `paramstore`, `s3buckets`, `awsserver` (`PrimaryHandler` + `Router`), mux (`/` + `/health` + `/refresh` + `/readme` + `/readme.html`), `net/http.Server`. |
| **Libraries** | `internal/*` — not importable as an external module API; all product logic lives here. |
| **Configuration** | `server.json` + env (see `docs/GUIDE.md`). `config.ResolveWithDataPath` for basenames + `dataPath`. |
| **Auth** | `credentials.Provider` + CSV allowlist; `sigv4.Verify` uses the **signing service** in the credential scope (`secretsmanager`, `ssm`, `s3`, `sqs`, `lambda`, `iam`, `ec2`, `sts`, …). For JSON 1.1, the scope must **match** the `X-Amz-Target` service prefix (after canonicalization). |
| **HTTP routing** | `internal/awsserver.PrimaryHandler` routes **Lambda** rest-json and S3 REST first; `Router` then reads the body, verifies SigV4, and by scope sends **IAM** / **EC2** / **SQS** / **STS** form handlers or **JSON 1.1** `X-Amz-Target` to `awsserver.Service` implementations. |
| **Service modules** | One package per “AWS product” surface (e.g. `internal/secretsmanager`, `internal/ssm`, `internal/iam`, `internal/ec2`); implement `awsserver.Service` for JSON 1.1 products; IAM/EC2/SQS Query stay separate from JSON 1.1. |
| **Persistence** | Atomic rewrite patterns (temp file + rename) for CSV/JSON; locks where maps are shared (see `credentials.Provider`, `secretstore`, `paramstore`). |
| **Secret files** | **Load order (same for `/refresh`):** `secrets.csv` (primary), then optional **`secrets.json`** (overrides (region, name)), then **seed defaults** for missing demo names. `secrets.json` can be absent. |
| **Parameter files** | Same idea: `parameters.csv` then optional **`parameters.json`** (overrides (region, name)); no seed. See **`docs/GUIDE.md`** and `paramstore` / `ssm` packages. |
| **Health** | `GET/HEAD /health` — no auth, plain `ok` body for orchestration. |
| **Guide** | `GET/HEAD /readme` (plain text) and `/readme.html` (HTML) — no auth; serves the embedded `docs/GUIDE.md` (`internal/readme`). |
| **Console** | `/console/` — authenticated web management UI (`internal/console`). Session cookie + CSRF; not part of the AWS SigV4 data plane. |
| **Refresh** | `GET/POST /refresh` — reload credentials, secret store, parameter store, **IAM** `iam.json`, and **EC2** `state.json` from disk; extend `awsserver.Refresher` when new file-backed state exists. |
| **Container** | `Dockerfile` — multi-stage, static binary (console UI embedded), `TWISTER_DATA_PATH=/app`, non-root `twister` user. **`make run`** uses **`mapPath`** from `server.json` (and `go run ./cmd/mappath`) to bind-mount a host path to `/app` — not the repo root by default; see `docs/GUIDE.md`. Console is on the same published port at `/console/`. |
| **AI / contributor docs** | This file: `.agents/AI_CODING_GUIDE.md` |

**Adding a new JSON 1.1 service:** implement `awsserver.Service` (`ServiceName`, `Handle`), register in `NewRouter` from `main`, allow the service name in `sigv4` if a new scope is needed, add tests, update `docs/GUIDE.md`.

**Adding a new IAM / EC2 / SQS / STS Query action:** extend the relevant package (`internal/iam`, `internal/ec2`, `internal/sqs`, `internal/sts`), align XML/errors with AWS docs where reasonable, add tests, update `docs/GUIDE.md`.

---

## 3. Coding standards

- **Match existing code** in the same file/package: naming, error handling, comments (short and only when non-obvious), test style, import grouping.
- **Minimize diffs** — do not reformat or refactor unrelated code. One focused change is better than a large cleanup mixed with a feature.
- **Go version** — follow `go.mod` (currently Go 1.22+). Use the standard library where sufficient.
- **Security & crypto** — use `crypto` packages correctly; use constant-time comparison where signatures or secrets are compared; do not log secrets.
- **Dependencies** — avoid new third-party dependencies unless the user explicitly approves; default is stdlib + existing patterns.
- **User-facing docs** — see §5; do not add unsolicited top-level `*.md` files unless the user asked.

---

## 4. Tests (required)

- For **all new or materially changed** Go code, **add or update** tests so `go test ./...` passes.
- Prefer **table-driven** tests for multiple cases; use `httptest` for HTTP; use `t.TempDir()` for file-backed tests.
- Cover success paths, important errors, and security-relevant edge cases (bad signatures, empty allowlist, wrong `Content-Type`, etc. where applicable).
- Run **`make test`** (or `go test ./...`) before finishing; fix failures before handing work back.

---

## 5. README.md and docs/GUIDE.md

- When a change is **user-visible** (new env var, new endpoint, new CLI example, new Docker/Make target, data file format, or breaking behavior), **update `docs/GUIDE.md`** in the same change so users can operate Twister without reading source.
- `README.md` is a short introduction. Update it only when the quick start, supported services or limits change.
- Keep both accurate with **defaults** (`server.json`, ports, `dataPath`, file names).
- A short **pointer** to this guide appears in `docs/GUIDE.md` (Layout table).

---

## 6. Build and run (for verification)

- **Local:** `go run ./cmd/twister` from repo root.
- **Tests:** `make test`
- **Docker image:** `make build`
- **Run container (dev):** `make run` — host path = **`mapPath`** in `server.json` (optional `SERVER_JSON=…` for which file to read), SELinux **`:z`**, and `--user` — see `docs/GUIDE.md` and `Makefile` (`make stop`, `IMAGE`, `TAG`, `PORT`, `CONTAINER_NAME`).

---

## 7. When uncertain

- Prefer **clarity and AWS compatibility** over cleverness; when in doubt, follow patterns in `internal/awsserver` and an existing `internal/secretsmanager` or `internal/iam` implementation.
- If a change would require **new** SigV4 scopes or a **new** top-level route, read `internal/sigv4/verify.go` and `internal/awsserver/router.go` first.
