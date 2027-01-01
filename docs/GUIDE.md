# Twister

**Twister** is a single HTTP service that aims to be a **drop-in replacement for AWS APIs** at the wire level: point the AWS SDK or CLI at Twister with `--endpoint-url` and the same `X-Amz-Target` / JSON 1.1 / SigV4 contracts (and **S3**–style **REST** for buckets). Implemented surfaces include **Secrets Manager**, **SSM Parameter Store**, path-style **S3 bucket** create/delete, **SQS** (query / JSON to `POST /`), **STS** `GetCallerIdentity`, a **Lambda**-compatible **control and invoke** API (Docker-backed; see **`docs/LAMBDA.md`**), a minimal **EC2** Query API (XML, Docker-backed `run-instances`; see § **EC2 emulation** below), and optional **S3 → SQS** event notifications. Each S3 bucket is a **folder** under a configurable root, e.g. `buckets/` inside your mounted data volume in Docker.

## Layout

Run commands from the **repository root** so relative paths resolve.

| Path | Purpose |
|------|---------|
| `AGENTS.md`, `CLAUDE.md`, `.cursor/skills/familiarize` | **AI agent onboarding** — read `.agents/familiarize/SKILL.md` first; Cursor exposes the same skill under `.cursor/skills/` |
| `.agents/AI_CODING_GUIDE.md` | **Contributor & AI assistant guide** — project purpose, patterns, tests, when to update this guide |
| `README.md` | Short introduction and quick start |
| `docs/GUIDE.md` | This guide, compiled into the binary by `readme_embed.go` |
| `docs/LAMBDA.md` | **Lambda** feature: Docker requirement, `lambdaDataPath` / **`TWISTER_LAMBDA_DATA_PATH`**, `aws lambda` CLI, SQS → Lambda (dequeue trigger) |
| `cmd/twister/` | `main` — compose config, credentials, `awsserver` routes, and listen |
| `internal/awsserver/` | **SigV4**; `PrimaryHandler` routes **S3** `GET`/`HEAD`/`PUT`/`DELETE` on `/bucket/...`, S3 Control tagging on `/v20180820/...`, **Lambda** rest-json paths, then `POST /` to JSON **1.1**, **IAM/EC2/SQS** form APIs, or **Lambda** |
| `internal/readme/` | Serves this guide (**`docs/GUIDE.md`**) at **`/readme`** (plain text) and **`/readme.html`** (HTML) |
| `internal/s3buckets/` | **S3** bucket operations as directories under **`s3DataPath`** (default **`buckets`**) |
| `internal/sqs/` | **SQS** queue files under **`sqsDataPath`** (default **`sqs`**) and optional post-dequeue hook to **`internal/lambda`** |
| `internal/lambda/` | **Lambda** rest-json and JSON 1.1 API subset (`lambda` / **`Lambda_20150331`**) — registry on disk, **Docker** `run` per invoke |
| `internal/ec2/` | **EC2** Query API subset (SigV4 scope **`ec2`**, form POST, XML) — VPC/subnet/SG/keypair state on disk; **`RunInstances`** uses **Docker** + **`ec2-ami-catalog.json`** |
| `internal/iam/` | **IAM** Query API subset (users, access keys, tags → XML); keys persist to **`credentials.csv`**, user metadata to **`iam.json`** |
| `internal/sts/` | **STS** Query API subset (`GetCallerIdentity` → XML) for CLI / Terraform provider bootstrap |
| `internal/credentials/` | CSV allowlist + **`Provider`** (`VerifyRequest` / SigV4, `AddAccessKeyAndPersist`) |
| `internal/sigv4/` | SigV4 crypto (used by `credentials`) |
| `internal/secretstore/` | In-memory **secret values**; loads **`secrets.csv`** (and optional `secrets.json`) at startup |
| `internal/secretsmanager/` | **AWS Secrets Manager** API (`GetSecretValue`, `CreateSecret`, `DescribeSecret`, `PutSecretValue`, `UpdateSecret`, `DeleteSecret`, tags and resource policy) |
| `internal/paramstore/` | In-memory **SSM parameters**; loads **`parameters.csv`** (and optional `parameters.json`) at startup |
| `internal/ssm/` | **AWS SSM** Parameter Store–style API (`GetParameter`, `PutParameter`, `DeleteParameter`, `DescribeParameters`, parameter tags) |
| `test/test-aws-cli.sh` | Smoke test (waits for a running Twister; AWS CLI **Secrets Manager** + **SSM**, using temporary data) |
| `test/test-lambda-cli.sh` | Lambda smoke: **`docker build`** ( **`test/Dockerfile.lambda-smoke`** ), `aws lambda create-function` + `invoke` + delete |
| `test/get_secret_boto3.py` | **Python + boto3** example: `get-secret-value` to stdout |
| `test/get_parameter_boto3.py` | **Python + boto3** example: SSM `get-parameter` value to stdout |
| `test/lambda_invoke_boto3.py` | **Python + boto3**: create container function, **invoke** (stdin/stdout round-trip), delete |
| `test/test-aws-python.sh` | Loads **`data/credentials.csv`**, venv, runs **`get_secret_boto3.py`** and **`get_parameter_boto3.py`** |
| `test/test-lambda-python.sh` | Same venv/credentials pattern; **`docker build`** then **`lambda_invoke_boto3.py`** |
| `test/Dockerfile.lambda-smoke` | Minimal **`cat`** image used by the Lambda smoke tests (event on **stdin** → **stdout**) |
| `server.json` | Listen address, optional **`dataPath`**, per-filename entries, and optional **`mapPath`** (host dir for `make run` → `/app` in Docker; ignored at runtime) |
| `data/` | Example data directory (default **`mapPath`** in root `server.json`); `data/server.json` is used inside the container when that mount is in use |
| `credentials.csv`, **`secrets.csv`**, `secrets.json`, **`parameters.csv`**, `parameters.json`, **`console.password`** | Data files; default next to the process unless **`dataPath`** in `server.json` moves them to one directory |
| **`buckets/`** (see **`s3DataPath`**) | On-disk **S3** layout: **`buckets/{region}/{bucketName}/`** — the signing **region** scopes each bucket directory |

**Flow:** SigV4 is verified for every protected call. Path-style **`s3`** requests (`GET /` for ListBuckets, and `GET`/`HEAD`/`PUT`/`DELETE` under `/{bucket}/...`) go to **`internal/s3buckets`** (see `PrimaryHandler`). All other **JSON 1.1** traffic uses `POST /` and `awsserver.Router`. The **signing service** in the credential scope selects the product:

- **`iam`** (used by the AWS CLI for `aws iam …`) — **form-encoded** body (`Action=…`), **not** `X-Amz-Target`. Users and access keys are supported (`CreateUser`, `ListUsers`, `GetUser`, `DeleteUser`, tags, `CreateAccessKey`, `ListAccessKeys`, `UpdateAccessKey`, `DeleteAccessKey`). New key pairs are appended to **`credentials.csv`**; user metadata lives in **`iam.json`** next to that file.
- **`secretsmanager`** — **`application/x-amz-json-1.1`**, **`X-Amz-Target`** (e.g. `secretsmanager.GetSecretValue` → `GetSecretValue`) → `internal/secretsmanager`.
- **`ssm`** — same JSON 1.1 + **`X-Amz-Target`**. The AWS CLI sends targets like **`AmazonSSM.GetParameter`** while the SigV4 scope uses **`ssm`**; Twister treats those as the same product. Handling lives in `internal/ssm`.
- **`s3`** — **REST** (not `X-Amz-Target`): e.g. **`GET /`** to list buckets, **`PUT /bucket-name`** to create, **`HEAD /bucket-name`**, **`GET /bucket-name?location`**, **`GET /bucket-name?list-type=2`** to list objects, bucket tagging, and **`DELETE /bucket-name`** to remove an empty bucket, with SigV4 scope **`s3`**, matching **`aws s3 ls` / `aws s3 mb` / `aws s3 rb`**. Terraform `aws_s3_bucket` also uses S3 Control tagging under **`/v20180820/tags/{arn}`** (scope **`s3`** or **`s3-control`**).
- **`sqs`** — SQS is **not** the same `POST` + `X-Amz-Target` path as JSON 1.1 secrets/ssm: the router branches on credential scope **`sqs`** to **`internal/sqs`** (form or JSON 1.0, depending on the client). Supported operations include **`CreateQueue`**, **`GetQueueUrl`**, **`ListQueues`**, **`GetQueueAttributes`**, **`SetQueueAttributes`**, **`DeleteQueue`**, **`ListQueueTags`**, **`TagQueue`**, **`UntagQueue`**, plus send/receive/delete/purge.
- **`sts`** — **STS** is the same **form-encoded** Query path as IAM (`Action=GetCallerIdentity`, Version **`2011-06-15`**). Twister returns account **`000000000000`** and ARN **`arn:aws:iam::000000000000:user/default`**.
- **`lambda`** — **rest-json** paths such as **`POST /2015-03-31/functions`** (current AWS CLI and Terraform) and the older **JSON 1.1** + `X-Amz-Target` prefix **`Lambda_20150331`**. SigV4 scope must be **`lambda`**. Implemented in **`internal/lambda`**. See **`docs/LAMBDA.md`**.
- **`ec2`** — **EC2** is the same **form-encoded** path as IAM/SQS (no `X-Amz-Target`): the router dispatches credential scope **`ec2`** to **`internal/ec2`**. Version **`2016-11-15`** is accepted. See § **EC2 emulation** below.

Add another JSON 1.1 product by implementing `Service` and passing it to `awsserver.NewRouter` in `main`. Add S3–style behavior in `s3buckets` and route it from `awsserver.PrimaryHandler`. IAM, EC2, SQS, and STS stay on the form/query path.

### Admin HTTP routes (not AWS)

- **`GET`** / **`HEAD`** `/health` — liveness; **`200`** with body `ok` (plain text).
- **`GET`** / **`HEAD`** `/readme` — this guide (**`docs/GUIDE.md`**) as UTF-8 plain text. **Not authenticated**.
- **`GET`** / **`HEAD`** `/readme.html` — the same guide rendered as HTML. **Not authenticated**.
- **`GET`** / **`POST`** `/refresh` — reread **`credentials.csv`**, **`secrets.csv`**, **`secrets.json`**, **`parameters.csv`**, and **`parameters.json`** from the same resolved paths as process startup (including `TWISTER_*` overrides), clear in-memory state, reload, then apply **seed defaults** for demo secret names that have no row in any region (same order as startup). Also reloads **`internal/ec2`** **`state.json`** when EC2 is enabled. Response is JSON: `ok`, `accessKeys`, `secrets`, `parameters`, and the paths used. **Not authenticated** — only use on trusted networks or protect with a reverse proxy / firewall.
- **`/console/`** — authenticated **web management console** for local development. See § **Management console** below.

## Run

```bash
go run ./cmd/twister
```

On startup, Twister reads **`server.json`** (see below). If that file is missing, the same built-in defaults apply.

### Management console

Twister serves a browser UI at **`http://127.0.0.1:8080/console/`** (same listen address as the AWS APIs). The HTML, CSS, and JavaScript are embedded in the Twister binary, so the console runs inside the Docker image with no extra web server or Node install. The console can list and change secrets, parameters, IAM users and access keys, S3 buckets, SQS queues, and Lambda functions, and can inspect EC2 inventory.

Security defaults:

- Every console page and API except the login form requires a session. The session cookie is **HttpOnly**, **SameSite=Strict**, and scoped to **`/console`**.
- Mutating requests require a CSRF token from login or **`GET /console/api/session`**.
- Login is rate-limited. Passwords must be at least **12** characters.
- Secret values, SecureString parameters, and access-key secrets are omitted from list responses. Reveal is an explicit authenticated action. A new access-key secret is shown once in a console dialog with copy and CSV download actions.
- Responses send CSP, `X-Frame-Options: DENY`, `nosniff`, and `Cache-Control: no-store`.
- If **`TWISTER_CONSOLE_PASSWORD`** (or `consolePassword` in `server.json`) is unset, Twister loads **`console.password`** from the data directory. If that file is missing, Twister generates a password, writes it to **`console.password`** (mode `0600`), and prints it **once** to stdout. Later starts, including Docker rebuilds that keep the same data volume, reuse the saved password. Prefer the environment variable over committing a password to `server.json`.
- Set **`TWISTER_CONSOLE=off`** or **`consoleDisabled`: true** to turn the console off.

The AWS data plane is unchanged: CLI and SDK calls still use SigV4. The console is a separate operator surface.

**Environment (Twister; legacy `SECRETS_LOCAL_*` still accepted):**

- **`TWISTER_CONSOLE_PASSWORD`** — management console password (at least 12 characters). Overrides `consolePassword` in `server.json` and the persisted **`console.password`** file.
- **`TWISTER_CONSOLE`** — set to **`off`** to disable the web console.
- **`TWISTER_SERVER_CONFIG`** (or `SECRETS_LOCAL_SERVER_CONFIG`) — path to `server.json`
- **`TWISTER_DATA_PATH`** (or `SECRETS_LOCAL_DATA_PATH`) — overrides `dataPath` from `server.json` (canonical directory for all data files)
- **`TWISTER_CREDENTIALS_CSV`** (or `SECRETS_LOCAL_CREDENTIALS_CSV`) — full path to the credential allowlist (overrides `dataPath` + `credentialsFile` if set)
- **`TWISTER_SECRETS_CSV`** (or `SECRETS_LOCAL_SECRETS_CSV`) — full path to the secret payloads CSV (overrides `dataPath` + `secretsCSV` if set)
- **`TWISTER_PARAMETERS_CSV`** — full path to the SSM parameters CSV (overrides `dataPath` + `parametersCSV` if set)
- **`TWISTER_PARAMETERS_JSON`** — full path to the optional SSM parameters JSON overlay (overrides `dataPath` + `parametersFile` if set)
- **`TWISTER_S3_DATA_PATH`** — absolute path to the directory that will contain **one subdirectory per S3 bucket** (overrides `dataPath` + `s3DataPath` when set). In Docker with the default layout, this is often `/app/buckets` (i.e. the host’s data dir + `buckets` when `dataPath` is `/app` and `s3DataPath` is `buckets`).
- **`TWISTER_SQS_DATA_PATH`** — absolute path to the directory for **SQS** queue files (overrides `dataPath` + `sqsDataPath` when set; default basename **`sqs`**).
- **`TWISTER_LAMBDA_DATA_PATH`** — absolute path to the **Lambda** registry and event–source mapping files (overrides `dataPath` + `lambdaDataPath` when set; default basename **`lambda`**). See **`docs/LAMBDA.md`**.
- **`TWISTER_EC2_DATA_PATH`** — absolute path to the **EC2** data directory (overrides `dataPath` + `ec2DataPath`; default basename **`ec2`**). Holds **`state.json`**.
- **`TWISTER_EC2_AMI_CATALOG`** — absolute path to the **AMI catalog** JSON (overrides `dataPath` + **`ec2AmiCatalog`**; default basename **`ec2-ami-catalog.json`**). Maps `ImageId` strings to Docker images for **`run-instances`**.
- **`TWISTER_EC2_PUBLIC_HOST`** — hostname or IP Twister reports as **`publicIpAddress`** on instances (for **`describe-instances`** / CLI `--query`). Default **`127.0.0.1`** when unset.
- **`TWISTER_EC2_DOCKER_ADD_HOST`** — value passed to **`docker run --add-host`** for **instance** containers (default **`host.docker.internal:host-gateway`** when unset; use **`none`** to omit). Lets guests resolve the host where Twister listens.
- **`TWISTER_EC2_CONTAINER_ENDPOINT_URL`** — base URL injected as **`AWS_ENDPOINT_URL`** and **`TWISTER_ENDPOINT_URL`** inside instance containers so the AWS CLI/SDK can reach Twister (**`none`** disables injection). When unset, defaults to **`http://host.docker.internal:<listenPort>`** using Twister’s configured **`listenAddress`** port.
- **`TWISTER_EC2_IMPLICIT_ACCESS_KEY_ID`** — access key Twister **always** accepts for SigV4 (default **`TWISTER_ID`**) and injects as **`AWS_ACCESS_KEY_ID`** on EC2 instance containers when not overridden in AMI / server env. Lets “instance IAM” calls reach Secrets Manager, S3, etc. without listing this key in **`credentials.csv`**; the implicit mapping **overrides** the same access key id if present in the CSV.
- **`TWISTER_EC2_IMPLICIT_SECRET_ACCESS_KEY`** — secret for the implicit access key (default **`TWISTER_SECRET`**), injected as **`AWS_SECRET_ACCESS_KEY`** under the same rules.
- **`TWISTER_PID_FILE`** (or `SECRETS_LOCAL_PID_FILE`) — full path for the PID file (overrides `dataPath` + `pidFile` if set)

**`dataPath`:** when non-empty, Twister places **`secrets.csv`**, **`parameters.csv`**, **`credentials.csv`**, **`secrets.json`**, **`parameters.json`**, **`console.password`**, and **`twister.log`** (basename only) under that directory, e.g. `dataPath: "/usr"` → `/usr/secrets.csv`, `/usr/credentials.csv`, etc. The `secretsCSV`, `parametersCSV`, `credentialsFile`, and other file keys still supply the **file name**; any directory in those strings is ignored when `dataPath` is set. When `dataPath` is empty, paths are relative to the current working directory (as before). Per-file env variables above, when set, are absolute paths and **do not** combine with `dataPath`. The **S3 bucket parent directory** is resolved the same way as other basenames: **`s3DataPath`** (default `buckets`) under `dataPath`, so with `dataPath: "/app"` you get `/app/buckets` for bucket folders. **SQS**, **Lambda**, and **EC2** on-disk data use the same pattern: **`sqsDataPath`** (default **`sqs`**), **`lambdaDataPath`** (default **`lambda`**), **`ec2DataPath`** (default **`ec2`**) as directory names under `dataPath` unless overridden by **`TWISTER_SQS_DATA_PATH`** / **`TWISTER_LAMBDA_DATA_PATH`** / **`TWISTER_EC2_DATA_PATH`**. The **AMI catalog** file defaults to **`ec2AmiCatalog`** (**`ec2-ami-catalog.json`**) under `dataPath`, overridable with **`TWISTER_EC2_AMI_CATALOG`**. **`s3MaxPutBodyBytes`** controls max accepted S3 object size for `PUT`; when omitted or non-positive, Twister uses **16777216 (16 MiB)**, and values above **2000000000** are rejected at startup.

Example `server.json`:

```json
{
  "dataPath": "",
  "mapPath": "data",
  "listenAddress": ":8080",
  "secretsCSV": "secrets.csv",
  "secretsFile": "secrets.json",
  "parametersCSV": "parameters.csv",
  "parametersFile": "parameters.json",
  "credentialsFile": "credentials.csv",
  "pidFile": "twister.log",
  "s3DataPath": "buckets",
  "s3MaxPutBodyBytes": 16777216,
  "sqsDataPath": "sqs",
  "lambdaDataPath": "lambda",
  "ec2DataPath": "ec2",
  "ec2AmiCatalog": "ec2-ami-catalog.json"
}
```

**`mapPath`:** set this to a **host** path (absolute or relative to the directory you run `make` from) for the data directory that `make run` bind-mounts to **`/app`** in the container. The Twister process does not read this field; `cmd/mappath` and the Makefile use it for Docker. If empty, `make run` will fail (run `go run ./cmd/mappath -config server.json` to see the error). The mounted directory should contain a **`server.json`** (e.g. `data/server.json`, not included in the repository; the defaults apply without it) and your CSV/JSON data files. For a local **`go run ./cmd/twister`** from the repo root, the process still loads the **`server.json`** in the current working directory (unless overridden by `TWISTER_SERVER_CONFIG`).

Example with a system data root:

```json
{
  "dataPath": "/var/lib/twister",
  "listenAddress": ":8080",
  "secretsCSV": "secrets.csv",
  "secretsFile": "secrets.json",
  "parametersCSV": "parameters.csv",
  "parametersFile": "parameters.json",
  "credentialsFile": "credentials.csv",
  "pidFile": "twister.log",
  "s3DataPath": "buckets",
  "s3MaxPutBodyBytes": 16777216,
  "sqsDataPath": "sqs",
  "lambdaDataPath": "lambda",
  "ec2DataPath": "ec2",
  "ec2AmiCatalog": "ec2-ami-catalog.json"
}
```

Listens on **`listenAddress`** (default **`:8080`**). Startup prints **`Twister pid …`** to stdout and logs **`Twister listening on …`**.

### Credentials (server)

The server does **not** read caller credentials from its own environment. It loads an allowlist from **`credentials.csv`** in the working directory (override with **`TWISTER_CREDENTIALS_CSV`** or legacy `SECRETS_LOCAL_CREDENTIALS_CSV`). If the file is **missing** or has **no data rows** (header-only is fine), the server still starts with an **empty** allowlist.

CSV format (header row optional):

```text
access_key_id,secret_access_key
AKIAEXAMPLE,secret1
another-id,secret2
```

**How this fits together on the wire**

| Side | Where credentials live | What happens |
|------|------------------------|--------------|
| **Client** (AWS CLI, boto3, SDK, etc.) | Whatever you configure for real AWS: env vars (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`), shared credentials file, `--profile`, instance role, etc. | The client signs the HTTP request with SigV4. Only the **access key id** appears in the `Authorization` header (`Credential=<ACCESS_KEY>/...`). The **secret** stays on the client and is used to compute the signature. |
| **Server** | **`credentials.csv`** only | The server reads the access key from `Credential=...`, looks up that access key in the CSV, takes the **secret access key** from the same row, and recomputes the signature. If the pair is missing or the signature does not match, the request is rejected. |

The client’s access key id and secret **must be exactly one row** in `credentials.csv`. They do **not** need to be in the server’s environment. Example: if **`credentials.csv`** has a `test,test` row and you `export AWS_ACCESS_KEY_ID=test` and `AWS_SECRET_ACCESS_KEY=test` for the CLI, that call will verify. To use another identity, add a row to `credentials.csv` and configure the client with the same id and secret.

**First access key (empty allowlist):** with **no** keys on the server, SigV4 cannot be checked (the server has no shared secret to verify the signature). Twister allows **one** unauthenticated call: **`Action=CreateAccessKey`** on the IAM form API so you can run **`aws iam create-access-key`** to create the first key; the new pair is written to **`credentials.csv`** and loaded in memory, like creating the first row in an empty `secrets.csv`. **Treat a zero-key server as an open enrollment step**—anyone who can reach the port can obtain that first key; after that, all calls (including further `create-access-key`) require a valid key in the allowlist. Use a listen address and firewall you trust, or pre-seed a row in `credentials.csv` if you need SigV4 from the first request.

**Additional access keys (with at least one key already on the server):** the CLI signs IAM calls with service **`iam`** in the credential scope. After a successful **`aws iam create-access-key`**, Twister appends the new id and secret to **`credentials.csv`** (under the same resolved path as at startup, including **`dataPath`** + basename when configured).

```bash
# After the first key exists, use client credentials that match a row in credentials.csv:
export AWS_ACCESS_KEY_ID=test
export AWS_SECRET_ACCESS_KEY=test

aws iam create-access-key \
  --endpoint-url http://localhost:8080 \
  --region us-east-1

aws sts get-caller-identity \
  --endpoint-url http://localhost:8080 \
  --region us-east-1
```

**Shortcut:** from the repo root, **`eval "$(make initial)"`** runs **`aws iam create-access-key`** against Twister (default **`http://localhost:8080`**; override **`TWISTER_ENDPOINT`**, **`PORT`**, or **`AWS_REGION`** in the Makefile / environment) and prints **`export AWS_ACCESS_KEY_ID=…`** and **`export AWS_SECRET_ACCESS_KEY=…`**, which **`eval`** applies to your current shell so the next CLI calls use the new pair. The first key needs no credentials. If Twister already has keys, the call is signed with your current AWS credentials, which must match one of them. Existing keys keep working.

**First run with no `credentials.csv`:** run the same `aws iam create-access-key` with **`--endpoint-url`**; the local CLI profile can be any long-term key pair (they are not checked until after the first key is stored). The response is XML (`text/xml`) like the [CreateAccessKey](https://docs.aws.amazon.com/IAM/latest/APIReference/API_CreateAccessKey.html) API. New keys work immediately for subsequent SigV4 calls because the in-memory allowlist is updated and the CSV on disk is replaced atomically.

### EC2 emulation (Docker-backed)

Twister implements a **small** subset of the **EC2 Query API** (form body, XML responses, SigV4 credential scope **`ec2`**). It does **not** use `X-Amz-Target`. Operations use the **`docker`** CLI (`pull`, `run`, `stop`, `rm`).

**Twister inside Docker:** the image ships the **Docker CLI** only, not a second daemon. That avoids classic **Docker-in-Docker**: **`make run`** bind-mounts the host **`DOCKER_SOCK`** when it exists as a socket (default **`/var/run/docker.sock`**; override the path or use **`make run DOCKER_SOCK=`** to skip the mount). The Makefile also adds **`--group-add`** with the socket’s gid when it can detect it (Linux/macOS **`stat`**), so the non-root **`twister`** user can talk to the daemon. Or set **`DOCKER_HOST`** explicitly, or run Twister on the host with **`go run ./cmd/twister`**.

**State** lives under **`ec2DataPath`** (default directory **`ec2`** under `dataPath`): **`state.json`** for VPCs, subnets, security groups, key pair metadata, instances.

**AMI catalog** — JSON file (default **`ec2-ami-catalog.json`** next to other data files), overridable with **`TWISTER_EC2_AMI_CATALOG`**:

```json
{
  "amis": {
    "ami-0localtest": {
      "dockerImage": "busybox:latest",
      "command": ["sleep", "3600"],
      "defaultUser": "root",
      "env": {
        "AWS_DEFAULT_REGION": "us-east-1"
      }
    }
  }
}
```

Optional per-AMI **`env`** is merged with **`ec2ContainerExtraEnv`** from `server.json` and passed as **`docker -e`**. Twister also injects **`AWS_ENDPOINT_URL`** / **`TWISTER_ENDPOINT_URL`** (unless disabled) so processes inside the instance container can call **S3**, **Secrets Manager**, etc. on the same Twister host via **`host.docker.internal`** (Linux) and the listen port.

**Images with `ENTRYPOINT`:** many tools images (notably **`amazon/aws-cli`**, whose entrypoint is **`aws`**) ignore your **`command`** unless you override the entrypoint. Set **`entrypoint`** in the catalog (e.g. **`"/bin/sh"`**) and use **`command`** like **`["-c", "sleep infinity"]`** so the instance container stays running. If you change **`dockerImage`** / **`entrypoint`** / **`command`**, **`terminate-instances`** (or **`docker rm`** the old **`twister-ec2-…`** container) and **`run-instances`** again — **`start-instances`** on an **existing** container definition cannot rewrite Docker’s entrypoint.

Unknown **`ImageId`** returns **`InvalidAMIID.NotFound`**.

**Supported actions (MVP):** `CreateKeyPair`, `ImportKeyPair`, `DescribeKeyPairs`, `DeleteKeyPair`, `CreateVpc`, `DescribeVpcs`, `DeleteVpc`, `DescribeVpcAttribute`, `ModifyVpcAttribute`, `CreateSubnet`, `DescribeSubnets`, `DeleteSubnet`, `ModifySubnetAttribute`, `CreateSecurityGroup`, `DeleteSecurityGroup`, `AuthorizeSecurityGroupIngress`, `AuthorizeSecurityGroupEgress`, `RevokeSecurityGroupIngress`, `RevokeSecurityGroupEgress`, `DescribeSecurityGroups`, `DescribeSecurityGroupRules`, `RunInstances` (single instance: **`MinCount`** = **`MaxCount`** = **1**), `DescribeInstances` (including filters **`instance-state-name`**, **`tag:Name`**, **`resource-id`**), `DescribeInstanceAttribute`, `DescribeInstanceTypes`, `DescribeInstanceCreditSpecifications`, `DescribeNetworkInterfaces`, `CreateTags`, `DeleteTags`, `DescribeTags`, `StopInstances`, `StartInstances`, `TerminateInstances`. Terraform **`aws_vpc`**, **`aws_subnet`**, **`aws_security_group`**, **`aws_key_pair`**, and **`aws_instance`** use these calls.

**Security group → ports:** for **`RunInstances`**, **TCP** rules where **`FromPort`** = **`ToPort`** > 0 become **`docker run -p <port>:<port>`** (host publishes all interfaces). Other protocols and **`-1`** are ignored for publishing.

**Addressing:** instances get a fixed private IP placeholder in XML; **`publicIpAddress`** is **`TWISTER_EC2_PUBLIC_HOST`** or **`127.0.0.1`**.

**Reaching Twister from an instance container:** by default, **`RunInstances`** / recreated containers get **`--add-host host.docker.internal:host-gateway`**, **`AWS_ENDPOINT_URL`** / **`TWISTER_ENDPOINT_URL`**, and **`AWS_ACCESS_KEY_ID`** / **`AWS_SECRET_ACCESS_KEY`** (defaults **`TWISTER_ID`** / **`TWISTER_SECRET`**, overridable with **`TWISTER_EC2_IMPLICIT_*`** env vars) so the AWS CLI/SDK can authenticate like a workload inside AWS. Override with **`TWISTER_EC2_DOCKER_ADD_HOST`** / **`TWISTER_EC2_CONTAINER_ENDPOINT_URL`** or **`ec2DockerAddHost`** / **`ec2ContainerTwisterEndpoint`** in `server.json`; set either URL or add-host to **`none`** to skip that injection. Per-AMI **`env`** and **`ec2ContainerExtraEnv`** can supply explicit **`AWS_*`** values (they win when non-empty). Extra **`docker -e`** pairs come from **`ec2ContainerExtraEnv`** in `server.json` and per-AMI **`env`** in the catalog (AMI values override keys duplicated in **`ec2ContainerExtraEnv`**).

**Deleting instances:** there is no separate delete API — use **`aws ec2 terminate-instances`** (stops/removes the Docker container; the instance remains in **`state.json`** as **`terminated`**).

**Not modeled:** ENIs, IGW, EBS, user-data, IMDS, full EC2 error catalog, multi-instance launch, real SSH into guests.

Example (after credentials match `credentials.csv`; use your VPC/subnet/SG IDs from **`create-*`** / **`describe-*`**):

```bash
export AWS_ACCESS_KEY_ID=test
export AWS_SECRET_ACCESS_KEY=test
EP=http://localhost:8080
REG=us-east-1

aws ec2 create-key-pair --endpoint-url "$EP" --region "$REG" --key-name demo-key
# ... create vpc, subnet, security group, authorize ingress ...

aws ec2 run-instances --endpoint-url "$EP" --region "$REG" \
  --image-id ami-0localtest --subnet-id subnet-... --security-group-ids sg-... --key-name demo-key

aws ec2 describe-instances --endpoint-url "$EP" --region "$REG" \
  --query 'Reservations[].Instances[].PublicIpAddress' --output text

aws ec2 terminate-instances --endpoint-url "$EP" --region "$REG" --instance-ids i-...
```

### Secret values (Secrets Manager data plane, durable)

Secret **payloads** are **not** ephemeral: on each process start, Twister reads them from disk into memory (with optional in-memory fallbacks below).

1. **`secrets.csv`** (path from **`secretsCSV`** in `server.json`, or **`TWISTER_SECRETS_CSV`**) — primary store for as many secrets as you need. `*.csv` files are ignored by git, so a fresh clone has none; mount or sync this file (or point the env var at a path you control).
2. **`secrets.json`** (optional) — if present, loaded **after** the CSV; an entry with the same **`name`** and **`region`** (default `us-east-1` if omitted) **overrides** the CSV row for that (region, name) pair.
3. **Seed defaults** — only if a well-known demo name has **no** row in **any** region, a built-in sample is added in `us-east-1` (so defining e.g. **`other-secret`** only in `us-west-1` does not also create a spurious `us-east-1` copy).

**`secrets.csv`** (header row optional; RFC 4180 quoting for values with commas):

```text
name,region,secretString,createdDate,versionId
my-app-db,us-west-2,"super-secret",2020-01-02T03:04:05Z,
```

**Columns:** `name`, `secretString` (or `secret_string`); optional `region` (empty → `us-east-1`); optional `createdDate` / `created_date` (RFC3339 or Unix); optional `versionId` / `version_id` (default derived if empty). After a Twister write, the CSV also includes optional `description`, `kmsKeyId`, `tags` (JSON object), `resourcePolicy`, and `lastChangedDate`. **GetSecretValue** only returns a secret when the request’s SigV4 signing **region** matches the row’s `region` (same name in two regions is two independent secrets). Without a header, columns are: name, secretString, optional createdDate, optional versionId, optional region.

`secrets.json` format (array of objects), optional overlay:

```json
[
  {
    "name": "my-test-secret",
    "region": "us-east-1",
    "secretString": "{\"key\":\"value\"}",
    "createdDate": "2020-01-02T03:04:05Z",
    "versionId": "optional-version-id-string"
  }
]

```

`region` in JSON is optional (default `us-east-1`).

`createdDate` in JSON may be an RFC3339 string or a JSON number (Unix seconds, including fractional).

## Test with AWS CLI (Secrets Manager)

Use a **matching** `--region` (it must match the region used when the request is signed, usually your CLI default or `AWS_REGION`).

With Twister running and your **`AWS_ACCESS_KEY_ID`** / **`AWS_SECRET_ACCESS_KEY`** exported, **`./test/test-aws-cli.sh`** waits for `:8080`, then creates, reads and deletes a temporary secret and parameter in `us-east-1`.

Manual equivalent — these exports are the **client** credentials the CLI uses to sign; they must match a row in **`credentials.csv`** on the **server** host:

```bash
# Client: picked up by AWS CLI to sign the request (must match server allowlist)
export AWS_ACCESS_KEY_ID=test
export AWS_SECRET_ACCESS_KEY=test

aws secretsmanager get-secret-value \
  --secret-id my-test-secret \
  --endpoint-url http://localhost:8080 \
  --region us-east-1
```

You can use a profile instead of env vars, as long as the profile’s key pair exists in **`credentials.csv`**:

```bash
aws secretsmanager get-secret-value \
  --secret-id my-test-secret \
  --endpoint-url http://localhost:8080 \
  --region us-east-1 \
  --profile my-local-profile
```

Successful responses use `Content-Type: application/x-amz-json-1.1` and include `Name`, `SecretString`, `CreatedDate`, `ARN`, `VersionId`, and `VersionStages`, similar to the [GetSecretValue](https://docs.aws.amazon.com/secretsmanager/latest/apireference/API_GetSecretValue.html) API.

### Create or update a secret (CLI)

`create-secret` is supported with optional **`--secret-string`**. Creating a name that already exists in that region returns **`ResourceExistsException`**. Use **`put-secret-value`** or **`update-secret`** to change a value. **SecretBinary** is not supported by Twister yet.

**DescribeSecret**, **DeleteSecret**, **TagResource**, **UntagResource**, **GetResourcePolicy**, **PutResourcePolicy**, and **DeleteResourcePolicy** are implemented so Terraform `aws_secretsmanager_secret` and `aws_secretsmanager_secret_version` can refresh, tag, and destroy secrets. Twister deletes secrets immediately, including when the client sends a recovery window.

```bash
export AWS_ACCESS_KEY_ID=test
export AWS_SECRET_ACCESS_KEY=test

aws secretsmanager create-secret \
  --name my-new-secret \
  --secret-string 'plain-or-json-string' \
  --endpoint-url http://localhost:8080 \
  --region us-east-1

aws secretsmanager put-secret-value \
  --secret-id my-new-secret \
  --secret-string 'updated-value' \
  --endpoint-url http://localhost:8080 \
  --region us-east-1
```

### Parameters (SSM Parameter Store, durable)

Parameter **values** are loaded on startup like secrets: Twister reads **`parameters.csv`** first, then optional **`parameters.json`** (which **overrides** the same `(region, name)` keys as in the secrets flow). There is **no** seed step for parameters.

**`parameters.csv`** (header optional):

```text
name,region,value,type,version,lastModified
/twister/demo,us-east-1,from-parameters-csv,String,1,2020-01-15T12:00:00Z
```

**Columns:** `name` (full parameter name, often a path such as `/app/config`); `value`; optional `region` (empty → `us-east-1`); optional `type` (`String`, `StringList`, or `SecureString`, default `String`); optional `version` (integer, default `1`); optional `lastModified` (RFC3339). After a Twister write, the CSV also includes optional `description`, `dataType`, `tier`, `allowedPattern`, `keyId`, and `tags` (JSON object). **GetParameter** only returns a value when the SigV4 signing **region** matches the row. Without a header, the default column order is: name, value, optional region, optional type, optional version, optional lastModified.

`parameters.json` (optional array of objects) may include `name`, `region`, `value`, `type`, `version`, `lastModified` (RFC3339 string or Unix seconds as a number), plus optional `description`, `dataType`, `tier`, `allowedPattern`, `keyId`, and `tags`.

**GetParameter** accepts a **Name** or an **`arn:aws:ssm:…:parameter/…`** ARN; the ARN’s region must match the request signing region. For **`SecureString`**, the request must set **`WithDecryption`** to **`true`** or Twister returns an error (same rule as AWS).

**PutParameter** writes through to **`parameters.csv`** (full file replace, like `CreateSecret`). **`Overwrite`** defaults to false: creating a name that already exists in that region returns **`ParameterAlreadyExists`**. Updates set a new **Version** and **LastModifiedDate**. Create may include **`Tags`**, **`Description`**, **`Tier`**, and **`DataType`**.

**DeleteParameter**, **DescribeParameters** (including `ParameterFilters` with `Key=Name`), **ListTagsForResource**, **AddTagsToResource**, and **RemoveTagsFromResource** (`ResourceType=Parameter`) are implemented so Terraform `aws_ssm_parameter` can refresh, tag, and destroy parameters.

### Test with AWS CLI (Parameter Store)

Use **`--region`** consistent with the parameter row (and with the path in the ARN if you pass an ARN). The CLI signs with credential scope **`ssm`**.

```bash
export AWS_ACCESS_KEY_ID=test
export AWS_SECRET_ACCESS_KEY=test

aws ssm get-parameter \
  --name /twister/demo \
  --endpoint-url http://localhost:8080 \
  --region us-east-1

aws ssm put-parameter \
  --name /my/local/param \
  --value "hello" \
  --type String \
  --endpoint-url http://localhost:8080 \
  --region us-east-1
```

To update an existing name, add **`--overwrite`**.

### Terraform

Point the HashiCorp AWS provider at Twister. The provider calls **STS** `GetCallerIdentity` during configuration, then the resource APIs below.

```hcl
provider "aws" {
  region                  = "us-east-1"
  access_key              = "AKIA..."
  secret_key              = "..."
  skip_metadata_api_check = true
  s3_use_path_style       = true

  endpoints {
    sts             = "http://localhost:8080"
    ssm             = "http://localhost:8080"
    sqs             = "http://localhost:8080"
    secretsmanager  = "http://localhost:8080"
    s3              = "http://localhost:8080"
    s3control       = "http://localhost:8080"
    iam             = "http://localhost:8080"
    lambda          = "http://localhost:8080"
    ec2             = "http://localhost:8080"
  }
}

resource "aws_ssm_parameter" "demo" {
  name  = "/tf/demo"
  type  = "String"
  value = "hello"
}

resource "aws_sqs_queue" "demo" {
  name = "tf-demo-queue"
}

resource "aws_secretsmanager_secret" "demo" {
  name                    = "tf-demo-secret"
  recovery_window_in_days = 0
}

resource "aws_secretsmanager_secret_version" "demo" {
  secret_id     = aws_secretsmanager_secret.demo.id
  secret_string = "s3cr3t"
}

resource "aws_s3_bucket" "demo" {
  bucket = "tf-demo-buck"

  tags = {
    owner = "tf"
  }
}

resource "aws_iam_user" "demo" {
  name = "tf-user"

  tags = {
    owner = "tf"
  }
}

resource "aws_iam_access_key" "demo" {
  user = aws_iam_user.demo.name
}

resource "aws_lambda_function" "demo" {
  function_name = "tf-demo-fn"
  role          = "arn:aws:iam::000000000000:role/twister"
  package_type  = "Image"
  image_uri     = "twister-echo:local"
  timeout       = 10
  memory_size   = 256

  tags = {
    owner = "tf"
  }
}

resource "aws_lambda_event_source_mapping" "demo" {
  event_source_arn = aws_sqs_queue.demo.arn
  function_name    = aws_lambda_function.demo.arn
  batch_size       = 1
}

resource "aws_vpc" "demo" {
  cidr_block = "10.1.0.0/16"

  tags = {
    Name = "tf-vpc"
  }
}

resource "aws_subnet" "demo" {
  vpc_id     = aws_vpc.demo.id
  cidr_block = "10.1.1.0/24"
}

resource "aws_security_group" "demo" {
  name        = "tf-sg"
  description = "tf"
  vpc_id      = aws_vpc.demo.id

  ingress {
    from_port   = 22
    to_port     = 22
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

resource "aws_key_pair" "demo" {
  key_name   = "tf-key"
  public_key = file("~/.ssh/id_rsa.pub")
}

resource "aws_instance" "demo" {
  ami                    = "ami-0abc123def456"
  instance_type          = "t3.micro"
  subnet_id              = aws_subnet.demo.id
  vpc_security_group_ids = [aws_security_group.demo.id]
  key_name               = aws_key_pair.demo.key_name
}
```

Set **`s3_use_path_style = true`** so the provider talks to Twister with path-style URLs (`/bucket` rather than `bucket.localhost`). Point both **`s3`** and **`s3control`** at Twister: `aws_s3_bucket` reads and updates tags through S3 Control `ListTagsForResource` / `TagResource` / `UntagResource`, then falls back to `GetBucketTagging` / `PutBucketTagging` / `DeleteBucketTagging`. Use a hostname endpoint such as **`http://localhost:8080`**, not an IP address: the S3 Control client prefixes the account ID onto the host (`000000000000.localhost`), and Twister must accept that connection.

`aws_ssm_parameter`, `aws_sqs_queue`, `aws_secretsmanager_secret`, `aws_secretsmanager_secret_version`, `aws_s3_bucket`, `aws_iam_user`, `aws_iam_access_key`, `aws_lambda_function`, `aws_lambda_event_source_mapping`, `aws_vpc`, `aws_subnet`, `aws_security_group`, `aws_key_pair`, and `aws_instance` create, refresh, update, and destroy against Twister. Lambda Terraform uses the rest-json API (`/2015-03-31/functions`, tags, configuration, and code). Twister Lambda v1 is container-image only, so set `package_type = "Image"` and `image_uri`. `aws_instance` still launches the Docker container mapped by the AMI catalog, so Docker must be available and `ami` must be a catalog `ImageId`. `aws_key_pair` imports `public_key` with `ImportKeyPair`. The AWS provider still waits through its SQS create/delete confirmation polls, so queue apply and destroy take longer than the SSM parameter even though Twister is immediately consistent.

### S3 (buckets on disk)

Twister implements **path-style** bucket **create** and **delete** so the **AWS CLI** works with the same endpoint:

```bash
export AWS_ACCESS_KEY_ID=test
export AWS_SECRET_ACCESS_KEY=test

# Creates: <s3 root>/<region>/my-demo-buck/   (SigV4 region, e.g. us-east-1; s3 root defaults to ./buckets)
aws s3 mb s3://my-demo-buck \
  --endpoint-url http://127.0.0.1:8080 \
  --region us-east-1

aws s3 rb s3://my-demo-buck \
  --endpoint-url http://127.0.0.1:8080 \
  --region us-east-1

# Lists buckets in the request region (`GET /`, ListBuckets)
aws s3 ls \
  --endpoint-url http://127.0.0.1:8080 \
  --region us-east-1
```

`rb` only succeeds if the bucket directory is **empty** (real S3 behavior). Bucket names must follow the **3–63** character **DNS–style** rules (lowercase letters, numbers, dot, hyphen). `aws s3 ls` with no path lists buckets stored under **`s3DataPath/{region}/`** for the signing region.

**Objects** (path-style, same region scoping as buckets):

```bash
aws s3 cp ./go.mod s3://first-bucket/go.mod --endpoint-url http://127.0.0.1:8080 --region us-east-1
aws s3 cp s3://first-bucket/go.mod - --endpoint-url http://127.0.0.1:8080 --region us-east-1
aws s3 ls s3://first-bucket --endpoint-url http://127.0.0.1:8080 --region us-east-1
aws s3 ls s3://first-bucket --recursive --endpoint-url http://127.0.0.1:8080 --region us-east-1
```

Object keys may use `/` (stored as subfolders under `buckets/<region>/<bucket>/`). **`s3MaxPutBodyBytes`** in `server.json` limits the size of each object (default **16 MiB**).

In **Docker**, mount your data directory to **`/app`**: the default bucket root is **`/app/buckets`** (or override with **`TWISTER_S3_DATA_PATH`**).

### Lambda (Docker, `aws lambda`, SQS trigger)

Twister can **create**, **invoke**, and **list** function definitions that point at **container images**; each invoke runs `docker run` with the event JSON on **stdin** and reads the result from **stdout** (not full AWS parity — see the doc).

- **Full instructions:** **`docs/LAMBDA.md`** (docker CLI, `TWISTER_LAMBDA_DATA_PATH`, `create-function` / `invoke`, **event source mapping** for SQS, and the v1 “invoke after dequeue” behavior for **S3 → SQS → Lambda** style flows).
- **Credential scope** for the CLI: **`lambda`**. Current AWS CLI uses rest-json URLs under `/2015-03-31/`. JSON 1.1 clients can still send **`X-Amz-Target`** with the **`Lambda_20150331.*`** prefix.

## Docker (Makefile)

- **`make build`** — build the `twister` image.
- **`make run`** — start a **detached** container; the host path comes from the **`mapPath`** value in `server.json` (override which file to read with **`SERVER_JSON=path`**, e.g. `make run SERVER_JSON=server.json`). That path is mounted at **`/app`**; `TWISTER_DATA_PATH` in the image is `/app`. Use an absolute `mapPath` or a value relative to your shell’s current directory when you invoke `make` (e.g. **`data`** for `./data` when building from the repo root). Put **`server.json`**, `credentials.csv`, and other data files in that directory as needed (copy the root **`server.json`** as a starting point; without one, the same defaults apply). For **EC2** / **Lambda**, **`make run`** **auto-mounts** the host Docker socket when **`DOCKER_SOCK`** (default **`/var/run/docker.sock`**) exists; use **`make run DOCKER_SOCK=`** to skip (see § **EC2 emulation**). After start, open **`http://127.0.0.1:8080/console/`**. If **`TWISTER_CONSOLE_PASSWORD`** is set in the host environment, `make run` passes it into the container; otherwise Twister reuses **`console.password`** on the mounted data volume, or generates and saves one on first start. `make run` prints the startup line from container logs.
- **Docker without Make, keeping data in a Docker volume:** `docker build -t twister .` then `docker run --rm -p 8080:8080 -v twister-data:/app twister`.
- **Docker without Make, using a folder on your computer:** `docker build -t twister .` then `docker run --rm -p 8080:8080 -v "$PWD/data:/app" --user "$(id -u):$(id -g)" -e TWISTER_CONSOLE_PASSWORD='choose-a-long-password' twister`. Read a generated password with `docker logs <container>`.
- **`make stop`** — stop running container(s) from this image.
- **`make initial`** — call **`aws iam create-access-key`** on Twister and print **`export`** lines for the new key; existing keys are kept; use **`eval "$(make initial)"`** to set **`AWS_ACCESS_KEY_ID`** and **`AWS_SECRET_ACCESS_KEY`** in your shell (requires AWS CLI and a running Twister; see IAM section above for empty-allowlist behavior).
- On SELinux (e.g. Fedora), the run recipe adds the volume **`:z`** flag so the mount is readable. Process `--user` matches your host `uid:gid` for file permissions; see the Makefile for details.

## Tests

```bash
make test
```

Same as **`go test ./...`**.

**Lambda (Docker) smoke tests** (with Twister already listening on **`:8080`**, and **`data/credentials.csv`** available for the Python wrapper):

- **`test/test-lambda-cli.sh`** — uses the **AWS CLI** (`aws lambda`); needs **Docker** to build **`twister-lambda-smoke:local`**. If **`AWS_ACCESS_KEY_ID`** is unset, the script can load the first data row from **`data/credentials.csv`** (same idea as **`test/test-lambda-python.sh`**).
- **`test/test-lambda-python.sh`** — creates/activates **`.venv`**, **`pip install -r test/requirements.txt`**, builds the smoke image, then runs **`test/lambda_invoke_boto3.py`**.

## Notes

- **Secrets Manager:** **`secretsmanager.GetSecretValue`**, **`CreateSecret`**, **`DescribeSecret`**, **`PutSecretValue`**, **`UpdateSecret`**, **`DeleteSecret`**, tag APIs, and resource-policy APIs are implemented. Other `X-Amz-Target` values for that service return error-shaped JSON. Unregistered **service** names in `X-Amz-Target` are rejected.
- **Parameter Store (SSM):** **`ssm.GetParameter`**, **`ssm.PutParameter`**, **`ssm.DeleteParameter`**, **`ssm.DescribeParameters`**, and parameter tag APIs are implemented for `String` / `StringList` / `SecureString` (with the `WithDecryption` rule above). Other SSM operations are not implemented yet.
- **S3:** path-style **`PUT/GET/HEAD/DELETE`**: **ListBuckets** on `GET /`; **CreateBucket** / **HeadBucket** / **GetBucketLocation** / **GetBucketAcl** / bucket tagging / **ListObjects** / **ListObjectsV2** / **DeleteBucket** on `/{bucket}`; **PutObject** / **GetObject** / **DeleteObject** on `/{bucket}/{key}` (arbitrary `key` depth under **`s3DataPath`/`{region}`/`{bucket}`**). `aws s3 ls` lists buckets in the signing region; `aws s3 ls s3://bucket` uses ListObjectsV2 with delimiter `/`. Terraform **`aws_s3_bucket`** uses those calls plus S3 Control tagging. Optional bucket configs Terraform reads (policy, CORS, website, lifecycle, …) return AWS “not configured” errors.
- **SQS:** per-region queue JSON files; clients use credential scope **`sqs`**. S3 can enqueue **S3 event** payloads to a queue; see the repo’s SQS implementation for supported operations. Optional **SQS → Lambda** mapping: **`docs/LAMBDA.md`**. Terraform **`aws_sqs_queue`** uses **`CreateQueue`**, **`GetQueueAttributes`**, **`SetQueueAttributes`**, tags, and **`DeleteQueue`**. JSON error responses include the `x-amzn-query-error` header so the AWS SDK reports Query-compatible codes such as `AWS.SimpleQueueService.NonExistentQueue`.
- **STS:** **`GetCallerIdentity`** on the Query API (form body). The credential scope must be **`sts`**.
- **Lambda:** subset of the Lambda rest-json and **`Lambda_20150331`** control/invoke API; **Docker** required on the host for invoke. Terraform **`aws_lambda_function`** and **`aws_lambda_event_source_mapping`** use Create/Get/Update/Delete, tags, versions, and concurrency. See **`docs/LAMBDA.md`** and **`internal/lambda`**.
- **IAM:** Query API users and access keys (`CreateUser`, `ListUsers`, `GetUser`, `UpdateUser`, `DeleteUser`, `ListUserTags`, `TagUser`, `UntagUser`, `CreateAccessKey`, `ListAccessKeys`, `UpdateAccessKey`, `DeleteAccessKey`). `ListUsers` accepts `PathPrefix`, `Marker`, and `MaxItems`. Inactive keys stay in **`credentials.csv`** but are rejected by SigV4. The credential scope must be **`iam`**, not `secretsmanager` or `ssm`. Terraform **`aws_iam_user`** and **`aws_iam_access_key`** use these calls.
- **EC2:** Query API VPC, subnet, security group, key pair, and instance lifecycle used by Terraform **`aws_vpc`**, **`aws_subnet`**, **`aws_security_group`**, **`aws_key_pair`**, and **`aws_instance`**. `RunInstances` still requires Docker and a catalog AMI. See § **EC2 emulation**.
- SigV4 checks use the per-service name in the credential scope (e.g. **`secretsmanager`**, **`ssm`**, **`iam`**, **`lambda`**, **`sts`**, plus **`s3`**, **`sqs`** for the respective wire paths), optional **±15 minute** clock skew on `X-Amz-Date`, and support for **`UNSIGNED-PAYLOAD`**, **empty** `X-Amz-Content-Sha256` (hashed body), or a **hex** content SHA256, matching common AWS CLI / SDK behavior. For **JSON 1.1** services, the scope’s service name must **match** the normalized `X-Amz-Target` prefix.

### Troubleshooting: `UnrecognizedClientException` / “security token … is invalid”

That message comes from **real AWS**, not from Twister. The CLI is talking to the cloud because **`--endpoint-url` is missing** or the shell is not using the keys in **`credentials.csv`**.

1. **Always** point the CLI at Twister, e.g. `--endpoint-url http://127.0.0.1:8080` (same port as in `server.json` / `listenAddress`).
2. **Export** client keys that match a row in **`credentials.csv`** (e.g. `test` / `test`), or use a profile that has those keys.
3. If you use **temporary** AWS credentials elsewhere, `AWS_SESSION_TOKEN` may still be set. For local Twister with long-term test keys, run **`unset AWS_SESSION_TOKEN`** (and `AWS_SECURITY_TOKEN` if set) so the request is only signed with access key + secret, matching your CSV.
