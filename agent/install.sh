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

  build=$(mktemp -d)
  trap 'rm -rf "$build"' EXIT
  disk="$HOME/.overline-disk"
  mkdir -p "$disk"
  if [ -L "$disk" ] || [ -n "$(ls -A "$disk")" ]; then
    echo "$disk must be an empty directory." >&2
    exit 1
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
    -e OVERLINE_DISK_PATH=/disk --mount "type=bind,src=$disk,dst=/disk,readonly" "$image" || {
      echo 'Install code consumed. Remove the waiting server and add it again before retrying.' >&2
      exit 1
    }
  echo 'Agent started. Check Infrastructure for the first report or run docker logs overline-agent.'
}
install_overline
