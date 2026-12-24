#!/bin/sh
# Served by /install.sh with the build inputs embedded. Run the dashboard command.
install_overline() {
  set -eu
  umask 077
  : "${OVERLINE_URL:?Copy the command from Infrastructure}" "${OVERLINE_CODE:?Missing install code}"
  case "$OVERLINE_URL" in
    https://*|http://localhost:*|http://127.0.0.1:*|http://\[::1\]:*) ;;
    *) echo 'Open Overline over HTTPS to install the agent.' >&2; exit 1 ;;
  esac
  [ "$(uname -s)" = Linux ] || { echo 'Run this on your Linux server.' >&2; exit 1; }
  docker info >/dev/null || { echo 'Check Docker access and try again.' >&2; exit 1; }
  if docker container inspect overline-agent >/dev/null 2>&1; then
    echo 'An overline-agent container already exists. Check docker logs overline-agent.' >&2
    exit 1
  fi

  scratch=$(mktemp -d)
  trap 'rm -rf "$scratch"' EXIT
  build="$scratch/build"
  mkdir "$build"
  disk="$HOME/.overline-disk"
  mkdir -p "$disk"
  if [ -L "$disk" ] || [ -n "$(ls -A "$disk")" ]; then
    echo "$disk must be an empty directory." >&2
    exit 1
  fi
  config="$HOME/.overline/services"
  mkdir -p "$config"
  chmod 755 "$config"
  if [ -z "${OVERLINE_CHECKS:-}" ] && [ -s "$config/checks" ]; then
    echo 'Existing private checks found. Review and move ~/.overline/services/checks before installing.' >&2
    exit 1
  fi
  if [ "${OVERLINE_DOCKER:-0}" != 1 ] && [ -f "$config/docker" ]; then
    echo 'Existing Docker snapshot found. Remove the overline-docker cron job and snapshot or enable Docker monitoring.' >&2
    exit 1
  fi
  if [ -n "${OVERLINE_CHECKS:-}" ]; then
    printf '%s' "$OVERLINE_CHECKS" | base64 -d > "$scratch/checks"
    if [ -e "$config/checks" ] && ! cmp -s "$config/checks" "$scratch/checks"; then
      echo 'Existing checks differ. Back up ~/.overline/services/checks before replacing it.' >&2
      exit 1
    fi
    install -m 644 "$scratch/checks" "$config/checks"
  fi
  if [ "${OVERLINE_DOCKER:-0}" = 1 ]; then
    command -v crontab >/dev/null || { echo 'Install and enable cron for Docker monitoring.' >&2; exit 1; }
    cat > "$HOME/.overline/snapshot" <<'SNAPSHOT'
#!/bin/sh
set -eu
cd "$HOME/.overline/services"
tmp=$(mktemp ./snapshot.XXXXXX)
trap 'rm -f "$tmp"' EXIT
docker ps -a --format '{{.Names}}\t{{.State}}\t{{.Status}}' > "$tmp"
chmod 644 "$tmp"
mv "$tmp" docker
SNAPSHOT
    sh "$HOME/.overline/snapshot"
  fi
  # BUILD_INPUTS
  echo 'Building the Overline agent…'
  image=$(docker build -q -t overline-agent:local "$build")
  token=$(printf 'Authorization: Bearer %s\n' "$OVERLINE_CODE" |
    curl -qfsS --max-time 30 -X POST -H @- "$OVERLINE_URL/v1/agent/claim") || {
      echo 'Could not claim this server. If the code expired or was used, remove the waiting server and add it again.' >&2
      exit 1
    }
  unset OVERLINE_CODE
  case "$token" in ova_*) ;; *) echo 'Invalid enrollment response.' >&2; exit 1 ;; esac
  [ "${#token}" -eq 47 ] || exit 1
  OVERLINE_TOKEN="$token" docker run -d --name overline-agent --restart unless-stopped \
    --network host --read-only --cap-drop ALL --env OVERLINE_URL --env OVERLINE_TOKEN \
    --mount "type=bind,src=$config,dst=/overline,readonly" \
    -e OVERLINE_DISK_PATH=/disk --mount "type=bind,src=$disk,dst=/disk,readonly" "$image" || {
      echo 'Install code consumed. Remove the waiting server and add it again before retrying.' >&2
      exit 1
    }
  if [ "${OVERLINE_DOCKER:-0}" = 1 ]; then
    if ! LC_ALL=C crontab -l > "$scratch/cron" 2>"$scratch/error"; then
      grep -qi 'no crontab' "$scratch/error" || { cat "$scratch/error" >&2; exit 1; }
    fi
    if ! grep -q '# overline-docker$' "$scratch/cron"; then
      echo '* * * * * sh "$HOME/.overline/snapshot" # overline-docker' >> "$scratch/cron"
      crontab "$scratch/cron"
    fi
  fi
  echo 'Agent started. Check Infrastructure for the first report or run docker logs overline-agent.'
}
install_overline
