#!/bin/sh
set -eu

app=$1
lavagna=$2
case "$lavagna" in
	/*) ;;
	*) echo "lavagna-notifier: expected an absolute lavagna binary path" >&2; exit 2 ;;
esac
src=$(cd "$(dirname "$0")" && pwd)

stamp=$(
	{
		shasum -a 256 "$src/install.sh" "$src/main.swift" "$src/Info.plist" "$src/AppIcon.png"
		printf '%s\n' "$lavagna"
	} | shasum -a 256 | awk '{print $1}'
)
stamp_file="$app/Contents/Resources/build-stamp"
if [ -x "$app/Contents/MacOS/lavagna-notifier" ] && [ -f "$stamp_file" ] && [ "$(cat "$stamp_file")" = "$stamp" ]; then
	exit 0
fi

parent=$(dirname "$app")
mkdir -p "$parent"
work=$(mktemp -d "$parent/.Lavagna.app.XXXXXX")
trap 'rm -rf "$work"' EXIT

bundle=$work/Lavagna.app
mkdir -p "$bundle/Contents/MacOS" "$bundle/Contents/Resources" "$work/AppIcon.iconset"
swiftc -O -o "$bundle/Contents/MacOS/lavagna-notifier" "$src/main.swift"
for size in 16 32 128 256 512; do
	sips -z $size $size "$src/AppIcon.png" --out "$work/AppIcon.iconset/icon_${size}x${size}.png" >/dev/null
	double=$((size * 2))
	sips -z $double $double "$src/AppIcon.png" --out "$work/AppIcon.iconset/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$work/AppIcon.iconset" -o "$bundle/Contents/Resources/AppIcon.icns"
cp "$src/Info.plist" "$bundle/Contents/Info.plist"
printf '%s\n' "$lavagna" > "$bundle/Contents/Resources/lavagna-path"
printf '%s\n' "$stamp" > "$bundle/Contents/Resources/build-stamp"
codesign --force --sign - "$bundle"

backup="$work/old.app"
if [ -e "$app" ]; then
	mv "$app" "$backup"
fi
if ! mv "$bundle" "$app"; then
	[ -e "$backup" ] && mv "$backup" "$app" || true
	exit 1
fi
/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister -f "$app"
open -g "$app" --args authorize
