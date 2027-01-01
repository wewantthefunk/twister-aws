# Twister — Docker + tests (see .agents/AI_CODING_GUIDE.md for project patterns and AI assistant instructions)
#   make build   — build the image
#   make run     — run detached; host path from `mapPath` → /app. If `DOCKER_SOCK` is a socket (default
#     /var/run/docker.sock when unset), it is bind-mounted so EC2/Lambda can use the host Docker engine.
#     Disable: `make run DOCKER_SOCK=`
#     Console: http://127.0.0.1:$(PORT)/console/  (password from TWISTER_CONSOLE_PASSWORD, or persisted in the data volume)
#   make stop    — stop any **running** container created from this image (IMAGE:TAG)
#   make test    — run Go unit tests (go test ./...)
#
# `mapPath` in server.json (override file with SERVER_JSON=…): host directory bind-mounted to /app.
# Example: "mapPath": "data" relative to the directory you run `make` from, or an absolute path.
#
# Note: `id` and volume `:z` are expanded in the shell when the recipe runs (not at Makefile parse time),
# so the container always gets a real --user uid:gid. On SELinux, :z is required to read the bind mount.

IMAGE ?= twister
TAG   ?= latest
PORT  ?= 8080
# Human-readable `docker ps` name for `make run` (`make stop` uses the image, not the name)
CONTAINER_NAME ?= twister
# Host Docker socket for EC2/Lambda inside the container. Default path is used only when it exists as a
# socket (see `run` recipe). Set empty to skip: `make run DOCKER_SOCK=`
DOCKER_SOCK ?= /var/run/docker.sock
# Config file to read for mapPath (same keys as twister; env TWISTER_SERVER_CONFIG in-container is separate)
SERVER_JSON ?= server.json
# Twister IAM endpoint for `make initial` (override if not localhost:$(PORT))
TWISTER_ENDPOINT ?= http://localhost:$(PORT)

SHELL := /bin/bash

.PHONY: build run stop test initial
build:
	docker build -t $(IMAGE):$(TAG) .

test:
	go test ./...

# go run ./cmd/mappath prints absolute path from `mapPath` in SERVER_JSON. :z = SELinux relabel.
run:
	@P=$$(go run ./cmd/mappath -config "$(SERVER_JSON)"); \
	EXTRA=; GADD=; \
	if [ -n "$(DOCKER_SOCK)" ] && [ -S "$(DOCKER_SOCK)" ]; then \
	  EXTRA="-v $(DOCKER_SOCK):$(DOCKER_SOCK)"; \
	  if stat -c '%g' "$(DOCKER_SOCK)" >/dev/null 2>&1; then \
	    GADD="--group-add $$(stat -c '%g' "$(DOCKER_SOCK)")"; \
	  elif stat -f '%g' "$(DOCKER_SOCK)" >/dev/null 2>&1; then \
	    GADD="--group-add $$(stat -f '%g' "$(DOCKER_SOCK)")"; \
	  fi; \
	fi; \
	ENVARGS=; \
	if [ -n "$${TWISTER_CONSOLE_PASSWORD:-}" ]; then ENVARGS="$$ENVARGS -e TWISTER_CONSOLE_PASSWORD"; fi; \
	if [ -n "$${TWISTER_CONSOLE:-}" ]; then ENVARGS="$$ENVARGS -e TWISTER_CONSOLE"; fi; \
	docker run -d --rm --name $(CONTAINER_NAME) -p $(PORT):8080 -v "$$P:/app:z" $$EXTRA $$GADD $$ENVARGS --user "$$(id -u):$$(id -g)" $(IMAGE):$(TAG); \
	echo "Twister console: http://127.0.0.1:$(PORT)/console/"; \
	if [ -z "$${TWISTER_CONSOLE_PASSWORD:-}" ] && [ "$${TWISTER_CONSOLE:-}" != "off" ]; then \
	  i=0; \
	  while [ $$i -lt 20 ]; do \
	    line=$$(docker logs $(CONTAINER_NAME) 2>&1 | grep 'Twister console:' | tail -n 1); \
	    if [ -n "$$line" ]; then echo "$$line"; break; fi; \
	    i=$$((i+1)); sleep 0.25; \
	  done; \
	fi

# Stop by image so it works for `--name` (twister) and auto names (e.g. jolly_hellman)
stop:
	@ids=$$(docker ps -q --filter ancestor=$(IMAGE):$(TAG)); \
	if [ -n "$$ids" ]; then docker stop $$ids; fi

# Create an access key on Twister and print exports. Load into your shell with:
#   eval "$(make initial)"
# The first key needs no credentials. If Twister already has keys, the call is signed with your
# current AWS credentials, which must match one of them. Existing keys are never removed.
# Note: exports inside `make` do not affect your parent shell; this target prints
# export commands so `eval "$(make initial)"` applies them to your current terminal.
initial:
	@state=$$(curl -fsS -X POST "$(TWISTER_ENDPOINT)/refresh") || { echo "No response from Twister at $(TWISTER_ENDPOINT). Is it running?" >&2; exit 1; }; \
	if [[ "$$state" =~ \"accessKeys\":[[:space:]]*0[,}[:space:]] ]]; then \
	  unset AWS_PROFILE AWS_SESSION_TOKEN; \
	  export AWS_ACCESS_KEY_ID=bootstrap-temp AWS_SECRET_ACCESS_KEY=bootstrap-temp; \
	fi; \
	out=$$(aws iam create-access-key \
		--endpoint-url "$(TWISTER_ENDPOINT)" \
		--region "$${AWS_REGION:-us-east-1}" \
		--query 'AccessKey.[AccessKeyId,SecretAccessKey]' \
		--output text) || { \
	  echo "Could not create a key. If Twister already has keys, set AWS_ACCESS_KEY_ID and" >&2; \
	  echo "AWS_SECRET_ACCESS_KEY to a row in its credentials.csv, then try again." >&2; \
	  exit 1; }; \
	IFS=$$'\t' read -r ak sk <<< "$$out"; \
	printf 'export AWS_ACCESS_KEY_ID=%s\n' "$$ak"; \
	printf 'export AWS_SECRET_ACCESS_KEY=%s\n' "$$sk"
