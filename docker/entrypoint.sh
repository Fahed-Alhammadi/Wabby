#!/bin/sh
# Starts Wabby as PUID:PGID (default 1000:1000), so the files it writes belong to that user on the
# host, never to root.
#
# Started as root (the default): create Wabby's own folders, give them to PUID:PGID, then drop to
# that user with setpriv. This needs the CHOWN, SETUID and SETGID capabilities for this step only;
# Wabby itself runs without any. Started as another user (compose `user:`): run directly and
# change nothing. Folders mounted under /mounts are the user's own and are never touched.
#
# The commands in /usr/local/bin (wabby, wabby-engine, wabby-console, wabby-cli) are small wrappers
# that come through here too, so `docker exec wabby wabby-console reset-password admin` and the
# health check also run as PUID:PGID and can reach Wabby's files.
set -eu

# The first administrator's credentials are for the start of the container only. A health check or
# a command run with `docker exec` gets the container's environment too: take them out, so they
# are not readable in the environment of a process running as PUID. The engine never gets them.
# (`wabby` itself moves them out of its own environment and gives them to the console on a pipe.)
if [ "$$" != "1" ]; then
    unset WABBY_ADMIN_USERNAME WABBY_ADMIN_PASSWORD
fi
# WABBY_ADMIN_USERNAME_FILE and WABBY_ADMIN_PASSWORD_FILE (Docker and Compose secrets): read the file
# here, while still root, so a secret only root can read still works after the switch to PUID.
# Only at the start of the container; a health check or `docker exec` never needs the credentials.
if [ "$$" = "1" ]; then
    cr=$(printf '\r')
    for name in WABBY_ADMIN_USERNAME WABBY_ADMIN_PASSWORD; do
        eval "file=\${${name}_FILE:-}"
        [ -n "$file" ] || continue
        eval "value=\${${name}:-}"
        if [ -n "$value" ]; then
            echo "wabby: set either $name or ${name}_FILE, not both" >&2
            exit 64
        fi
        if ! value=$(cat -- "$file" 2>/dev/null); then
            # Root has no capabilities left to read another user's private file: try as PUID:PGID.
            if [ "$(id -u)" != "0" ] ||
                ! value=$(setpriv --reuid="${PUID:-1000}" --regid="${PGID:-1000}" --clear-groups cat -- "$file" 2>/dev/null); then
                echo "wabby: ${name}_FILE: cannot read $file (it must be readable by root or by PUID:PGID)" >&2
                exit 1
            fi
        fi
        value=${value%"$cr"}
        if [ -z "$value" ]; then
            echo "wabby: ${name}_FILE: $file is empty" >&2
            exit 64
        fi
        export "$name=$value"
    done
    unset cr file value name
fi
unset WABBY_ADMIN_USERNAME_FILE WABBY_ADMIN_PASSWORD_FILE
case "${1:-}" in
    wabby-engine | */wabby-engine) unset WABBY_ADMIN_USERNAME WABBY_ADMIN_PASSWORD ;;
esac

if [ "$(id -u)" != "0" ]; then
    exec "$@"
fi

PUID="${PUID:-1000}"
PGID="${PGID:-1000}"
case "$PUID" in '' | *[!0-9]*) echo "wabby: PUID must be a number (got '$PUID')" >&2; exit 64 ;; esac
case "$PGID" in '' | *[!0-9]*) echo "wabby: PGID must be a number (got '$PGID')" >&2; exit 64 ;; esac

if [ "$PUID" = "0" ]; then
    echo "wabby: warning: PUID=0 runs Wabby as root; files it writes will belong to root" >&2
    exec "$@"
fi

# Effective capabilities of this shell: CHOWN is bit 0, SETGID bit 6, SETUID bit 7.
caps=$(sed -n 's/^CapEff:[[:space:]]*//p' "/proc/$$/status")
if [ $((0x${caps:-0} & 0xC1)) -ne $((0xC1)) ]; then
    echo "wabby: cannot switch to PUID=$PUID PGID=$PGID: the container lacks the CHOWN, SETUID or SETGID" \
        "capability. Add 'cap_add: [CHOWN, SETUID, SETGID]' next to 'cap_drop: [ALL]'," \
        "or start the container as that user with 'user: \"$PUID:$PGID\"'." >&2
    exit 1
fi

# WABBY_OWN_DIRS is set in the image: the folders Wabby writes to. They are prepared when
# the container starts, not for a health check or a command run with `docker exec`.
[ "$$" = "1" ] || WABBY_OWN_DIRS=""
for dir in ${WABBY_OWN_DIRS:-}; do
    mkdir -p "$dir"
    chown "$PUID:$PGID" "$dir"
    # Re-own entries with another owner (left by a different PUID). Folders already owned by
    # PUID:PGID were written by Wabby itself and are skipped, which keeps later starts fast.
    # -h changes a symlink, never its target.
    if ! find "$dir" -xdev -mindepth 1 \( -type d -user "$PUID" -group "$PGID" -prune \) \
        -o \( ! -user "$PUID" -o ! -group "$PGID" \) -exec chown -h "$PUID:$PGID" {} + 2>/dev/null; then
        echo "wabby: warning: could not give everything in $dir to $PUID:$PGID; check its permissions" >&2
    fi
done

# Keep supplementary groups added with compose `group_add` (for example a shared web group).
groups=$(id -G | tr ' ' '\n' | grep -vx -e 0 -e "$PGID" | paste -sd, -) || true
if [ -n "$groups" ]; then
    exec setpriv --reuid="$PUID" --regid="$PGID" --groups="$groups" --inh-caps=-all -- "$@"
fi
exec setpriv --reuid="$PUID" --regid="$PGID" --clear-groups --inh-caps=-all -- "$@"
