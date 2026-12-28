#!/bin/sh
# Run Kino with two private, read-only bindfs views on a mixed-owner media host.
set -eu
umask 077
: "${MOVIES_ROOT:?Set MOVIES_ROOT to the absolute movies directory}"
: "${SERIES_ROOT:?Set SERIES_ROOT to the absolute series directory}"
: "${KINO_SESSION_SECRET:?Set a persistent Kino signing secret}"
export KINO_SESSION_SECRET
for tool in bindfs docker mountpoint; do command -v "$tool" >/dev/null; done
for root in "$MOVIES_ROOT" "$SERIES_ROOT"; do
    case "$root" in /*) ;; *) echo 'Absolute media roots required' >&2; exit 1;; esac
    [ -d "$root" ] && [ "$(realpath "$root")" != / ] || exit 1
done
views=$(mktemp -d /tmp/kino-views.XXXXXXXX)
cleanup() {
    for dir in "$views/movies" "$views/series"; do
        if mountpoint -q "$dir"; then umount "$dir" || continue; fi
        rmdir "$dir"
    done
    rmdir "$views"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
mkdir "$views/movies" "$views/series"
view() {
    bindfs -o ro,nosuid,nodev,noexec,default_permissions --force-user=10001 --force-group=10001 \
        --perms='0000,u+rD' --xattr-none --chmod-deny --chown-deny --chgrp-deny "$1" "$2"
    mountpoint -q "$2"
}
view "$MOVIES_ROOT" "$views/movies"
view "$SERIES_ROOT" "$views/series"
if [ "${KINO_EPHEMERAL:-0}" = 1 ]; then
    set -- --tmpfs /data:uid=10001,gid=10001,mode=0700 --log-driver none
else
    set -- --mount "type=volume,src=${KINO_VOLUME:-kino-readonly-data},dst=/data"
fi
docker run --rm --name "${KINO_NAME:-kino-readonly}" --user 10001:10001 \
    --read-only --cap-drop ALL --security-opt no-new-privileges \
    -e KINO_SESSION_SECRET -p "127.0.0.1:${KINO_PORT:-18090}:8090" \
    "$@" \
    --mount "type=bind,src=$views/movies,dst=/media/movies,readonly" \
    --mount "type=bind,src=$views/series,dst=/media/series,readonly" \
    "${KINO_IMAGE:-kino:local}"
