#!/bin/bash
# Build btspeaker.jar, which pairs and connects a Bluetooth speaker on a Fire OS 6
# Echo with no btclient. The jar is embedded in the daemon, so it is committed at
# internal/device/btspeaker.jar and rebuilt here.
#
# Needs a JDK 11 through 19 (d8 wants 11+; javac --release 8 targets the device)
# and an r8/d8 jar carrying com.android.tools.r8.D8. The Android SDK ships one at
# build-tools/<version>/lib/d8.jar.
# The Android classes are reached by reflection, so no android.jar is needed.
#
#   D8_JAR=~/d8.jar deploy/btspeaker/build.sh
set -e
cd "$(dirname "$0")"

: "${D8_JAR:?set D8_JAR to a jar carrying com.android.tools.r8.D8}"

rm -rf classes out
mkdir -p classes out
javac --release 8 -nowarn -d classes BtSpeaker.java
java -cp "$D8_JAR" com.android.tools.r8.D8 --min-api 25 --output out classes/*.class
(cd out && TZ=UTC touch -t 198001010000 classes.dex && TZ=UTC zip -qX ../btspeaker.jar classes.dex)
mv btspeaker.jar ../../internal/device/btspeaker.jar
rm -rf classes out
ls -l ../../internal/device/btspeaker.jar
