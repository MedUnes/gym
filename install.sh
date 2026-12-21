#!/bin/sh
set -eu
repo=medunes/gym
dir=${GYM_INSTALL_DIR:-$HOME/.local/bin}
if [ -n "${GYM_VERSION:-}" ]; then
	base=https://github.com/$repo/releases/download/v${GYM_VERSION#v}
else
	base=https://github.com/$repo/releases/latest/download
fi
base=${GYM_BASE_URL:-$base}
case $(uname -s) in
Linux) os=linux ;;
Darwin) os=darwin ;;
*)
	echo "gym: no prebuilt binary for $(uname -s). Use: go install github.com/$repo/cmd/gym@latest" >&2
	exit 1
	;;
esac
case $(uname -m) in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*)
	echo "gym: no prebuilt binary for $(uname -m). Use: go install github.com/$repo/cmd/gym@latest" >&2
	exit 1
	;;
esac
name=gym_${os}_${arch}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fetch() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL -o "$2" "$1"
	else
		wget -qO "$2" "$1"
	fi
}
fetch "$base/$name.tar.gz" "$tmp/$name.tar.gz"
fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS"
want=$(grep " $name.tar.gz\$" "$tmp/SHA256SUMS" | cut -d' ' -f1)
if command -v sha256sum >/dev/null 2>&1; then
	got=$(sha256sum "$tmp/$name.tar.gz" | cut -d' ' -f1)
else
	got=$(shasum -a 256 "$tmp/$name.tar.gz" | cut -d' ' -f1)
fi
if [ -z "$want" ] || [ "$want" != "$got" ]; then
	echo "gym: checksum mismatch for $name.tar.gz. Nothing was installed." >&2
	exit 1
fi
tar -xzf "$tmp/$name.tar.gz" -C "$tmp"
mkdir -p "$dir"
cp "$tmp/$name/gym" "$dir/gym.new"
chmod 0755 "$dir/gym.new"
mv "$dir/gym.new" "$dir/gym"
echo "Installed $("$dir/gym" version) to $dir/gym"
case ":$PATH:" in
*":$dir:"*) ;;
*) echo "Add $dir to your PATH." ;;
esac
