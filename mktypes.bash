#!/usr/bin/env bash

set -euo pipefail

GOOSARCH="${GOOS:-}_${GOARCH:-}"
case "$GOOSARCH" in
_* | *_)
	echo "undefined target: $GOOSARCH (set GOOS and GOARCH)" 1>&2
	exit 1
	;;
esac

cd -- "$(dirname -- "$0")/internal/unixpty"

# Prepare every ABI file before replacing any existing generated source.
godefsDir=$(mktemp -d .godefs.XXXXXX)
trap 'rm -rf "$godefsDir"' EXIT

mkdir "$godefsDir/obj"

generate() {
	{
		printf '//go:build %s\n\n' "$3"
		# Keep the random build directory out of the generated command comment.
		go tool cgo -objdir "$godefsDir/obj" -godefs "$1" |
			sed 's|^// cgo -objdir [^ ]*/obj -godefs |// cgo -godefs |'
	} | gofmt > "$godefsDir/$2"
}

case $GOOS in
linux)
	typesFile="ztypes_$GOARCH.go"
	typesConstraint="$GOARCH && linux"
	case $GOARCH in
	mips|mipsle|mips64|mips64le)
		typesFile=ztypes_mipsx.go
		typesConstraint='(mips || mipsle || mips64 || mips64le) && linux'
		;;
	riscv|riscv64)
		typesFile=ztypes_riscvx.go
		typesConstraint='(riscv || riscv64) && linux'
		;;
	sparc|sparc64)
		typesFile=ztypes_sparcx.go
		typesConstraint='(sparc || sparc64) && linux'
		;;
	esac
	generate types.go "$typesFile" "$typesConstraint"
	;;
freebsd|dragonfly)
	generate "types_$GOOS.go" "ztypes_$GOOSARCH.go" "$GOOS && $GOARCH"
	;;
netbsd)
	generate types_netbsd.go ztypes_netbsd_32bit_int.go '(386 || amd64 || arm || arm64) && netbsd'
	;;
openbsd)
	generate types_openbsd.go ztypes_openbsd_32bit_int.go openbsd
	;;
*)
	exit 0
	;;
esac

for file in "$godefsDir"/*.go; do
	mv "$file" .
done
