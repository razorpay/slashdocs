# No `# syntax=` directive: nothing here needs more than the built-in BuildKit
# syntax, and skipping it avoids an extra registry pull at build time.

# Optional registry prefix for the base images, for builds that must go through
# a private pull-through cache (for example "registry.example.com/dockerhub/").
# Empty means Docker Hub.
ARG BASE_IMAGE_PREFIX=""

# Build on the native runner arch and cross-compile to the target arch, so the
# heavy npm/vite/Go work never runs under QEMU emulation.
FROM --platform=$BUILDPLATFORM ${BASE_IMAGE_PREFIX}node:22-alpine AS frontend
WORKDIR /src/frontend
COPY frontend/package*.json ./
RUN npm ci
COPY frontend ./
# Build the static app and iframe bridge bundles for the Go server, and the
# `slashdocs local` app for the CLI.
RUN npm run build
# Export the canonical bridge source fingerprint (all bridge sources plus
# resolved production deps) for the Go stage, which has no Node runtime. This
# is the same helper `make backend` uses, so the logic lives in one place.
RUN node scripts/bridge-source-hash.mjs > /src/bridge.source.hash

FROM --platform=$BUILDPLATFORM ${BASE_IMAGE_PREFIX}golang:1.27-alpine AS builder
ARG TARGETOS
ARG TARGETARCH
ARG SLASHDOCS_VERSION="dev"
ARG SLASHDOCS_COMMIT_SHA=""
# Base64 ed25519 public keys of CLI releases, comma-separated. Without them,
# the CLIs that this image builds install no updates. See docs/releasing.md.
ARG SLASHDOCS_CLI_SIGNING_PUBLIC_KEY=""
# The release whose signed CLI binaries this image serves as a bridge to CLIs
# that do not trust the current signing key. See "Rotating the signing key" in
# docs/releasing.md.
ARG SLASHDOCS_CLI_BRIDGE_VERSION=""
WORKDIR /src
RUN apk add --no-cache git ca-certificates openssl
COPY go.mod go.sum ./
RUN go mod download
COPY . ./
COPY --from=frontend /src/api/internal/server/frontend_dist ./api/internal/server/frontend_dist
COPY --from=frontend /src/internal/render/bridge_dist ./internal/render/bridge_dist
COPY --from=frontend /src/cli/internal/cli/local_dist ./cli/internal/cli/local_dist
COPY --from=frontend /src/bridge.source.hash ./bridge.source.hash
# Release builds get the CLI signing private key as a BuildKit secret and sign
# each CLI binary. The CLI auto-updates only to binaries with a valid
# signature; the message must match signedMessage in cli/internal/cli/update.go.
# Builds without the key (CI checks, local builds) serve unsigned binaries.
# SLASHDOCS_CLI_SIGNING_PUBLIC_KEY is a comma-separated list. The build stops if
# an entry is not a public key, or if no entry matches the private key.
RUN --mount=type=secret,id=SLASHDOCS_CLI_SIGNING_PRIVATE_KEY \
    set -e; \
    key=/run/secrets/SLASHDOCS_CLI_SIGNING_PRIVATE_KEY; \
    signer=""; matched=""; \
    if [ -s "$key" ]; then signer="$(openssl pkey -in "$key" -pubout -outform DER | tail -c 32 | base64)"; fi; \
    for pub in $(echo "$SLASHDOCS_CLI_SIGNING_PUBLIC_KEY" | tr , ' '); do \
      if [ "$(printf %s "$pub" | base64 -d 2>/dev/null | wc -c)" -ne 32 ]; then \
        echo "SLASHDOCS_CLI_SIGNING_PUBLIC_KEY has an entry that is not an ed25519 public key: $pub" >&2; exit 1; \
      fi; \
      if [ "$pub" = "$signer" ]; then matched=1; fi; \
    done; \
    if [ -n "$signer" ] && [ -z "$matched" ]; then \
      echo "SLASHDOCS_CLI_SIGNING_PRIVATE_KEY does not match an entry in SLASHDOCS_CLI_SIGNING_PUBLIC_KEY" >&2; exit 1; \
    fi; \
    mkdir -p api/internal/server/download_dist; \
    for target in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do \
      os="${target%/*}"; arch="${target#*/}"; bin="api/internal/server/download_dist/slashdocs-$os-$arch"; \
      CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags="-s -w -X github.com/razorpay/slashdocs/cli/internal/cli.Version=$SLASHDOCS_VERSION -X github.com/razorpay/slashdocs/cli/internal/cli.Commit=$SLASHDOCS_COMMIT_SHA -X github.com/razorpay/slashdocs/cli/internal/cli.SigningPublicKey=$SLASHDOCS_CLI_SIGNING_PUBLIC_KEY" -o "$bin" ./cli; \
      if [ -s "$key" ]; then \
        printf 'slashdocs %s %s/%s %s' "$SLASHDOCS_VERSION" "$os" "$arch" "$(sha256sum "$bin" | cut -d' ' -f1)" > /tmp/release-message; \
        openssl pkeyutl -sign -rawin -inkey "$key" -in /tmp/release-message -out "$bin.sig"; \
      fi; \
    done; \
    if [ -n "$signer" ]; then printf %s "$signer" > api/internal/server/download_dist/signing-public-key; fi
RUN set -e; \
    if [ -n "$SLASHDOCS_CLI_BRIDGE_VERSION" ]; then \
      dir=api/internal/server/cli_bridge_dist; \
      for target in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do \
        name="slashdocs-${target%/*}-${target#*/}"; \
        for file in "$name" "$name.sig"; do \
          wget -q -O "$dir/$file" "https://github.com/razorpay/slashdocs/releases/download/$SLASHDOCS_CLI_BRIDGE_VERSION/$file"; \
        done; \
      done; \
      printf %s "$SLASHDOCS_CLI_BRIDGE_VERSION" > "$dir/version"; \
    fi
RUN BRIDGE_SOURCE_HASH="$(cat bridge.source.hash)" && test "${#BRIDGE_SOURCE_HASH}" -eq 64 && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X github.com/razorpay/slashdocs/api/internal/server.BuildVersion=$SLASHDOCS_VERSION -X github.com/razorpay/slashdocs/api/internal/server.BuildCommit=$SLASHDOCS_COMMIT_SHA -X github.com/razorpay/slashdocs/api/internal/server.BuildBridgeSourceHash=$BRIDGE_SOURCE_HASH" -o /out/slashdocs-server ./api/cmd/slashdocs-server
RUN env CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X github.com/razorpay/slashdocs/cli/internal/cli.Version=$SLASHDOCS_VERSION -X github.com/razorpay/slashdocs/cli/internal/cli.Commit=$SLASHDOCS_COMMIT_SHA -X github.com/razorpay/slashdocs/cli/internal/cli.SigningPublicKey=$SLASHDOCS_CLI_SIGNING_PUBLIC_KEY" -o /out/slashdocs ./cli
# An empty home for the runtime user, so the bundled CLI can keep its config
# when run with `docker exec`. Made here, because the final stage runs no
# commands.
RUN mkdir -p /out/home

# The signed CLI binaries of this build. release.yml attaches them to the
# GitHub release, so that a later image can serve them as a bridge.
# nosemgrep: razorpay.custom-docker-base-image-check - scratch is the empty image that Docker reserves. No registry serves it.
FROM scratch AS cli-binaries
COPY --from=builder /src/api/internal/server/download_dist/slashdocs-* /

FROM ${BASE_IMAGE_PREFIX}alpine:3.23
ARG SLASHDOCS_COMMIT_SHA=""
# CA certs are arch-independent data files; copy them from the builder rather
# than running apk under emulation in the target-arch final stage.
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
WORKDIR /app
COPY --from=builder /out/slashdocs-server /usr/local/bin/slashdocs-server
COPY --from=builder /out/slashdocs /usr/local/bin/slashdocs
COPY --from=builder --chown=65532:65532 /out/home /home/slashdocs
EXPOSE 8080
ENV SLASHDOCS_PORT=8080
ENV SLASHDOCS_COMMIT_SHA=$SLASHDOCS_COMMIT_SHA
ENV HOME=/home/slashdocs
# The server needs no root: it listens on 8080 and writes nothing to disk. The
# same UID and GID as podSecurityContext in the Helm chart.
USER 65532:65532
CMD ["slashdocs-server"]
