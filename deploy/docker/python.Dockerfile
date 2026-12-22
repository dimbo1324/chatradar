# syntax=docker/dockerfile:1

# One file for all Python services. The context is the root of the repository:
#   docker build -f deploy/docker/python.Dockerfile --build-arg SERVICE=linker .

# Both images hold the same Python in /usr/local, so the environment can be copied from one to the other.
FROM ghcr.io/astral-sh/uv:python3.13-bookworm-slim AS build
WORKDIR /app
ENV UV_COMPILE_BYTECODE=1 \
    UV_LINK_MODE=copy \
    UV_PYTHON_DOWNLOADS=never \
    UV_HTTP_TIMEOUT=300

# The package in python/src/chatradar and the extra of the same name in pyproject.toml.
ARG SERVICE
# Packages outside the lock file, separated by spaces: the CUDA libraries in compose.gpu.yaml.
ARG EXTRA_PACKAGES=""

COPY python/pyproject.toml python/uv.lock ./
RUN --mount=type=cache,target=/root/.cache/uv \
    uv sync --locked --no-dev --no-install-project --extra "${SERVICE:?set the build argument SERVICE}"
RUN --mount=type=cache,target=/root/.cache/uv \
    if [ -n "$EXTRA_PACKAGES" ]; then uv pip install $EXTRA_PACKAGES; fi

COPY python/src ./src
# --inexact keeps the packages of the step above.
RUN --mount=type=cache,target=/root/.cache/uv \
    uv sync --locked --no-dev --no-editable --inexact --extra "$SERVICE"

FROM python:3.13-slim-bookworm
# Debian packages, separated by spaces.
ARG SYSTEM_PACKAGES=""
RUN if [ -n "$SYSTEM_PACKAGES" ]; then \
        apt-get update \
        && apt-get install -y --no-install-recommends $SYSTEM_PACKAGES \
        && rm -rf /var/lib/apt/lists/*; \
    fi
# A new volume takes over the owner of the folder it is mounted on.
RUN useradd --uid 10001 --create-home app \
    && install -d -o app -g app /data /data/session /data/bot /data/models

COPY --from=build /app/.venv /app/.venv
ARG SERVICE
ENV PATH=/app/.venv/bin:$PATH \
    PYTHONUNBUFFERED=1 \
    SERVICE=$SERVICE
WORKDIR /data
USER app
# The shell is replaced by Python, which then gets the signals itself.
ENTRYPOINT ["sh", "-c", "exec python -m chatradar.$SERVICE"]
