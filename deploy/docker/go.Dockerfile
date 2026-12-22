# syntax=docker/dockerfile:1

# One file for all Go programs. The context is the root of the repository:
#   docker build -f deploy/docker/go.Dockerfile --build-arg PROGRAM=indexer .

FROM golang:1.27-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY backend ./backend
# The folder in backend/cmd the image runs.
ARG PROGRAM
# More programs to put beside it, separated by spaces.
ARG TOOLS=""
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    set -eu; \
    : "${PROGRAM:?set the build argument PROGRAM}"; \
    mkdir -p /out; \
    for program in $PROGRAM $TOOLS; do \
        go build -trimpath -ldflags="-s -w" -o "/out/$program" "./backend/cmd/$program"; \
    done; \
    ln -s "$PROGRAM" /out/service

# Alpine and not an empty image: its wget makes the health checks.
FROM alpine:3.22
# More Alpine packages, separated by spaces.
ARG SYSTEM_PACKAGES=""
RUN apk add --no-cache ca-certificates $SYSTEM_PACKAGES && adduser -D -H -u 10001 app
COPY --from=build /out/ /usr/local/bin/
USER app
# A link to the program: ENTRYPOINT cannot use build arguments.
ENTRYPOINT ["/usr/local/bin/service"]
