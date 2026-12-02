#!/bin/bash
# Usage: deploy/wheel.sh <tag>
#
# Builds the overdub-installer wheel for <tag> around build/overdub, written to
# dist/. Then it checks what the wheel carries and runs its --help. Needs GNU
# tar, unzip and uv; CI runs it.
set -euo pipefail

tag=$1
mtime="@$(git log -1 --pretty=%ct)"

installer=$(mktemp -d)
trap 'rm -rf "$installer"' EXIT
package="$installer/overdub_installer"
git archive HEAD installer | tar -xf - -C "$installer" --strip-components=1
cp LICENSE.txt THIRD-PARTY.txt "$installer/"
mkdir -p "$package/build" "$package/deploy"
cp deploy/install.py deploy/uninstall.py deploy/overdub.sh deploy/overdub.rc "$package/deploy/"
cp build/overdub "$package/build/overdub"
rm -rf dist
SOURCE_DATE_EPOCH="${mtime#@}" OVERDUB_INSTALLER_VERSION="${tag#v}" \
  uv build --python 3.12 --wheel --quiet --out-dir dist \
  --build-constraint deploy/wheel-constraints.txt --require-hashes "$installer"
wheel=(dist/overdub_installer-*.whl)
names=$(unzip -Z1 "${wheel[0]}")
for f in __init__.py __main__.py build/overdub deploy/install.py deploy/uninstall.py deploy/overdub.sh deploy/overdub.rc; do
  grep -qFx "overdub_installer/$f" <<<"$names" ||
    { echo "not in the wheel: overdub_installer/$f" >&2; exit 1; }
done
for f in LICENSE.txt THIRD-PARTY.txt; do
  grep -qE "^overdub_installer-[^/]*\.dist-info/licenses/$f\$" <<<"$names" ||
    { echo "not in the wheel: $f" >&2; exit 1; }
done
uvx --from "${wheel[0]}" overdub-installer --help | grep -qF 'usage: install.py [-h] name' ||
  { echo "the wheel's overdub-installer does not run install.py" >&2; exit 1; }
uvx --from "${wheel[0]}" overdub-installer --uninstall --help | grep -qF 'usage: uninstall.py [-h]' ||
  { echo "the wheel's overdub-installer --uninstall does not run uninstall.py" >&2; exit 1; }
ls "${wheel[0]}"
