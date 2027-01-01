# Twister

Twister runs a small set of AWS services on your own computer. Point the AWS CLI, an SDK or Terraform at it instead of AWS, and your code can read secrets, store files and send messages without an AWS account.

It is a single Go program with no third-party Go packages. Data is kept in ordinary files, and there is a web console at `/console/`.

**Twister is for local development and testing only. It is not affiliated with, endorsed by or supported by Amazon Web Services.**

## What it covers

Each service supports part of the AWS API, not all of it. The [guide](docs/GUIDE.md) lists the details.

| Service | What works |
|---------|------------|
| [Secrets Manager](docs/GUIDE.md#secret-values-secrets-manager-data-plane-durable) | Create, read, update, delete and tag secrets; resource policies |
| [SSM Parameter Store](docs/GUIDE.md#parameters-ssm-parameter-store-durable) | Create, read, update, delete and tag parameters |
| [S3](docs/GUIDE.md#s3-buckets-on-disk) | Buckets, objects, listing and bucket tags; optional events to SQS |
| [SQS](docs/GUIDE.md#notes) | Create and manage queues; send, receive, delete and purge messages |
| [IAM](docs/GUIDE.md#credentials-server) | Users, access keys and user tags |
| [STS](docs/GUIDE.md#notes) | `GetCallerIdentity` |
| [Lambda](docs/LAMBDA.md) | Functions packaged as container images, and SQS triggers. Needs Docker |
| [EC2](docs/GUIDE.md#ec2-emulation-docker-backed) | VPCs, subnets, security groups and key pairs; instances run as Docker containers |

Requests are checked with AWS Signature Version 4, as on AWS.

## Quick start

You need Go 1.22 or later and the AWS CLI v2.

```bash
git clone https://github.com/wewantthefunk/twister-aws.git
cd twister-aws
printf 'access_key_id,secret_access_key\ntest,test\n' > credentials.csv
go run ./cmd/twister
```

The third line creates a key for your local Twister, which only accepts keys listed in `credentials.csv`. The first time it starts, Twister prints a password for the console at <http://127.0.0.1:8080/console/>.

In a second terminal:

```bash
export AWS_ACCESS_KEY_ID=test
export AWS_SECRET_ACCESS_KEY=test
export AWS_REGION=us-east-1
export AWS_ENDPOINT_URL=http://localhost:8080
unset AWS_SESSION_TOKEN AWS_PROFILE

aws secretsmanager create-secret --name my-app-db --secret-string 'local-password'
aws secretsmanager get-secret-value --secret-id my-app-db --query SecretString --output text
```

The last command prints `local-password`.

`AWS_ENDPOINT_URL` sends every command in that terminal to Twister. Without it, they go to the real AWS. Older versions of the CLI ignore it, so add `--endpoint-url http://localhost:8080` to each command instead.

To use Docker, see [Docker](docs/GUIDE.md#docker-makefile) in the guide.

## Example: a queue

In the same terminal as above:

```bash
QUEUE=$(aws sqs create-queue --queue-name jobs --query QueueUrl --output text)
aws sqs send-message --queue-url "$QUEUE" --message-body 'hello'
aws sqs receive-message --queue-url "$QUEUE" --query 'Messages[0].Body' --output text
```

The last command prints `hello`.

The guide also has a [Terraform example](docs/GUIDE.md#terraform) covering most of these services.

## Tests

```bash
go vet ./...
go test ./...
```

GitHub Actions runs both on every pull request. The scripts in `test/` check a running Twister with the AWS CLI and Python; the [guide](docs/GUIDE.md#tests) explains what they need.

## Limits

- **Don't expose it to a network you don't trust.** By default it listens on every network interface. While there are no access keys, anyone who can reach it can create the first one. `/refresh` and `/readme` need no sign-in.
- Secrets and access keys are stored in plain text files.
- Unsupported operations return an error.
- Lambda runs container images only. Images must read the event from standard input and write the result to standard output, so the official AWS Lambda images don't work as they are.
- EC2 has no EBS volumes, instance metadata, user data or SSH access. It starts one instance at a time.
- Secrets hold text only, not binary values.
- Secrets are deleted immediately, even if you ask for a recovery period.

## More

- [Guide](docs/GUIDE.md): configuration, every service, Terraform, Docker and troubleshooting. A running Twister also serves it at `/readme` and `/readme.html`.
- [Lambda](docs/LAMBDA.md): packaging and running functions
- [Guide for contributors and AI assistants](.agents/AI_CODING_GUIDE.md)

## License

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE) for the full text.
