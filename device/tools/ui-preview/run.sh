#!/usr/bin/env bash
# Windows / Git Bash. Device-only inputs are supplied locally; never contact the device.
set -euo pipefail
cd -- "$(dirname -- "$0")/../../.."
B=${PREVIEW_BUILD_DIR:-device/build/ui-preview}
CM=${CMAKE:-cmake}
if [[ -z ${CMAKE:-} ]] && ! command -v cmake >/dev/null; then
    CM="/c/Program Files (x86)/Microsoft Visual Studio/2022/BuildTools/Common7/IDE/CommonExtensions/Microsoft/CMake/CMake/bin/cmake.exe"
fi
font=frontend/assets/device/font-noto-sc.otf
clock=${PREVIEW_CLOCK_FONT:-$B/font-clock.ttf}
char=${PREVIEW_CHARACTER:-$B/char.gif}
for input in "$font" "$clock" "$char"; do
    [[ -s "$input" ]] || { echo "Missing preview input: $input" >&2; exit 1; }
done
"$CM" -S device/tools/ui-preview -B "$B" -G "Visual Studio 17 2022" -A x64
"$CM" --build "$B" --target ui_preview --config Release --parallel 4
mkdir -p -- "$B/out"
# Do not let stale images or a partial render stand in for a successful run.
stage=$(mktemp -d "$B/out/.render-XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
"$B/Release/ui_preview.exe" "$font" "$clock" "$stage" "$char"
shopt -s nullglob
pngs=("$stage"/*.png)
(( ${#pngs[@]} )) || { echo "Renderer produced no PNGs" >&2; exit 1; }
for png in "${pngs[@]}"; do
    [[ -s "$png" ]] || { echo "Empty preview: $png" >&2; exit 1; }
done
mv -f -- "${pngs[@]}" "$B/out/"
echo "previews in $B/out (${#pngs[@]} PNGs)"
