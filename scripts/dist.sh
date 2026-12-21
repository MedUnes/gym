#!/bin/sh
set -eu
version=${1:?usage: scripts/dist.sh VERSION}
out=$(pwd)/dist
rm -rf "$out"
mkdir -p "$out"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
{
	printf 'gym %s contains the following third-party software.\n' "$version"
	go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/gym | sort -u |
		while read -r path ver dir; do
			for f in "$dir"/LICENSE* "$dir"/LICENCE* "$dir"/COPYING*; do
				[ -f "$f" ] || continue
				printf '\n==== %s %s ====\n\n' "$path" "$ver"
				cat "$f"
				break
			done
		done
	printf '\n==== humanizer skill by Siqi Chen, embedded as a prompt ====\n\n'
	cat internal/prompts/humanizer.LICENSE
} >"$work/THIRD_PARTY_NOTICES.txt"
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
	os=${target%/*}
	arch=${target#*/}
	name=gym_${os}_${arch}
	mkdir -p "$work/$name"
	bin=gym
	[ "$os" = windows ] && bin=gym.exe
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$work/$name/$bin" ./cmd/gym
	cp README.md "$work/THIRD_PARTY_NOTICES.txt" "$work/$name/"
	[ -f LICENSE ] && cp LICENSE "$work/$name/"
	if [ "$os" = windows ]; then
		(cd "$work" && zip -qr "$out/$name.zip" "$name")
	else
		tar -C "$work" -czf "$out/$name.tar.gz" "$name"
	fi
done
(cd "$out" && sha256sum gym_* >SHA256SUMS)
ls -l "$out"
