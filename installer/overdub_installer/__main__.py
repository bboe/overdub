"""Install overdub persistently on an unlocked Echo, over adb, or remove it with
--uninstall and give the action button back to Alexa. It installs the binary
this package carries, or builds with build.sh in a source tree. Set
ANDROID_SERIAL to pick one of several attached or connected devices. It needs
adb. Every step is read back; docs/deployment.md says why. A Dot on Fire OS
5.5.5.4 is moved to Fire OS 6 first, over USB, by firebreak through uv, and
keeps its setup.
"""

import argparse
import base64
import contextlib
import ctypes
import hashlib
import json
import os
import pathlib
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import textwrap
import time
from collections.abc import Callable, Generator
from typing import NoReturn, TextIO

ADB_COPY = "/data/misc/adb/adb_keys"
ANDROID_ALEXA = "amazon.speech.sim"
ANDROID_GATEWAY_DB = "/data/data/amazon.speech.sim/databases/miscDatabase.db"
ANDROID_HOST_PROP = "persist.amazon.scl.host"
ANDROID_STOCK = "https://avs-alexa-14-na.amazon.com"
API_PORT = 6053
BINARY = "/data/local/bin/overdub"
BIN_DIR = "/data/local/bin"
ADB_KEYS = BIN_DIR + "/adb_keys"
APPLIED = BIN_DIR + "/.overdub-applied"
BOARDS = {
    "biscuit": "Echo Dot (2nd Generation)",
    "cupcake": "Echo Input",
    "donut": "Echo Dot (3rd Generation)",
    "octave": "Echo Studio (1st Generation)",
    "radar": "Echo (2nd Generation)",
}
BOARD_SHAPE = re.compile(r"^([A-Za-z0-9-]+)(?:_\w+)?$", re.MULTILINE)
BOOT = "/data/local/bin/overdub.sh"
BOOT_ID = re.compile(r"^[0-9a-f-]{36}$", re.MULTILINE)
BTSPEAKER = "/data/local/.overdub-btspeaker.jar"
CLEANUP_WAIT = 30
DNS_LABEL = 63
FAILED = "/data/local/bin/.overdub-failed"
FIREBREAK = "firebreak>=1.4.1,<2"
FIRE_OS_5_LEFTOVERS = (
    "/cache/magisk.log",
    "/cache/magisk.log.bak",
    "/data/adb/magisk",
    "/data/adb/magisk.db",
    "/data/adb/magisk.img",
    "/data/app/com.topjohnwu.magisk-*",
    "/data/data/com.topjohnwu.magisk",
    "/data/local/map",
)
HYBRID_UID = 5001
INIT = "/system/etc/init/overdub.rc"
JAR_CACHES = (
    "/data/dalvik-cache/arm/data@local@.overdub-btspeaker.jar@classes.dex",
    "/data/dalvik-cache/arm/data@local@.overdub-keyunwrap.jar@classes.dex",
)
KEY = "/data/local/bin/.overdub-noise-key"
KEYUNWRAP = "/data/local/.overdub-keyunwrap.jar"
KEY_SHAPE = re.compile(r"[A-Za-z0-9+/]{43}=")
LABEL = 14
INDENT = " " * (LABEL + 4)
LOG = "/data/local/tmp/overdub.log"
LOOP = f"/system/bin/sh {BOOT}"
MD5_SHAPE = re.compile(r"^[0-9a-f]{32}", re.MULTILINE)
MOVE_WAIT = 300
OD_LINE = re.compile(r"(?:\s*[0-9a-f]{2})+\s*")
PACKAGE = pathlib.Path(__file__).resolve().parent
SDKCONFIG = "/system/etc/AlexaClientSDKConfig.json"
SENDFLAG = "persist.overdub.sendspin"
SENDKEY = "/data/local/bin/.overdub-sendspin-key"
SENDKEY_BYTES = 64
SENDLAST = "/data/local/bin/.overdub-sendspin-last"
SENDPAIRS = "/data/local/bin/.overdub-sendspin-pairs"
SENDSPIN_PORT = 8928
SOURCE = PACKAGE.parent.parent
ROOT = SOURCE if (SOURCE / "build.sh").exists() else PACKAGE
STAGE = "/data/local/tmp/overdub-install"
STATE = argparse.Namespace(
    binary_changed=False,
    boot_changed=False,
    changed=False,
    init_changed=False,
    key_landed=False,
    loop_down=False,
    moved=False,
    pending=False,
    sealed=False,
    staged=False,
    temp=[],
    timeout=None,
    warned=False,
)
STOP_SIGNALS = ("SIGBREAK", "SIGHUP", "SIGINT", "SIGTERM")
TEMPS = (SENDKEY + ".new-", SENDPAIRS + ".new-", SENDLAST + ".new-")
TRIAL = "/data/local/bin/.overdub-trial"
VERITY_MODE = re.compile(r"^(?:disabled|eio|enforcing|logging)$", re.MULTILINE)
VOICECAS = (
    "/system/etc/security/cacerts/4c55d173.0",
    "/system/etc/security/cacerts-sha1/cbac1ab7.0",
)
VOICEID = "/data/local/bin/.overdub-avs-identity"
SWEPT = [
    INIT,
    BOOT,
    BOOT + ".new",
    BINARY,
    BINARY + ".new",
    BINARY + ".prev",
    TRIAL,
    FAILED,
    KEY,
    SENDKEY,
    SENDPAIRS,
    SENDLAST,
    ADB_KEYS,
    ADB_COPY,
    APPLIED,
    VOICEID,
    KEYUNWRAP,
    BTSPEAKER,
    *JAR_CACHES,
    *VOICECAS,
    STAGE,
    LOG,
]
VOICE_PORT = 8443
VOICEURL = f"https://127.0.0.1:{VOICE_PORT}"
WINDOWS_CTRL_C = 0xC000013A
X25519_A24 = 121665
X25519_BASE = 9
X25519_PRIME = 2**255 - 19


def adb(*args: str) -> tuple[int, str]:
    result = subprocess.run(
        ["adb", *args],
        check=False,
        stderr=subprocess.STDOUT,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        timeout=STATE.timeout,
    )
    return result.returncode, result.stdout.decode("utf-8", "replace").replace("\r", "")


def adb_ok(*args: str) -> str:
    code, out = adb(*args)
    if code != 0:
        fail("adb", f"adb {' '.join(args)} failed:", *out.strip().split("\n"))
    return out


def android_endpoints() -> set[str] | None:
    answer = shell(
        f"[ ! -e {ANDROID_GATEWAY_DB} ] || grep -a -o"
        f""" 'gatewayURL":"https://[A-Za-z0-9.:-]*' {ANDROID_GATEWAY_DB}"""
        "\n[ $? -lt 2 ] || echo failed\n"
        f"getprop {ANDROID_HOST_PROP}; echo checked"
    )[1]
    *values, last = [line for line in answer.split("\n") if line] or [""]
    if last != "checked" or "failed" in values:
        return None
    urls = (value.removeprefix('gatewayURL":"') for value in values)
    return {url for url in urls if url.startswith("https://")}


@contextlib.contextmanager
def answering(label: str) -> Generator[None, None, None]:
    previous = STATE.timeout
    STATE.timeout = CLEANUP_WAIT
    try:
        yield
    except subprocess.TimeoutExpired:
        fail(label, f"The Dot did not answer adb within {CLEANUP_WAIT} seconds.")
    finally:
        STATE.timeout = previous


def applied(pid: str) -> str:
    listing = shell(f"md5sum {BINARY} {KEY} 2>/dev/null")[1]
    found = {
        path: digest
        for digest, path in re.findall(
            r"^([0-9a-f]{32})\s+(\S+)$", listing, re.MULTILINE
        )
    }
    return " ".join(
        [f"pid={pid}"] + [found.get(path, "none") for path in (BINARY, KEY)]
    )


def attempt(*, action: Callable[[], object], fix: str, label: str) -> None:
    try:
        action()
    except subprocess.TimeoutExpired:
        warn(
            label,
            f"The Dot did not answer within {CLEANUP_WAIT} seconds. Once it is"
            " back, remove what this install left:",
            f"  adb shell '{fix}'",
        )


def boot_id() -> str:
    found = BOOT_ID.search(shell("cat /proc/sys/kernel/random/boot_id")[1])
    return found.group() if found else ""


def boot_script_for(name: str) -> str:
    text = (ROOT / "deploy/overdub.sh").read_text().replace("\r\n", "\n")
    text, count = re.subn(r"^NAME=$", f"NAME={name}", text, flags=re.MULTILINE)
    if count != 1:
        fail("boot script", "Could not set NAME in deploy/overdub.sh.")
    return text


def booted() -> bool:
    return shell("getprop sys.boot_completed")[1].strip() == "1"


def bounded(check: Callable[[], bool]) -> bool:
    previous = STATE.timeout
    STATE.timeout = CLEANUP_WAIT
    try:
        return check()
    except subprocess.TimeoutExpired:
        return False
    finally:
        STATE.timeout = previous


def build() -> None:
    script = ROOT / "build.sh"
    binary = ROOT / "build/overdub"
    if not script.is_file():
        if not binary.is_file():
            fail("build", "No build.sh to build with, and no build/overdub to install.")
        ok(
            "build",
            f"prebuilt build/overdub, md5 {md5(binary)}",
        )
        return
    if os.name == "nt":
        fail(
            "build",
            "build.sh is here, so this is a source tree, and it builds only on"
            " macOS or Linux. On Windows, install a release with uvx"
            " overdub-installer@latest <name>.",
        )
    if not os.access(script, os.X_OK):
        fail(
            "build",
            "./build.sh is here but not executable, so this is a source tree that"
            " cannot build. Refusing to install whatever build/overdub holds:",
            "  chmod +x build.sh",
        )
    if shutil.which("git"):
        dirty = subprocess.run(
            ["git", "status", "--porcelain"],
            check=False,
            cwd=ROOT,
            stderr=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
        )
        changes = dirty.stdout.decode("utf-8", "replace").replace("\r", "").rstrip()
        if dirty.returncode == 0 and changes:
            warn(
                "build", "This build carries uncommitted changes:", *changes.split("\n")
            )
    pending(detail="running build.sh", label="build")
    result = subprocess.run(
        [str(script)],
        check=False,
        cwd=ROOT,
        stderr=subprocess.STDOUT,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
    )
    if result.returncode != 0:
        said = result.stdout.decode("utf-8", "replace").replace("\r", "").rstrip()
        fail("build", "build.sh failed:", *said.split("\n"))
    ok("build", f"build/overdub, md5 {md5(binary)}")


def can_move(serial: str) -> str:
    if ":" in serial:
        fail(
            "Fire OS",
            f"{serial} runs Fire OS 5, and this build runs on Fire OS 6 only."
            " firebreak moves a Dot over USB only: connect it by USB, and run this"
            " again with ANDROID_SERIAL set to its USB serial.",
        )
    uvx = shutil.which("uvx")
    if not uvx:
        fail(
            "Fire OS",
            "This Dot runs Fire OS 5, and this build runs on Fire OS 6 only."
            " firebreak moves it, and runs through uv. Install uv"
            " (https://github.com/bboe/firebreak#run-it) and run this again.",
        )
    if not (sys.stdin.isatty() and sys.stdout.isatty()):
        fail(
            "Fire OS",
            "This Dot runs Fire OS 5, and firebreak asks before it moves it to Fire"
            " OS 6, which needs a terminal. Run this again from a terminal, with"
            " nothing piped in or out.",
        )
    return uvx


def check_key_mode() -> str | None:
    if first_field(start="-", text=shell(f"ls -l {KEY}")[1]) != "-rw-------":
        STATE.changed = True
    shell(f"chmod 600 {KEY}")
    mode = first_field(start="-", text=shell(f"ls -l {KEY}")[1])
    if mode != "-rw-------":
        return f"The API key is {mode or 'nothing'}, want -rw-------."
    return None


def check_model() -> None:
    found = BOARD_SHAPE.search(shell_ok("getprop ro.product.device"))
    board = found[1] if found else ""
    if board not in BOARDS:
        fail(
            "model",
            f"overdub does not support this device, {board or 'which names no model'}."
            " Nothing was changed. It runs on:",
            *(f"  {name}, {known}" for known, name in BOARDS.items()),
        )
    ok("model", BOARDS[board])


def check_name(name: str | None) -> None:
    if name is None:
        usage("give the device name to install as, or --uninstall")
    if not re.fullmatch(r"[a-z0-9_-]+", name):
        usage("the name must be lowercase letters, digits, - or _")
    if name.startswith("-") or name.endswith("-"):
        usage("the name must not start or end with -; that is not a valid DNS label")
    if len(name) > DNS_LABEL:
        usage(f"the name is {len(name)} characters; a DNS label stops at {DNS_LABEL}")


def check_root() -> None:
    check_sealed()
    if not re.search(r"uid=0\b", shell("id")[1]):
        fail(
            "root",
            "adb shell id did not report uid=0. "
            + (
                "Verity seals this Echo's system, so it is not unlocked. Unlock it with"
                " firebreak if firebreak supports it. An Echo Studio has only a"
                " temporary root, which a reboot ends: root it again, then run this"
                " again."
                if STATE.sealed
                else "overdub needs the root adb that firebreak's Fire OS 6 unlock"
                " leaves."
            ),
        )
    ok("root", "adb runs as root")


def check_sealed() -> None:
    mode = VERITY_MODE.search(shell_ok("getprop ro.boot.veritymode"))
    if not mode:
        fail(
            "root",
            "Could not read ro.boot.veritymode, so whether a reboot would end this"
            " Echo's root is unknown. Run this again.",
        )
    STATE.sealed = mode.group() != "disabled"


def cleanup() -> None:
    stop_interrupts()
    STATE.timeout = CLEANUP_WAIT
    for path in STATE.temp:
        pathlib.Path(path).unlink(missing_ok=True)
    if STATE.loop_down:
        warn(
            "daemon",
            "Stopped before the new boot loop was seen running, so overdub may not be"
            " running. Run this again.",
        )
    if STATE.key_landed:
        warn("API key", "Stopped after the key was written and before it was shown.")
        attempt(action=discard_new_key, fix=f"rm -f {KEY}", label="API key")
    if STATE.staged:
        attempt(action=remove_stage, fix=f"rm -rf {STAGE}", label="API key")


def device_key() -> str | None:
    code, answer = shell(f"cat {KEY}; echo --read-ok--")
    lines = answer.split("\n")
    if code != 0 or "--read-ok--" not in lines:
        return None
    body = [line for line in lines if line != "--read-ok--"]
    found = [line.strip() for line in body if KEY_SHAPE.fullmatch(line.strip())]
    if len(found) == 1:
        return found[0]
    joined = "".join("".join(body).split())
    return joined if KEY_SHAPE.fullmatch(joined) else ""


def discard_new_key() -> None:
    STATE.key_landed = False
    shell(f"rm -f {KEY}")
    if probe(f"-f {KEY}") == "no":
        note("The unverified key was removed. Install again to generate one.")
        return
    warn(
        "API key",
        "COULD NOT REMOVE the key just written, and it was never printed."
        " Nothing can connect with it. Remove it by hand before installing again:",
        f"  adb shell 'rm -f {KEY}'",
    )


def endpoint() -> str | None:
    answer = shell("lipc-get-prop -s -q com.amazon.puffin AVSEndpoint; echo checked")[1]
    *values, last = [line for line in answer.split("\n") if line] or [""]
    if last != "checked" or len(values) != 1 or not values[0].startswith("https://"):
        return None
    return values[0]


def fail(label: str, *lines: str) -> NoReturn:
    show(*lines, label=label, sign=mark("fail"), stream=sys.stderr)
    sys.exit(1)


def fire_os() -> str:
    return shell("getprop ro.build.version.name")[1].strip()


def first_field(*, start: str, text: str) -> str:
    for line in text.split("\n"):
        if line.startswith(start):
            return line.split()[0]
    return ""


def install(name: str) -> None:
    serial = serial_number("install on")
    print(f"Installing overdub as {name} on {serial}.")
    print()
    check_model()
    version = fire_os()
    uvx = can_move(serial) if version.startswith("Fire OS 5") else ""
    build()
    boot_script = temp_file(boot_script_for(name))
    if uvx:
        move_to_fire_os_6(serial=serial, uvx=uvx, version=version)
    check_root()
    remove_fire_os_5_leftovers()
    install_api_key()
    remove_old_adb_key()
    install_binary(boot_script)
    install_boot_script(boot_script)
    if STATE.sealed:
        restart_loop(name)
    else:
        install_init()
        if STATE.moved:
            reboot_to_start(name)
        else:
            restart(name)
    print_pairing_token()
    print()
    if STATE.changed:
        print(
            "Installed. Home Assistant must be able to reach this device on tcp/6053;"
        )
        print("README.md says how.")
    elif STATE.warned:
        print("Nothing changed; see the warning above.")
    else:
        print("Already installed; nothing changed.")


def install_api_key() -> None:
    present = shell(f"if [ -f {KEY} ]; then echo yes; else echo no; fi")[1]
    present = yes_no(present)
    if present is None:
        fail(
            "API key",
            "Could not tell whether the device already has a key. Nothing was"
            " changed. Check that adb still works, and try again.",
        )
    if present == "yes":
        existing = device_key()
        if existing is None:
            fail(
                "API key",
                "Could not read the key off the device. Nothing was changed. Check"
                " that adb still works, and try again.",
            )
        if not existing:
            fail(
                "API key",
                "The key already on the device is not 32 bytes of base64. The"
                " daemon will not start with it, and an install keeps an existing"
                " key. Nothing was changed. Delete it and install again to get a"
                " new one, then give that to Home Assistant:",
                f"  adb shell 'rm -f {KEY}'",
            )
        problem = check_key_mode()
        if problem:
            fail("API key", problem)
        ok("API key", "kept the one already on the device")
        return

    STATE.changed = True
    key = base64.b64encode(os.urandom(32)).decode()
    keyfile = temp_file(key + "\n")
    stage(directory=STAGE, flag="staged", label="API key")
    adb_ok("push", keyfile, STAGE + "/k.txt")
    STATE.key_landed = True
    shell_ok(
        f"umask 077\nmkdir -p {BIN_DIR}\ncp {STAGE}/k.txt {KEY}\nchmod 600 {KEY}\n"
        f"rm -rf {STAGE}"
    )
    if probe(f"-e {STAGE}") != "no":
        discard_new_key()
        fail(
            "API key",
            f"Could not confirm the staged key is gone from {STAGE}; treat it as"
            " still there.",
        )
    STATE.staged = False
    if device_key() != key:
        discard_new_key()
        fail("API key", "The API key did not land on the device.")
    problem = check_key_mode()
    if problem:
        discard_new_key()
        fail("API key", problem)
    ok("API key", "generated, and verified on the device")
    print()
    print("   Paste this key into Home Assistant's ESPHome integration.")
    print("   The installer keeps no copy:")
    print()
    print(f"       {key}", flush=True)
    STATE.key_landed = False
    print()
    print("   The API is encrypted from the next start. Home Assistant needs")
    print("   this key to connect at all.")
    print()
    pathlib.Path(keyfile).unlink()


def install_binary(boot_script: str) -> None:
    built = md5(ROOT / "build/overdub")
    STATE.binary_changed = remote_md5(BINARY) != built or probe(f"-x {BINARY}") != "yes"
    STATE.boot_changed = (
        remote_md5(BOOT) != md5(boot_script) or probe(f"-x {BOOT}") != "yes"
    )
    STATE.changed |= STATE.binary_changed or STATE.boot_changed
    if not re.search(r"^drwx------", shell(f"ls -ldn {BIN_DIR}")[1], re.MULTILINE):
        STATE.changed = True
    shell_ok(f"mkdir -p {BIN_DIR}\nchmod 700 {BIN_DIR}")
    shell_ok(f"rm -f {TRIAL} {FAILED} {BINARY}.prev")
    if probe(f"-e {TRIAL}") != "no":
        fail(
            "binary",
            f"{TRIAL} is still there, so the boot script could replace the"
            " binary this installs with the one an update replaced.",
        )
    if STATE.binary_changed:
        adb_ok("push", str(ROOT / "build/overdub"), "/data/local/tmp/overdub")
        shell_ok(
            f"cp /data/local/tmp/overdub {BINARY}.new\n"
            f"chmod 755 {BINARY}.new\n"
            f"mv -f {BINARY}.new {BINARY}\n"
            "rm -f /data/local/tmp/overdub"
        )
    if STATE.boot_changed:
        adb_ok("push", boot_script, "/data/local/tmp/s.sh")
        shell_ok(
            f"cp /data/local/tmp/s.sh {BOOT}.new\n"
            f"chmod 755 {BOOT}.new\n"
            f"mv -f {BOOT}.new {BOOT}\n"
            "rm -f /data/local/tmp/s.sh"
        )

    installed = remote_md5(BINARY)
    if not installed:
        fail("binary", "The device did not hash the binary.")
    if installed != built:
        fail("binary", f"The device has {installed}, built {built}.")
    answer = probe(f"-x {BINARY}")
    if answer is None:
        fail("binary", "The device did not say whether the binary is executable.")
    if answer != "yes":
        fail("binary", "The binary landed, but is not executable.")
    ok("binary", f"{'md5' if STATE.binary_changed else 'unchanged, md5'} {built}")

    mode = shell(f"ls -ldn {BIN_DIR}")[1]
    found = re.search(r"^d[rwx-]{9}", mode, re.MULTILINE)
    mode = found.group() if found else ""
    if mode != "drwx------":
        fail(
            "key directory",
            f"{BIN_DIR} is {mode or 'unreadable'}, want drwx------. The API key"
            " lives there, and the mode is asserted rather than inherited: mkdir"
            " leaves 0700 or keeps whatever an older install had.",
        )
    ok("key directory", f"{BIN_DIR} is {mode}")


def install_boot_script(boot_script: str) -> None:
    built = md5(boot_script)
    installed = remote_md5(BOOT)
    if installed != built:
        fail(
            "boot script",
            f"The boot script did not land (device has {installed or 'no hash'},"
            f" pushed {built}).",
        )
    answer = probe(f"-x {BOOT}")
    if answer is None:
        fail("boot script", "The device did not say whether it is executable.")
    if answer != "yes":
        fail("boot script", "The boot script landed, but is not executable.")
    ok("boot script", BOOT if STATE.boot_changed else f"{BOOT} unchanged")


def install_init() -> None:
    rc = temp_file((ROOT / "deploy/overdub.rc").read_text().replace("\r\n", "\n"))
    built = md5(rc)
    previous = remote_md5(INIT)
    STATE.init_changed = previous != built
    if STATE.init_changed:
        STATE.changed = True
        adb_ok("push", rc, "/data/local/tmp/overdub.rc")
        shell(
            "mount -o rw,remount /\n"
            f"cp /data/local/tmp/overdub.rc {INIT}\n"
            f"chmod 644 {INIT}\n"
            "mount -o ro,remount /\n"
            "rm -f /data/local/tmp/overdub.rc"
        )
    installed = remote_md5(INIT)
    if installed != built:
        fail(
            "init",
            f"{INIT} did not land (device has {installed or 'no hash'}, pushed"
            f" {built}). The system partition must remount read-write, which"
            " firebreak's Fire OS 6 unlock allows by turning verity off.",
        )
    if not re.search(r"^\S+ / \S+ ro[,\s]", shell("cat /proc/mounts")[1], re.MULTILINE):
        warn(
            "init",
            "/ did not remount read-only after the write. A reboot mounts it"
            " read-only again.",
        )
    ok("init", INIT if STATE.init_changed else f"{INIT} unchanged")
    if STATE.init_changed and previous and service_state():
        warn(
            "init",
            f"REBOOT REQUIRED: init read the previous {INIT} at boot and keeps that"
            " definition until the next one.",
        )


def interrupted(signum: int, _frame: object) -> NoReturn:
    stop_interrupts()
    with contextlib.suppress(OSError):
        print(file=sys.stderr)
    sys.exit(128 + signum)


def is_stopped() -> bool:
    pid = overdub_pid()
    return pid is not None and not pid


def loop_pids() -> list[str] | None:
    code, listing = shell(
        "for p in $(pidof sh); do\n"
        f"""  [ "$(tr '\\0' ' ' < /proc/$p/cmdline)" = "{LOOP} " ] && echo $p\n"""
        "done 2>/dev/null; true"
    )
    if code != 0:
        return None
    return [line for line in listing.split("\n") if line.isdigit()]


def main() -> None:
    parser = argparse.ArgumentParser(
        description=__doc__,
        formatter_class=argparse.RawDescriptionHelpFormatter,
        prog="overdub-installer",
    )
    parser.add_argument(
        "name",
        help="the device name Home Assistant knows it by, unique on your network,"
        " for example kitchen",
        nargs="?",
    )
    parser.add_argument(
        "--uninstall",
        action="store_true",
        help="remove overdub instead, and give the action button back to Alexa",
    )
    arguments = parser.parse_args()
    name = arguments.name
    if arguments.uninstall:
        if name is not None:
            usage("--uninstall takes no name")
    else:
        check_name(name)
    if not shutil.which("adb"):
        usage("adb not found: install Android platform-tools")
    for signal_name in STOP_SIGNALS:
        if hasattr(signal, signal_name):
            signal.signal(getattr(signal, signal_name), interrupted)
    try:
        if arguments.uninstall:
            uninstall()
        else:
            install(name)
    finally:
        cleanup()


def mark(kind: str) -> str:
    marks = {"fail": "❌", "ok": "✅", "warn": "❗"}
    try:
        marks[kind].encode(sys.stdout.encoding or "ascii")
        return marks[kind]
    except UnicodeEncodeError:
        return {"fail": "XX", "ok": "OK", "warn": "!!"}[kind]


def md5(path: str | pathlib.Path) -> str:
    return hashlib.md5(
        pathlib.Path(path).read_bytes(), usedforsecurity=False
    ).hexdigest()


def move_to_fire_os_6(*, serial: str, uvx: str, version: str) -> None:
    ok(
        "Fire OS",
        f"{version}: overdub needs Fire OS 6. Installing and running firebreak"
        " (https://github.com/bboe/firebreak), a separate tool, to move the Dot"
        " there.",
    )
    note(
        "firebreak keeps the Dot's Wi-Fi, its Alexa setup and overdub's keys, asks"
        " before it writes, and takes about 8 minutes. Everything between the two"
        " firebreak lines below is firebreak's."
    )
    print()
    print(f"---- firebreak ({FIREBREAK}) starts ----", flush=True)
    status = run_foreground(
        [
            uvx,
            "--refresh-package",
            "firebreak",
            "--from",
            FIREBREAK,
            "firebreak",
            "unlock",
            "fireos6",
        ],
        env={**os.environ, "ANDROID_SERIAL": serial},
    )
    print(f"---- firebreak ends, exit status {status}; back to overdub ----")
    print()
    if status in {128 + signal.SIGINT, WINDOWS_CTRL_C}:
        sys.exit(128 + signal.SIGINT)
    if status != 0:
        fail(
            "Fire OS",
            f"firebreak exited {status}, so the Dot is wherever it stopped. overdub"
            " changed nothing. Once firebreak's message is dealt with, run this"
            " again.",
        )
    pending(detail="waiting for Fire OS 6 to start", label="Fire OS")
    with answering("Fire OS"):
        if not wait_for(lambda: bounded(started_fire_os_6), seconds=MOVE_WAIT):
            fail(
                "Fire OS",
                f"firebreak finished, and {MOVE_WAIT} seconds later the Dot had not"
                f" started Fire OS 6. It reports {fire_os()!r}.",
            )
        version = fire_os()
    STATE.changed = True
    STATE.moved = True
    ok("Fire OS", f"moved to {version}")


def note(text: str) -> None:
    with contextlib.suppress(OSError):
        print(textwrap.fill(text, 79, initial_indent=INDENT, subsequent_indent=INDENT))


def ok(label: str, *lines: str) -> None:
    show(*lines, label=label, sign=mark("ok"))


def overdub_pid() -> str | None:
    code, listing = shell("ps")
    if code != 0:
        return None
    for line in listing.split("\n"):
        fields = line.split()
        if len(fields) > 1 and fields[-1].endswith("bin/overdub"):
            return fields[1]
    return ""


def pairing_token(key: bytes) -> str:
    body = base64.b32encode(x25519_public(key[:32]) + key[32:]).decode()
    return "SP:0" + body.rstrip("=").replace("2", "9")


def pending(*, detail: str, label: str) -> None:
    if STATE.pending:
        sys.stdout.write("\r" + " " * 79 + "\r")
    if sys.stdout.isatty():
        print(f"   {label:<{LABEL}} {detail} ...", end="", flush=True)
        STATE.pending = True


def present() -> list[str] | None:
    answer = shell(
        f"for path in {' '.join(SWEPT)} {SENDKEY}.new-* {SENDPAIRS}.new-*"
        f" {SENDLAST}.new-*; do\n"
        '  [ -e "$path" ] && echo "$path"\n'
        "done\n"
        "echo swept"
    )[1].split("\n")
    if "swept" not in answer:
        return None
    return [
        line
        for line in answer
        if (line in SWEPT and not (STATE.sealed and line == ADB_COPY))
        or line.startswith(TEMPS)
    ]


def print_pairing_token() -> None:
    code, answer = shell(
        f"[ -e {SENDKEY} ] || echo --no-key--;"
        f" od -v -An -tx1 {SENDKEY} && echo --read-ok--"
    )
    lines = answer.split("\n")
    if "--no-key--" in lines:
        warn(
            "pairing",
            "The daemon has not made its Sendspin key yet. Install again once it"
            " runs to see the pairing token.",
        )
        return
    if code != 0 or "--read-ok--" not in lines:
        warn("pairing", "Could not read the Sendspin key off the device.")
        return
    key = bytes.fromhex(
        "".join(line for line in lines if OD_LINE.fullmatch(line)).replace(" ", "")
    )
    if len(key) != SENDKEY_BYTES:
        warn("pairing", f"The Sendspin key is {len(key)} bytes, want {SENDKEY_BYTES}.")
        return
    if STATE.moved and probe(f"-s {SENDPAIRS}") == "yes":
        ok(
            "pairing",
            "kept the Sendspin key and its pairing, so Music Assistant needs"
            " nothing. Run this again to see the pairing token.",
        )
        return
    ok("pairing", "read the Sendspin key")
    print()
    print("   To pair Music Assistant with this device, paste this token into")
    print("   its Sendspin player settings. Anyone holding it can pair a")
    print("   server with this device:")
    print()
    print(f"       {pairing_token(key)}", flush=True)
    print()


def probe(expression: str) -> str | None:
    return yes_no(shell(f"[ {expression} ] && echo yes || echo no")[1])


def reboot_and_wait(name: str) -> None:
    before = boot_id()
    if not before:
        fail(
            "daemon",
            "Could not read the boot id, so a reboot could not be told from the boot"
            f" before it. Nothing was rebooted. init reads {INIT} only at boot, so"
            " reboot to start the daemon.",
        )
    pending(detail="rebooting, so init reads overdub.rc", label="daemon")
    bounded(lambda: shell("reboot")[0] == 0)
    if not wait_for(
        lambda: bounded(lambda: boot_id() not in {"", before} and booted()),
        seconds=MOVE_WAIT,
    ):
        fail(
            "daemon",
            f"The Dot did not start again within {MOVE_WAIT} seconds of the reboot"
            " that starts the daemon.",
        )
    pid = wait_for_pid(seconds=60)
    if pid is None:
        fail("daemon", "adb went away during the check after the reboot.")
    if not pid:
        warn(
            "daemon",
            "Did NOT start after the reboot. The reason is in"
            " /data/local/tmp/overdub.log.",
        )
        return
    shell_ok(f"umask 077; echo '{applied(pid)}' > {APPLIED}")
    report_name(
        done=f"started as -name {name} after a reboot, pid {pid}", name=name, pid=pid
    )


def reboot_to_start(name: str) -> None:
    with answering("daemon"):
        reboot_and_wait(name)


def release_android_voice() -> None:
    now = android_endpoints()
    if now is None:
        warn(
            "voice",
            "Could not read where Alexa sends her session. If it is still"
            f" {VOICEURL}, nothing listens there and she cannot answer.",
        )
        return
    if VOICEURL not in now:
        shell(f"setprop {ANDROID_HOST_PROP} ''")
        ok("voice", "Alexa's session goes to Amazon")
        return
    pending(detail=f"pointing Alexa back at {ANDROID_STOCK}", label="voice")
    shell(f"setprop {ANDROID_HOST_PROP} {ANDROID_STOCK}\nkill $(pidof {ANDROID_ALEXA})")
    if wait_for(lambda: android_endpoints() == {ANDROID_STOCK}, seconds=30):
        shell(f"setprop {ANDROID_HOST_PROP} ''")
        STATE.changed = True
        ok("voice", f"Alexa's session goes to {ANDROID_STOCK} again")
        return
    warn(
        "voice",
        f"Alexa did not take up {ANDROID_STOCK}. If she still uses {VOICEURL},"
        f" nothing listens there and she cannot answer. {ANDROID_HOST_PROP} stays"
        " set, so she takes it up when she next starts. Reboot the Echo, then run"
        " this again to clear it.",
    )


def release_voice() -> None:
    now = endpoint()
    if now is None:
        warn(
            "voice",
            "Could not read where Alexa sends her session. If it is still"
            f" {VOICEURL}, nothing listens there and she cannot answer.",
        )
        return
    if now != VOICEURL:
        ok("voice", "Alexa's session goes to Amazon")
        return
    code, text = shell(f"cat {SDKCONFIG}; echo; echo checked")
    stock = ""
    if code == 0 and text.rstrip().endswith("checked"):
        body = re.sub(r"(?m)^\s*//.*$", "", text.rstrip()[: -len("checked")])
        try:
            stock = json.loads(body).get("acl", {}).get("endpoint", "")
        except ValueError:
            stock = ""
    if not re.fullmatch(r"https://[A-Za-z0-9.-]+(:[0-9]+)?/?", stock):
        warn(
            "voice",
            f"Alexa still sends her session to {VOICEURL}, where nothing listens, and"
            f" {SDKCONFIG} named no endpoint to put back. She cannot answer until"
            " AVSEndpoint is set by hand.",
        )
        return
    pending(detail=f"pointing Alexa back at {stock}", label="voice")
    shell(f"lipc-set-prop -s -q com.amazon.puffin AVSEndpoint {stock}")
    for _ in range(30):
        if endpoint() == stock:
            STATE.changed = True
            ok("voice", f"Alexa's session goes to {stock} again")
            return
        time.sleep(0.5)
    warn(
        "voice",
        f"AVSEndpoint did not read back as {stock}. If it is still {VOICEURL},"
        " nothing listens there and Alexa cannot answer.",
    )


def remote_md5(path: str) -> str:
    found = MD5_SHAPE.search(shell(f"md5sum {path}")[1])
    return found.group() if found else ""


def remove_fire_os_5_leftovers() -> None:
    listing = f"ls -d {' '.join(FIRE_OS_5_LEFTOVERS)} 2>/dev/null"
    found = [line for line in shell(listing)[1].split("\n") if line.startswith("/")]
    if not found:
        return
    shell(f"rm -rf {' '.join(found)}")
    left = [line for line in shell(listing)[1].split("\n") if line.startswith("/")]
    if left:
        warn(
            "Fire OS 5",
            "Could not remove what Fire OS 5 left:",
            *(f"  {path}" for path in left),
        )
        return
    STATE.changed = True
    ok("Fire OS 5", "removed what Fire OS 5 left:", *(f"  {path}" for path in found))


def remove_old_adb_key() -> None:
    if probe('"$(getprop ro.adb.secure)" = 1') == "no":
        warn(
            "adb",
            "ro.adb.secure is not 1, so tcp/5555 is a root shell with no key."
            + (
                " The next reboot ends that, with the root."
                if STATE.sealed
                else " The Dot was unlocked before firebreak v1.2.0 locked adb;"
                " docs/usage.md says how to lock it."
            ),
        )
    if STATE.sealed or probe(f"-f {ADB_KEYS}") == "no":
        return
    old = remote_md5(ADB_KEYS)
    removed = ADB_KEYS
    if old and remote_md5(ADB_COPY) == old:
        shell(f"rm -f {ADB_COPY}")
        removed += f" and its copy at {ADB_COPY}"
    shell(f"rm -f {ADB_KEYS}")
    if probe(f"-f {ADB_KEYS}") != "no":
        warn("adb key", f"Could not remove the old key file at {ADB_KEYS}.")
        return
    STATE.changed = True
    ok(
        "adb key",
        f"removed {removed}; set keys with the set_adb_keys action in Home Assistant",
    )


def remove_stage() -> None:
    shell(f"rm -rf {STAGE}")
    if probe(f"-e {STAGE}") != "no":
        warn(
            "API key",
            f"Could not confirm the staged key is gone from {STAGE}."
            " Remove it once the Dot is back:",
            f"  adb shell 'rm -rf {STAGE}'",
        )


def report_name(*, done: str, name: str, pid: str) -> None:
    running = running_name(pid)
    if running is None:
        warn(
            "daemon",
            f"Running as pid {pid}, but /proc/{pid}/cmdline was unreadable, so the"
            " running -name is unverified. "
            + ("Run this again" if STATE.sealed else "Reboot")
            + " if you changed it.",
        )
    elif running != name:
        warn(
            "daemon",
            ("" if STATE.sealed else "REBOOT REQUIRED: ")
            + f"pid {pid} runs with -name {running}, not {name}, and"
            " restarting did not change that."
            + (" Run this again." if STATE.sealed else ""),
        )
    else:
        ok("daemon", done)


def restart(name: str) -> None:
    wait_for_boot()
    old = overdub_pid()
    if old is None:
        fail("daemon", "adb went away before the restart check.")
    state = service_state()
    if not state:
        if old and (STATE.binary_changed or STATE.boot_changed):
            warn(
                "daemon",
                f"REBOOT REQUIRED: pid {old} runs what it started with. init has not"
                f" read {INIT} yet, so nothing here can restart it.",
            )
        elif old:
            report_name(done=f"running as -name {name}, pid {old}", name=name, pid=old)
        else:
            STATE.changed = True
            reboot_to_start(name)
        return
    stamp = shell(f"cat {APPLIED} 2>/dev/null")[1].split("\n")
    if (
        old
        and applied(old) in stamp
        and not STATE.boot_changed
        and running_name(old) == name
    ):
        report_name(done=f"running as -name {name}, pid {old}", name=name, pid=old)
        return
    STATE.changed = True
    pending(
        detail=f"restarting pid {old}" if old else "starting the boot loop",
        label="daemon",
    )
    if old:
        shell(f"kill {old}")
        wait_for(lambda: overdub_pid() != old, seconds=10)
    shell("stop overdub")
    if not wait_for(lambda: service_state() == "stopped", seconds=10):
        fail(
            "daemon",
            f"init still reports the service {service_state() or 'unknown'} 10"
            " seconds after stop overdub. A start now would do nothing, so none"
            " was sent. Run this again, or reboot.",
        )
    shell("start overdub")
    new = wait_for_pid(seconds=15)
    if new is None:
        fail("daemon", "adb went away during the restart check.")
    if not new:
        warn(
            "daemon",
            "Did NOT start. init started the boot loop, so the reason is in"
            " /data/local/tmp/overdub.log.",
        )
        return
    shell_ok(f"umask 077; echo '{applied(new)}' > {APPLIED}")
    done = (
        f"restarted as -name {name}, pid {old} -> {new}"
        if old
        else (f"started as -name {name}, pid {new}")
    )
    report_name(done=done, name=name, pid=new)


def restart_loop(name: str) -> None:
    wait_for_boot()
    old = overdub_pid()
    if old is None:
        fail("daemon", "adb went away before the restart check.")
    loops = loop_pids()
    if loops is None:
        fail("daemon", "adb went away before the restart check.")
    stamp = shell(f"cat {APPLIED} 2>/dev/null")[1].split("\n")
    if (
        old
        and loops
        and applied(old) in stamp
        and not STATE.boot_changed
        and running_name(old) == name
    ):
        report_name(done=f"running as -name {name}, pid {old}", name=name, pid=old)
        return
    STATE.changed = True
    pending(
        detail=f"restarting pid {old}" if old else "starting the boot loop",
        label="daemon",
    )
    STATE.loop_down = True
    if loops:
        shell(f"kill {' '.join(loops)}")
    old = overdub_pid() or old
    if old:
        shell(f"kill {old}")
    if not wait_for(lambda: loop_pids() == [] and is_stopped(), seconds=15):
        if loop_pids() is None or overdub_pid() is None:
            fail("daemon", "adb went away while the running daemon was being stopped.")
        fail(
            "daemon",
            "The running daemon did not stop within 15 seconds, so another was not"
            " started beside it. Run this again.",
        )
    shell(
        "echo -1000 > /proc/self/oom_score_adj\n"
        f"setsid {LOOP} </dev/null >/dev/null 2>&1 &"
    )
    new = wait_for_pid(seconds=15)
    if new is None:
        fail("daemon", "adb went away before the start was checked.")
    STATE.loop_down = False
    if not new:
        fail("daemon", f"Did NOT start. The reason is in {LOG}.")
    wait_for(lambda: probe(f"-s {SENDKEY}") == "yes", seconds=10)
    shell_ok(f"umask 077; echo '{applied(new)}' > {APPLIED}")
    report_name(done=f"started as -name {name}, pid {new}", name=name, pid=new)
    warn(
        "root",
        "Nothing starts overdub after a reboot or a power cut: this Echo's root ends"
        " there. Root it again, then run this again. The keys and the settings stay.",
    )


def run_foreground(command: list[str], *, env: dict[str, str]) -> int:
    handlers = {}
    for name in STOP_SIGNALS:
        if hasattr(signal, name):
            number = getattr(signal, name)
            handlers[number] = signal.signal(number, lambda *_: None)
    try:
        status = subprocess.run(command, check=False, env=env).returncode
    finally:
        for number, handler in handlers.items():
            signal.signal(number, handler)
    return 128 - status if status < 0 else status


def running_name(pid: str) -> str | None:
    code, running = shell(f"cat /proc/{pid}/cmdline")
    words = running.split("\0") if code == 0 else []
    if "-name" not in words or words.index("-name") + 1 >= len(words):
        return None
    return words[words.index("-name") + 1]


def serial_number(purpose: str) -> str:
    adb("start-server")
    code, out = adb("get-serialno")
    lines = [line for line in out.strip().split("\n") if line]
    if code != 0 or len(lines) != 1 or lines[0] == "unknown":
        fail(
            "adb",
            f"No single device to {purpose}:",
            *lines,
            "Set ANDROID_SERIAL to pick one.",
        )
    return lines[0]


def service_state() -> str:
    return shell("getprop init.svc.overdub")[1].strip()


def shell(command: str) -> tuple[int, str]:
    return adb("shell", command)


def shell_ok(command: str) -> str:
    code, out = shell(command)
    if code != 0:
        fail("adb", "A command on the device failed:", *out.strip().split("\n"))
    return out


def show(*lines: str, label: str, sign: str, stream: TextIO = sys.stdout) -> None:
    with contextlib.suppress(OSError):
        if STATE.pending:
            sys.stdout.write("\r" + " " * 79 + "\r")
            sys.stdout.flush()
            STATE.pending = False
        first = f"{sign} {label:<{LABEL}} "
        for line in lines or [""]:
            if line.startswith(" "):
                print(INDENT + line, file=stream, flush=True)
            else:
                print(
                    textwrap.fill(
                        line, 79, initial_indent=first, subsequent_indent=INDENT
                    ),
                    file=stream,
                    flush=True,
                )
            first = INDENT


def stage(*, directory: str, flag: str, label: str) -> None:
    made = adb(
        "shell",
        f"mkdir {directory} 2>/dev/null && chmod 700 {directory} && echo made",
    )[1]
    if "made" in made.split("\n"):
        setattr(STATE, flag, True)
    else:
        fail(
            label,
            f"{directory} already exists, so either another install is running or"
            " one was interrupted. Nothing was changed. If nothing else is running,"
            " remove it and try again:",
            f"  adb shell 'rm -rf {directory}'",
        )
    mode = first_field(start="d", text=adb("shell", f"ls -ld {directory}")[1])
    if mode != "drwx------":
        fail(
            label,
            f"The staging directory is {mode or 'missing'}, want drwx------. The key"
            " was not pushed. Nothing was changed.",
        )


def started_fire_os_6() -> bool:
    return fire_os().startswith("Fire OS 6") and booted()


def stop_interrupts() -> None:
    for name in STOP_SIGNALS:
        if hasattr(signal, name):
            signal.signal(getattr(signal, name), signal.SIG_IGN)
    if os.name == "nt":
        ctypes.windll.kernel32.SetConsoleCtrlHandler(None, True)  # ruff: ignore[boolean-positional-value-in-call]


def temp_file(text: str) -> str:
    handle, path = tempfile.mkstemp(prefix="overdub-")
    STATE.temp.append(path)
    with os.fdopen(handle, "w", newline="\n") as f:
        f.write(text)
    return path


def uninstall() -> None:  # ruff: ignore[complex-structure, too-many-branches, too-many-locals, too-many-statements]
    print(f"Removing overdub from {serial_number('uninstall from')}.")
    print()
    check_root()

    before = present()
    if before is None:
        fail("files", "Could not read the device, so nothing was changed.")
    pid = overdub_pid()
    if pid is None:
        fail("daemon", "adb went away before the kill.")
    STATE.changed = bool(before or pid)

    if not STATE.sealed:
        shell(
            f"mount -o rw,remount /\nrm -f {INIT} {' '.join(VOICECAS)}\n"
            "mount -o ro,remount /"
        )
    shell(
        f"rm -f {BOOT} {BOOT}.new {BINARY} {BINARY}.new {BINARY}.prev {TRIAL}"
        f" {FAILED} {KEY} {SENDKEY} {SENDKEY}.new-* {SENDPAIRS} {SENDPAIRS}.new-*"
        f" {SENDLAST}"
        f" {SENDLAST}.new-* {ADB_KEYS} {'' if STATE.sealed else ADB_COPY} {APPLIED}"
        f" {VOICEID}\n"
        f"rm -rf {STAGE}\n"
        "rm -f /data/local/tmp/overdub /data/local/tmp/s.sh /data/local/tmp/overdub.rc"
        f" {KEYUNWRAP} {BTSPEAKER} {' '.join(JAR_CACHES)}"
    )

    if pid:
        pending(detail=f"stopping pid {pid}", label="daemon")
        shell(f"kill {pid}")
        time.sleep(8)
    shell("stop overdub")
    if not STATE.sealed:
        if probe("-e /system/bin/lipc-get-prop") != "no":
            release_voice()
        elif probe("-e /system/bin/app_process") != "no":
            release_android_voice()

    shell(f"rm -f {LOG}\nrmdir /data/local/bin 2>/dev/null\ntrue")
    if STATE.changed:
        pending(detail="waiting for the supervisor's next cycle", label="files")
        time.sleep(6)

    left = present()
    if left is None:
        fail(
            "files",
            "Could not read the device back, so nothing here is confirmed removed."
            " Run this again with the Dot connected.",
        )

    for path in left:
        if path == LOG:
            show(
                f"STILL SUPERVISED: {LOG} came back after it was removed, so the"
                " boot loop is still running. ps shows it as bare sh rather than"
                " the script it runs. "
                + (
                    "Run this again. Do not reboot: that ends this Echo's root."
                    if STATE.sealed
                    else "adb shell 'stop overdub' ends it, and so does a reboot."
                ),
                label="supervisor",
                sign=mark("fail"),
                stream=sys.stderr,
            )
        else:
            show(
                f"STILL PRESENT: {path}",
                label="files",
                sign=mark("fail"),
                stream=sys.stderr,
            )
    if not STATE.sealed and not re.search(
        r"^\S+ / \S+ ro[,\s]", shell("cat /proc/mounts")[1], re.MULTILINE
    ):
        warn(
            "files",
            "/ did not remount read-only after removing the init service. A reboot"
            " mounts it read-only again.",
        )
    if not left:
        ok(
            "files",
            "removed " + ", ".join(path.rsplit("/", 1)[1] for path in before)
            if before
            else "none installed",
        )

    still = overdub_pid()
    if still is None:
        fail("daemon", "adb went away during the check.")
    if still:
        if left:
            reason = (
                "Things above are still on the device, so it will start again, at the"
                " next respawn or the next boot. Fix those and run this again."
            )
        else:
            reason = (
                "The kill did not take, but nothing starts it again: the boot script"
                " and the binary are both gone. Run this again to stop it."
            )
        show(
            f"STILL RUNNING as pid {still}. {reason}",
            label="daemon",
            sign=mark("fail"),
            stream=sys.stderr,
        )
    else:
        ok("daemon", "stopped" if pid else "was not running")
    if left or still:
        print(file=sys.stderr)
        print("Uninstall incomplete.", file=sys.stderr)
        sys.exit(1)

    answer = shell(
        "live() {\n"
        "  for p in $(pidof $1); do\n"
        '    f=$(ls -l /proc/$p/fd 2>/dev/null | grep " /dev/input/event")\n'
        '    [ -n "$f" ] || return 1\n'
        '    echo "$f" | grep -q "(deleted)" && return 1\n'
        "  done\n"
        '  [ -n "$(pidof $1)" ]\n'
        "}\n"
        "for pair in acebuttond:acebuttond usagestat_protod:ace_usagestat_protod; do\n"
        "  s=${pair%%:*}; b=${pair#*:}\n"
        '  [ "$(getprop init.svc.$s)" = running ] || continue\n'
        "  live $b && continue\n"
        "  old=$(pidof $b)\n"
        "  setprop ctl.restart $s || { echo failed $s; continue; }\n"
        "  i=0\n"
        "  while [ $i -lt 50 ]; do\n"
        '    [ "$(pidof $b)" != "$old" ] && live $b && break\n'
        "    sleep 0.1; i=$((i + 1))\n"
        "  done\n"
        "  [ $i -lt 50 ] && echo restarted $s || echo failed $s\n"
        "done; echo checked"
    )[1].split("\n")
    restarted = [line.split()[1] for line in answer if line.startswith("restarted ")]
    failed = [line.split()[1] for line in answer if line.startswith("failed ")]
    if "checked" not in answer or failed:
        warn(
            "buttons",
            " and ".join(failed or ["The key readers"])
            + " did not come back onto the real keys. They may still read the clone"
            " the daemon removed, burning CPU. Run this again.",
        )
    elif restarted:
        ok("buttons", " and ".join(restarted) + " restarted onto the real keys")
    else:
        ok("buttons", "no key reader held the removed clone")

    closed = []
    for port in (API_PORT, SENDSPIN_PORT):
        rule = f"-i wlan0 -p tcp --dport {port} -j ACCEPT"
        deleted = shell(
            f"while iptables -w -C INPUT {rule} 2>/dev/null; do\n"
            f"  iptables -w -D INPUT {rule} || break\n"
            "  echo deleted\n"
            "done"
        )[1].split("\n")
        answer = shell(f"iptables -L INPUT -n | grep {port}; echo checked")[1].split(
            "\n"
        )
        found = [line for line in answer if f"dpt:{port}" in line]
        if "checked" not in answer:
            found = ["could not read the chain back"]
        if found:
            warn(
                "firewall",
                f"The tcp/{port} rule is still in the INPUT chain:",
                *[f"  {line}" for line in found],
                "Nothing listens behind it now. Run this again to remove it.",
            )
        elif "deleted" in deleted:
            closed.append(f"tcp/{port}")
        STATE.changed |= "deleted" in deleted
    voice_rules = [
        f"{chain} -{side} lo -p tcp -m multiport --ports {VOICE_PORT} -j ACCEPT"
        for chain, side in (("INPUT", "i"), ("OUTPUT", "o"))
    ]
    deleted = shell(
        "".join(
            f"while iptables -w -C {rule} 2>/dev/null; do\n"
            f"  iptables -w -D {rule} || break\n"
            "  echo deleted\n"
            "done\n"
            for rule in voice_rules
        )
        + "".join(
            f"iptables -w -C {rule} 2>/dev/null && echo left\n" for rule in voice_rules
        )
        + "echo checked"
    )[1].split("\n")
    if "checked" not in deleted or "left" in deleted:
        warn(
            "firewall",
            f"The loopback rules for tcp/{VOICE_PORT} may still be in the chains.",
            "Nothing listens behind them now. Run this again to remove them.",
        )
    elif "deleted" in deleted:
        closed.append(f"tcp/{VOICE_PORT} on lo")
    STATE.changed |= "deleted" in deleted
    hybrid_rule = f"OUTPUT ! -o lo -m owner --uid-owner {HYBRID_UID} -j REJECT"
    deleted = shell(
        f"while iptables -w -C {hybrid_rule} 2>/dev/null; do\n"
        f"  iptables -w -D {hybrid_rule} || break\n"
        "  echo deleted\n"
        "done\n"
        f"iptables -w -C {hybrid_rule} 2>/dev/null && echo left\n"
        "echo checked"
    )[1].split("\n")
    if "checked" not in deleted or "left" in deleted:
        warn(
            "firewall",
            "Amazon's hybrid engine may still be cut off from the network.",
            "Run this again to remove the rule that does it.",
        )
    elif "deleted" in deleted:
        closed.append("the hybrid engine's cut")
    STATE.changed |= "deleted" in deleted
    if closed:
        ok("firewall", "closed " + ", ".join(closed))
    elif not STATE.warned:
        ok("firewall", "no overdub rules open")

    cleared = shell(
        "for f in /data/property/persist.overdub.*; do\n"
        '  [ -e "$f" ] || continue\n'
        '  setprop "${f##*/}" ""\n'
        '  rm -f "$f"\n'
        '  [ -e "$f" ] || echo cleared\n'
        "done"
    )[1].split("\n")
    STATE.changed |= "cleared" in cleared
    answer = shell(f"getprop {SENDFLAG}; echo checked")[1].split("\n")
    value = [line for line in answer if line not in {"checked", ""}]
    if "checked" not in answer:
        warn("settings", f"Could not read {SENDFLAG} back; it may still be set.")
    elif value:
        warn(
            "settings",
            f"{SENDFLAG} is still set to {value[0]}. It only decides whether a"
            " future install starts Sendspin switched on.",
        )
    else:
        ok(
            "settings",
            "persist.overdub.* cleared" if "cleared" in cleared else "none set",
        )

    if not STATE.changed:
        print()
        print(
            "Nothing removed; see the warning above."
            if STATE.warned
            else "Already uninstalled; nothing to remove."
        )
        return

    for paragraph in (
        (
            "Home Assistant can no longer talk to this device: the API key it was"
            " configured with is gone. Installing again generates a NEW key and"
            " prints it once. Give that to the ESPHome integration, which asks for"
            " it when the handshake fails."
        ),
        (
            f"{ADB_COPY} was left alone: on this Echo it can hold the only key that"
            " opens adb. Remove any key that was set from Home Assistant by hand."
        )
        if STATE.sealed
        else (
            f"The adb keys set from Home Assistant are gone with {ADB_COPY}, so adb"
            " falls back to the system's own: it stays on, as firebreak left it, and"
            " only the computer that unlocked the Dot gets in, by its key in"
            " /adb_keys."
        ),
    ):
        print()
        print(textwrap.fill(paragraph, 79))
    print()
    print("Overdub uninstalled. The action button belongs to Alexa again.")


def usage(message: str) -> NoReturn:
    print(f"overdub-installer: {message}", file=sys.stderr)
    sys.exit(2)


def wait_for(ready: Callable[[], bool], *, seconds: float) -> bool:
    deadline = time.monotonic() + seconds
    while not ready():
        if time.monotonic() > deadline:
            return False
        time.sleep(0.5)
    return True


def wait_for_boot() -> None:
    if booted():
        return
    pending(detail="waiting for the Dot to finish booting", label="daemon")
    if not wait_for(lambda: bounded(booted), seconds=MOVE_WAIT):
        fail(
            "daemon",
            f"The Dot did not finish booting within {MOVE_WAIT} seconds. Nothing was"
            " restarted or rebooted.",
        )


def wait_for_pid(*, seconds: float) -> str | None:
    pid: str | None = None

    def found() -> bool:
        nonlocal pid
        pid = None
        pid = overdub_pid()
        return bool(pid)

    wait_for(lambda: bounded(found), seconds=seconds)
    return pid


def warn(label: str, *lines: str) -> None:
    STATE.warned = True
    show(*lines, label=label, sign=mark("warn"))


def x25519_ladder_step(
    x_2: int, z_2: int, x_3: int, z_3: int
) -> tuple[int, int, int, int]:
    prime = X25519_PRIME
    add_2 = x_2 + z_2
    add_2_squared = add_2 * add_2 % prime
    subtract_2 = x_2 - z_2
    subtract_2_squared = subtract_2 * subtract_2 % prime
    difference = add_2_squared - subtract_2_squared
    cross_left = (x_3 - z_3) * add_2 % prime
    cross_right = (x_3 + z_3) * subtract_2 % prime
    return (
        add_2_squared * subtract_2_squared % prime,
        difference * (add_2_squared + X25519_A24 * difference) % prime,
        pow(cross_left + cross_right, 2, prime),
        X25519_BASE * pow(cross_left - cross_right, 2, prime) % prime,
    )


def x25519_public(private: bytes) -> bytes:
    clamped = bytearray(private)
    clamped[0] &= 248
    clamped[31] &= 127
    clamped[31] |= 64
    scalar = int.from_bytes(clamped, "little")
    x_2, z_2, x_3, z_3 = 1, 0, X25519_BASE, 1
    swap = 0
    for bit_index in reversed(range(255)):
        bit = (scalar >> bit_index) & 1
        swap ^= bit
        if swap:
            x_2, x_3, z_2, z_3 = x_3, x_2, z_3, z_2
        swap = bit
        x_2, z_2, x_3, z_3 = x25519_ladder_step(x_2, z_2, x_3, z_3)
    if swap:
        x_2, z_2 = x_3, z_3
    prime = X25519_PRIME
    return (x_2 * pow(z_2, prime - 2, prime) % prime).to_bytes(32, "little")


def yes_no(text: str) -> str | None:
    for line in text.split("\n"):
        if line in {"yes", "no"}:
            return line
    return None


if __name__ == "__main__":
    main()
