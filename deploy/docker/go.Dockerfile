# syntax=docker/dockerfile:1.7
#
# Every Go program of HomeDeck Server that runs as a service; which one is chosen with
# `--build-arg SERVICE=<folder of backend/cmd>`. The build context is the repository root:
#   docker build -f deploy/docker/go.Dockerfile --build-arg SERVICE=indexer .
#
# The final stage is the one of rust.Dockerfile (user, port, curl for the health check), so a ported
# service takes the place of its Rust image in compose.yaml without another change there.

# The version is the `toolchain` line of go.mod.
ARG GO_VERSION=1.27.5

FROM golang:${GO_VERSION}-trixie AS builder
ARG SERVICE
# Never download another toolchain behind the pinned one.
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /src
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    test -n "${SERVICE}" || { echo "SERVICE is required" >&2; exit 1; }; \
    go build -trimpath -ldflags "-s -w" -o /out/service "./backend/cmd/${SERVICE}"

FROM debian:bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl tzdata \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --system --uid 10001 --home /nonexistent --shell /usr/sbin/nologin homedeck
COPY --from=builder /out/service /usr/local/bin/service
USER homedeck
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/service"]
