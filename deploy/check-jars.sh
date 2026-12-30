#!/bin/bash
# Rebuild each jar the daemon embeds, and fail when one differs from the
# committed copy or has no build script. Needs what the build scripts need; CI
# uses JDK 17 and build-tools 34.0.0. After a failed build, git restore
# internal/device brings the jars back.
#
#   D8_JAR=~/d8.jar deploy/check-jars.sh
set -e
cd "$(dirname "$0")/.."

rm -f internal/device/*.jar
for build in deploy/*/build.sh; do
  "$build"
done
git diff --exit-code -- 'internal/device/*.jar'
