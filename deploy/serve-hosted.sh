#!/usr/bin/env bash
set -euo pipefail

: "${VGIT_EDITOR_USER:?Set the editor username}"
: "${VGIT_EDITOR_PASSWORD_HASH:?Set the editor password hash}"
: "${VGIT_VIEWER_USER:?Set the viewer username}"
: "${VGIT_VIEWER_PASSWORD_HASH:?Set the viewer password hash}"
if [[ $VGIT_EDITOR_USER == "$VGIT_VIEWER_USER" ]]; then
    echo 'Use different usernames for the editor and viewer' >&2
    exit 1
fi

project=${VGIT_PROJECT:-/project}
if [[ -n ${RAILWAY_ENVIRONMENT_ID:-} && ${RAILWAY_VOLUME_MOUNT_PATH:-} != "$project" ]]; then
    echo "Mount a persistent volume at $project before starting vgit" >&2
    exit 1
fi
cd "$project"
if [[ ! -e .vgit ]]; then
    vgit init
fi
if [[ -n ${RAILWAY_VOLUME_MOUNT_PATH:-} ]]; then
    # Keep disposable playback data from filling the history volume.
    for dir in cache proxies; do
        cache="/tmp/vgit-runtime/$dir"
        mkdir -p "$cache"
        if [[ ! -e .vgit/$dir && ! -L .vgit/$dir ]]; then
            ln -s "$cache" ".vgit/$dir"
        fi
    done
    export VGIT_CACHE_MAX="${VGIT_CACHE_MAX:-256MB}"
fi

export VGIT_HOSTED_SYNC=true
export VGIT_REVIEW_ADDRESS="http://:${PORT:-8080}"
export VGIT_REVIEW_UPSTREAM=127.0.0.1:7878
unset VGIT_TOKEN

vgit serve -addr "$VGIT_REVIEW_UPSTREAM" &
vgit_pid=$!
caddy run --config "${VGIT_CADDY_CONFIG:-/etc/caddy/Caddyfile}" --adapter caddyfile &
caddy_pid=$!
stop() {
    kill "$caddy_pid" "$vgit_pid" 2>/dev/null || true
    wait "$caddy_pid" "$vgit_pid" 2>/dev/null || true
}
trap stop EXIT
trap 'exit 0' INT TERM
wait -n "$vgit_pid" "$caddy_pid"
exit 1
