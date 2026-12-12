#!/usr/bin/env bash
# Portable Docker Compose / Podman Compose wrapper (Linux, macOS, Windows Git Bash).
set -euo pipefail

ver="$(docker --version 2>&1 || true)"
if [[ "${ver,,}" == *podman* ]]; then
  if command -v podman-compose >/dev/null 2>&1; then
    exec podman-compose "$@"
  fi
  sock="/run/user/$(id -u)/podman/podman.sock"
  if [[ -z "${DOCKER_HOST:-}" && -S "${sock}" ]]; then
    export DOCKER_HOST="unix://${sock}"
  fi
fi

exec docker compose "$@"
