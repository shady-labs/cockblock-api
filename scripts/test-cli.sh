#!/bin/sh
# Isolated installer boundary. Production never overrides the trust policy.
set -eu
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
export HOME="$dir/home with spaces" PATH="$dir:$PATH" fixtures="$dir"
mkdir -p "$HOME"
cat > "$dir/curl" <<'FAKE'
#!/bin/sh
set -eu
while [ "$1" != "-o" ]; do url=$1; shift; done
cp "$fixtures/${url##*/}" "$2"
FAKE
cat > "$dir/gh" <<'FAKE'
#!/bin/sh
case "$*" in
 *'--signer-workflow shady-labs/downbad-infra/.github/workflows/cli-release.yml --source-ref refs/heads/master --deny-self-hosted-runners') test -z "${REJECT:-}";;
 *) exit 2;;
esac
FAKE
cat > "$dir/uname" <<'FAKE'
#!/bin/sh
if [ "$1" = -s ]; then echo Linux; else echo "${ARCH:-amd64}"; fi
FAKE
chmod +x "$dir/curl" "$dir/gh" "$dir/uname"
touch "$dir/provenance.jsonl"
file=downbad-linux-amd64
printf '#!/bin/sh\nexit 0\n' > "$dir/$file"
manifest() { (cd "$dir" && echo "# downbad-cli $1" && shasum -a 256 "$file") > "$dir/SHA256SUMS"; }
manifest v0
src=internal/cliinstall/install.sh
dst="$HOME/.local/bin/downbad"
if sh "$src"; then exit 1; fi
manifest '@VERSION@'
if ARCH=other sh "$src"; then exit 1; fi
if REJECT=1 sh "$src"; then exit 1; fi
test ! -e "$dst"
sh "$src"
cp "$dst" "$dir/old"
echo '# update' >> "$dir/$file"
if sh "$src"; then exit 1; fi
cmp "$dst" "$dir/old"
manifest '@VERSION@'
sh "$src"
sh "$src"
cmp "$dst.previous" "$dir/old"
mv "$dir/$file" "$dir/new"
if sh "$src"; then exit 1; fi
cmp "$dst" "$dir/new"
mv "$dst.previous" "$dst"
cmp "$dst" "$dir/old"
