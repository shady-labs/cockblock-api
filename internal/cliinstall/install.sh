#!/bin/sh
# Run as your own user. The final call keeps a truncated download inert.
install_downbad() (
  set -eu
  umask 077
  version='@VERSION@'
  repo=shady-labs/downbad-infra
  base="https://github.com/$repo/releases/download/cli-$version"
  case $(uname -s) in Darwin) os=darwin;; Linux) os=linux;; *) echo "Unsupported OS" >&2; exit 1;; esac
  case $(uname -m) in arm64|aarch64) cpu=arm64;; amd64|x86_64) cpu=amd64;; *) echo "Unsupported CPU" >&2; exit 1;; esac
  name=downbad-$os-$cpu
  dir="${HOME:?}/.local/bin"
  mkdir -p "$dir"
  tmp=$(mktemp -d "$dir/.downbad.XXXXXXXX")
  trap 'rm -rf "$tmp"' EXIT
  trap 'exit 1' INT TERM HUP
  for file in SHA256SUMS provenance.jsonl "$name"; do
    curl -qfsSL --proto '=https' --proto-redir '=https' --max-time 120 "$base/$file" -o "$tmp/$file"
  done
  gh attestation verify "$tmp/SHA256SUMS" --bundle "$tmp/provenance.jsonl" --repo "$repo" \
    --signer-workflow "$repo/.github/workflows/cli-release.yml" --source-ref refs/heads/master --deny-self-hosted-runners
  test "$(head -n 1 "$tmp/SHA256SUMS")" = "# downbad-cli $version"
  expected=$(awk -v n="$name" '$2==n {print $1}' "$tmp/SHA256SUMS")
  if command -v sha256sum >/dev/null; then line=$(sha256sum < "$tmp/$name"); else line=$(shasum -a 256 < "$tmp/$name"); fi
  test -n "$expected" && test "$expected" = "${line%% *}" || { echo "Checksum mismatch" >&2; exit 1; }
  chmod 755 "$tmp/$name"
  "$tmp/$name" version
  for file in "$dir/downbad" "$dir/downbad.previous"; do
    if [ -L "$file" ] || { [ -e "$file" ] && [ ! -f "$file" ]; }; then exit 1; fi
  done
  if [ -f "$dir/downbad" ]; then
    if cmp -s "$dir/downbad" "$tmp/$name"; then exit 0; fi
    cp -p "$dir/downbad" "$tmp/previous"
    mv -f "$tmp/previous" "$dir/downbad.previous"
  fi
  mv -f "$tmp/$name" "$dir/downbad"
  echo "Installed $dir/downbad. Add $dir to PATH and run downbad login."
)
install_downbad
