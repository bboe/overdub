# Things that fail silently

Every entry here reports success and does the wrong thing. Read the section
covering whatever you are about to touch.

## Install and build

- Nothing executes the scripts: gofmt, vet, the tests and shellcheck only
  read them. CI asserts every tracked `.sh`, and each Python script in
  `deploy/`, is `100755`.
- The installer asks two questions separately: does `build.sh` **exist**, and
  is it executable. Merged, a source tree with stripped mode bits
  (`core.fileMode=false`, an unpacked archive) takes the prebuilt branch,
  installs a stale `build/overdub`, and prints `binary verified`.
- `cp` onto the running binary fails with ETXTBSY, but toolbox `cp` exits 0,
  and `adb shell` exits 0 whatever happened remotely, so no exit status catches it.
  The binary goes in by rename, and its md5 is read back.
- Compare by hash, never by size. Go's VCS stamp (commit, timestamp, dirty flag)
  is fixed-length, so different source gives the same size. `build.sh` pins
  `-buildvcs=false`.
- One tree gives one set of bytes, from any directory, with or without `.git`,
  dirty or clean. `OVERDUB_VERSION` is empty unless the release job sets it.
- A release binary and a local build of the same tag differ: the runner's NDK
  is not yours. The published hash identifies the release.
- The `-L` that `build.sh` hands cgo for its `libpthread` stubs must stay
  relative. An absolute path enters cgo's action hash, so two directories give
  two binaries. The `cd` at the top makes the relative path resolve.
- A reproducible binary cannot say what it was built from. `git checkout`
  carries modified files across a branch change, so the build is not the
  branch, and every check downstream passes on the wrong binary.
- `overdub.rc` is the only reason anything runs. The installer writes it to
  `/system/etc/init` with `/` remounted read-write. A remount that fails leaves
  the `cp` failing, and the Dot does not start the daemon after its next
  reboot, with no log. The file's md5 is read back, as is the boot script's.
- init reads `.rc` files only at boot. A service defined in a file written
  later does not exist yet: `start overdub` does nothing and says nothing, and
  `init.svc.overdub` reads empty.
- The restart check tells a failed `adb` from an empty `ps`. Otherwise a pulled
  cable reads as no pid, which is also what "nothing supervised the daemon"
  prints.
- `deploy/overdub.sh` is pushed with LF line ends whatever the checkout has. A
  Windows checkout with `core.autocrlf` gives CRLF, and the Dot's shell would
  then run the daemon as `-name kitchen\r`, which fails its name check.
- The installer hands `adb shell` one string. Windows rebuilds the argument
  from a command line, and a single string survives that unchanged. The
  install and uninstall scripts it replaced ran this way on macOS, Linux and
  Windows, as `su -c` and a quoted command on Fire OS 5; on Fire OS 6 adb is
  root and the string is the command alone.

## The cache partition

- On a Dot whose `cache` holds no filesystem, a firebreak run succeeds and the
  Dot then cannot boot. `fs_mgr_mount_all` fails in init's `on fs`, so
  `post-fs-data` and `class_start main` never run: `zygote`, `netd` and
  `installd` have no `init.svc.*` property at all, while every `class core`
  service is up. So the Dot answers adb as root, `su` works, `/system` is
  mounted and read correctly -- and `sys.boot_completed` never arrives. It reads
  like a bad `/system` or a slow first boot. The reason is in dmesg, not logcat:
  `e2fsck: Bad magic number in super-block`, then `fs_mgr: Failed to mount an
  un-encryptable or wiped partition`, then `fs_mgr_mount_all returned unexpected
  error 255`.
- In firebreak, `amonet-biscuit-v2.0.0` wipes cache and `stock` formats it.
  `amonet-biscuit-v1.1.0` and `amonet-biscuit-v1.1.0-bboe` format userdata
  only, so a cache damaged before a run survives it.
- firebreak's
  [docs/rooting.md](https://github.com/bboe/firebreak/blob/main/docs/rooting.md)
  has what each run writes, `--write-test` included.

## Paths and uids

- `/data/local/bin` must be `0700`, and `mkdir -p` keeps whatever mode an
  earlier install left. The installer chmods it and reads the mode back.
- `adb push` does not carry the local mode, and `/data/local/tmp` is `0771`, so
  a `0600` key lands `0666` and any uid can reach it by name. The installer
  stages secrets through a `0700` directory of its own, then removes it. The
  binary and the boot script are not secret and use the shared directory.
- There is no `/etc/resolv.conf`, so every Go lookup fails against `::1` with
  "connection refused". `internal/device` reads `dhcp.wlan0.dns1` and
  `dhcp.wlan0.dns2`, then `net.dns1` and `net.dns2`, and builds its own
  resolver. Fire OS 6 sets no `net.dns1`; Fire OS 5 set it.

## logcat followers

- `internal/alexa` follows logcat in a child process, for the focus watcher. A
  restart kills the daemon before its deferred `Kill` runs, so each child used
  to be left running under init: one more `logcat` process per watcher per
  restart, for the rest of the boot.
- Each child is started with `Pdeathsig: SIGKILL`, so the kernel kills it when
  the daemon goes. A daemon killed with `kill` left no `logcat` behind.

## Key readers on Fire OS 6

- `acebuttond` and `ace_usagestat_protod` open the input nodes once and keep a
  destroyed one. After a daemon restart they poll the old clone's dead
  descriptor, burn CPU, and never open the new clone, so an action press
  passed on reaches nothing. The daemon restarts both after making its clone.
  docs/button.md has the measurements.
- Any destroyed node does it, not only the clone. A Bluetooth speaker's
  `AVRCP` node goes at the disconnect, so the daemon restarts a reader holding
  any destroyed `/dev/input` node, on an inotify watch of the directory.
- Every `acebuttond` restart plays the privacy earcon, so a restart moves the
  speaker's `AVRCP` node out of `/dev/input` until the readers settle, and
  they never hold it. docs/button.md has the chain.

## The firewall

- FireOS runs iptables with `INPUT policy DROP` and a port allowlist without
  `tcp/6053`. Home Assistant then times out adding the device, with **nothing in
  the daemon log**: the SYN never reaches userspace.
  `internal/device/firewall.go` opens the port.
- `iptables -L INPUT -n -v | grep 6053` shows a packet counter, which tells
  "the device dropped it" from "the network did".
- `AllowTCP` checks and then appends. The API's re-assert, network adb and the
  Sendspin switch all call it, so two concurrent calls could both append, and
  one `-D` would leave an ACCEPT behind. `chainMu` covers both mutations.
- `DenyTCP` deletes until iptables reports no match, at most 16 times. An
  iptables that answered 0 for a no-op delete would otherwise spin holding
  `chainMu`, and `tcp/6053` would not be re-asserted.
- `OUTPUT` has policy `DROP` too, and loopback is not always let through. On
  biscuit it held `-o lo -j ACCEPT`; on donut, 8 minutes after a cold boot, it
  did not. PuffinApp's SYN to the relay then sat in `SYN_SENT`, Alexa read
  `PENDING`, and neither log said why. The relay holds its own `INPUT` and
  `OUTPUT` rules for tcp/8443 on `lo`, matched with `multiport --ports` so
  both directions pass, and re-asserts them every 30 seconds.
- `tcp/8928`'s rule goes in **after** the listener binds. A rule for a port
  nothing listens on is re-asserted every 30 seconds for the rest of the boot.
  The API needs no such order: a failed bind there exits the daemon.
- `-w` here takes no seconds argument and waits on the xtables lock
  indefinitely, and netd holds that lock constantly. So every call has a
  10-second deadline, and a failed re-assert is logged once until it succeeds.

## Startup races the network

A warm restart hides all of this.

| Uptime | What is true |
|---|---|
| 0-15 seconds | `wlan0` does not exist |
| ~26 seconds | `sys.boot_completed`, boot script runs, daemon starts |
| later | netd rebuilds the INPUT chain, discarding our rule |

- Setup that depends on the network must wait or re-assert, never run once. On
  a cold boot the daemon waited 15 seconds for `wlan0`, and its rule was gone
  by 49 seconds and back by 64.
- The 30-second re-assert leaves a gap. Across one reboot the rule went in at
  25 seconds, was gone by 30, and was back at 57, and the mDNS announcement
  went out at 36. So the rule is asserted once more immediately before
  announcing; docs/sendspin.md has the order.
- A repeated announcement with the same data is a refresh, not news, so the
  responder cannot fix that for a peer that already holds the records. The
  client's retry must. Home Assistant reconnects on a timer; Music Assistant
  gives up permanently after about 8.5 minutes.

## What a peer can spend

- A peer causes every line the API logs. `%q` renders a frame of `\xff` at 4
  times its size on 1 line: one `HelloRequest` wrote 131,207 bytes.
- The boot script truncates the log only at boot and every 20th restart, and a
  peer never makes the daemon exit.
- `internal/untrustedlog` holds the limits: peer strings cut to 64 bytes before
  quoting, every line cut at 512 bytes, 20 peer lines a minute, and 5,000 for
  the run. `Cut` is the call site's job; peer bytes inside an error formatted
  with `%v` are bounded only by the 512-byte line cut.
- Counters are per `Log`, so each subsystem has its own budget and the disk
  sees the sum.
- A library can log past all of this. `mewkiz/flac` writes to the standard log
  for 2 sample-rate codes, so a FLAC frame's codes are checked before it is
  decoded. docs/sendspin.md has the rest.
- The rate alone is not enough: 21 lines a minute at the measured 311-byte
  worst case is 9 MB a day. After the 5,000th line one line says so, and then
  nothing a peer does is logged until restart, not even a dropped count.
- An empty pre-shared key is no key. `flynn/noise` reads an empty
  `PresharedKey` as no psk modifier, so `NNpsk0` becomes `NN` and every peer
  completes the handshake. The first handshake message is 48 bytes with a
  32-byte key and 32 bytes with none. `noiseAccept` checks the key length;
  `TestAServerWithNoKeyRefusesEveryone` fails without that check.
- There is no peer allowlist: ESPHome has none. Any host that can route to the
  Dot can hold one of the 8 slots until the handshake wait expires, and 8 such
  hosts keep Home Assistant out. Past the slot, everything needs the key.
- Two frames are indexed right after they are measured, and a peer with no key
  reaches the first: an empty second handshake frame read at `[0]`, and a
  decrypted message under 4 bytes sliced for its header. A panic there restarts
  the daemon 5 seconds later with the button ungrabbed, so a repeated empty
  frame is a restart loop. Each guard has a test that panics without it.

## mDNS and adb

- udp/5353 needs no rule: the stock INPUT chain accepts it, because Alexa runs
  her own mDNS. Her sockets are why the responder sets `SO_REUSEADDR` and
  `SO_REUSEPORT` before binding; without both the bind fails.
- `adb` merges the device's stderr into its stdout, so any read-back can carry
  a line of noise. A linker warning from `su` prepended to a key file makes it
  decode to nothing. No deploy script compares the whole stream to a literal:
  each matches the shape it expects, and a read that decides something ends
  with a word of its own, so silence and "no" differ.

## What adb will carry

Binary from the host goes by `adb push`, binary from the Dot by
`adb exec-out`, and `adb shell` carries only text whose shape is checked. A
transfer added any other way breaks on Windows and says nothing.

- A Windows adb reads its own stdin in text mode, where 0x1a ends the file, so
  `adb shell` truncates a stream there. Every other byte survives.
- Outbound, `adb shell` on Windows expands LF to CRLF.
- `exec-in` is binary-safe, but it returns before the Dot has finished and
  reports no status at all: `exec-in 'exit 7'` answers 0.
- The installer pushes the binary, the boot script, the `.rc` file and the
  keys. It reads back only text: md5s, modes, keys and a word of its own.
- firebreak's
  [docs/rooting.md](https://github.com/bboe/firebreak/blob/main/docs/rooting.md#what-adb-shell-carries)
  has the measurements, and the one write that puts a stream on `adb shell`'s
  stdin.

## Tests and emulation

- qemu-user's socket options depend on the build. Under `qemu-arm-static` on
  x86-64 (CI), *setting* `IP_MULTICAST_IF` fails with `protocol not available`.
  Under Docker's `linux/arm/v7` and `linux/arm64` it succeeds.
  `IP_ADD_MEMBERSHIP`, one line earlier, succeeds everywhere.
- Linux refuses `getsockopt(IP_MULTICAST_IF)` with `ENOPROTOOPT`, on native
  arm64 too. So no test can assert the one option whose loss sends replies out
  of the wrong interface. `SO_REUSEADDR`, `SO_REUSEPORT` and group membership
  are read back and checked.
- Tests that need a real multicast socket skip on `ENOPROTOOPT`, and each
  read-back assertion skips on its own. The Dot runs ARM natively and never
  meets this.

## evdev and syscalls

- `os.File.Fd()` calls `pfd.SetBlocking()`. After that, `Close()` cannot
  interrupt a `Read` blocked on the file: the reader holds a goroutine, a
  thread and the fd, and later acts on an event meant for the next owner.
  Through `SyscallConn().Control`, the blocked read returns
  `file already closed`.
- So every ioctl on an evdev descriptor in `internal/evdev` goes through
  `Control`. This is a package rule, because one call through `Fd()`
  reintroduces the hang. `/dev/uinput` uses `Fd()` safely: nothing reads it.
- A pointer converted to `uintptr` for a syscall must be converted in that
  syscall's own argument list, in the same *frame*. Elsewhere the compiler
  stops tracking it, and a stack move leaves the integer naming freed memory.
  `ioctlPtr` takes an `unsafe.Pointer` and converts it in the call. `go vet`'s
  `unsafeptr` check flags only the reverse conversion.

## The device name

- `-name` is required, has no default, and must be unique. The daemon checks it
  as well as the installer, because the binary can be run by hand.
- A fixed default would give every Dot the same name. Home Assistant prefixes
  every entity id with it, so adding a second Dot stops in a conflict menu.
- A MAC-derived default invents an identity ESPHome deliberately lacks: ESPHome
  fails the compile without a `name:`.
- `friendly_name` is sent equal to `name`. Without it Home Assistant logs an
  INFO line on every connect, and the discovery card shows one string.
- `name` is not derived from a display name. The identity is pinned at first
  connect and the label is cosmetic, so a derived name turns a cosmetic edit
  into a breaking change. Slugifying is also lossy: "Alexa's Dot" and "Alexas
  Dot" both become `alexas-dot`.

## Two volumes on Fire OS 6

- audiod's `MainVolume` and Alexa's `AvsVolume` read the same until something
  writes `MainVolume` directly. That write is silent and lands, and Alexa keeps
  her old level: the Dot played at 54 while she held 47.
- The keys step from audiod's level, so they hide it. A voice command does not:
  "Alexa, volume up" then took the Dot from 54 down to 40.
- So every set goes through `AvsVolume`, and audiod follows. docs/api.md has
  what that costs. The one direct write repeats the level both already hold, for
  a Bluetooth speaker.

## Alexa's session

- If the daemon is not running, `AVSEndpoint` still points at it and Alexa
  cannot answer at all. PuffinApp keeps the value in
  `/data/avs/resources/miscDatabase.db`, so it outlives a reboot. The daemon
  puts it back at a clean shutdown, but init stops a service with SIGKILL, so a
  restart or a crash leaves it on the relay until the next daemon takes it
  again, or puts it back when its own relay does not start.
- On cupcake the saved gateway in Alexa's own `miscDatabase.db` does the same.
  Clearing `persist.amazon.scl.host` reads as an undo and is not one.
  docs/voice.md has the way back.
- `/` is remounted for one write and put back in a deferred call, so a failed
  write does not leave the partition writable for the rest of the boot.
- The files the daemon adds under `/system` always land under the same names,
  because each name is a hash of a subject that never changes. A test pins
  them, and `--uninstall` names them directly.
- A certificate under the right name is not proof of trust. One from an earlier
  identity has the same name, and the daemon's umask of 077 wrote the first ones
  `0600`. So a file is trusted only when it holds this identity's certificate
  and reads `0644`.
- PuffinApp is slow to answer LIPC while its session changes. On biscuit a
  `lipc-get-prop` of `AVSEndpoint` overran the 1-second budget the volume reads
  use, at the daemon's start and again right after the write. The endpoint's
  reads and its write take 10 seconds each, and a read that fails during the
  read-back is tried again until the read-back's 15 seconds run out.
- A path in `--uninstall`'s sweep list that a later step removes aborts the run:
  the sweep sees it, reports STILL PRESENT, and the steps after it never happen.
  The same ordering costs `rmdir /data/local/bin`, which has to come after
  everything that lives in there.
- Holding back the `Recognize` does not keep a turn from Amazon. PuffinApp
  also sends it to the hybrid engine, which reaches Amazon on its own
  connection, and Amazon answers on the session's downchannel. The relay's
  log reads as a clean intercept. The tell is in logcat: a `Speak` added to
  the `DirectiveGroup` for a turn the relay answered. `intercept` cuts the
  engine off; docs/voice.md has the measurements.
- A test that waits on this session needs a deadline of its own. The failure it is
  written to catch does not answer slowly, it does not answer at all, so a test
  without one hangs instead of failing.

## Bluetooth and Wi-Fi share the radio

- With a speaker connected, a weak Wi-Fi link collapses. At -75 dBm on 5 GHz,
  a 54 Mbps link, TCP connects to the Dot took 126 ms at the median and 858 ms
  at the 90th percentile, against 6 ms with the speaker off.
- Sendspin chunks then arrived up to 7.9 seconds late, and whole 30-second
  windows placed nothing, while a Dot in the same group got every chunk on
  time.
- Nothing names Wi-Fi. The log reads chunks due between -3.0 and -0.4 seconds
  ahead, and the socket's receive queue sits at 0: the daemon reads what
  arrives.
- FireOS 5 does not roam. A Dot carried to another room stayed on its old
  access point at -87 dBm with one at -55 dBm in the room. `svc wifi disable`
  then `svc wifi enable` joined the near one in 14 seconds, and connects with
  the speaker on then took 34 ms at the median.

## A2DP on Fire OS 6

- The 2 sections after this one were measured on Fire OS 5, whose stack was
  Android's. Fire OS 6's is Amazon's `btmanagerd`, and neither tell appears in
  its log: no `sbc rate` line, no `Audiopath start failed`, no AVRCP dump.
- A good connect logs `a2dp_src_co:: set_conn_state:: state:2, str:1:<address>`
  from `ACEBT-HAL`, then `PuffinApp` sends `Bluetooth:StreamingStarted`.
- Alexa can drop a speaker herself. One disconnected 10 seconds after its
  first connect, with `btm_sec_disconnected ... reason:22`, the local host's
  own disconnect, and Alexa then sent `Bluetooth:DisconnectDevicesSucceeded`.
  The cause is not known.
- A live capture on Fire OS 6:

```
adb logcat -v time -s ACEBT-HAL:V ACEBT-Manager:V ACEBT-A2DP-SM:V bt_btif:V \
  bt_btm_sec:V > bt.log
```

## A2DP with a zero SBC configuration

- A speaker can pair, read `Device Connected`, follow the volume keys, show
  `bluetooth` in `output_device`, and play nothing: SBC negotiated to zero.
  `dumpsys audio` reads as working.
- The tell is in logcat only: at connect, then several times a second.

```
W/bt-btif: btif_media_task get sbc rate = 0 kps
E/bt-btif: ERROR btif_get_num_aa_frame Unsupported transcoding format 0x0
```

- Reconnecting does not clear it; a reboot does (`sbc rate = 328 kps`). Grep a
  connect for `sbc rate` to tell this from a Dot that cannot do A2DP.

## A speaker left paused

- A speaker can connect at 328 kbps and play nothing, earcons included, while
  AudioFlinger writes to the A2DP output at real time: about 17 writes of
  2,560 frames a second. `dumpsys audio` reads as working.
- The tell is AVRCP in `dumpsys bluetooth_manager`: `mCurrentPlayState` held
  at `state=2`, paused. It follows A2DP: paused when the link drops during
  playback, and `state=3`, playing, when a reconnect resumes. Stuck, it stayed
  paused from 1 such drop through every later connect. `mLastStateUpdate` is
  the uptime, in ms, of its last change.
- Restarting the daemon does not clear it. Killing `com.android.bluetooth` as
  root does: it restarts itself, and the speaker reconnects in about 20
  seconds.
- Seen once, with a JBL Go 3. The trigger is not known: the same drop during
  playback, repeated, did not cause it.
- Another silent connect fails before that. `audio_a2dp_hw` logs `Audiopath
  start failed` every 15 seconds and no `sbc rate` line follows. Seen 2 times
  in about 9 connects; turning the speaker off and on cleared it once. 1 such
  line right after `Remote initiated A2DP Disconnect` is ordinary.
- A good connect logs `sbc rate = 328 kps` about 0.75 seconds after
  `A2dpStateMachine` logs `Enter Connected`.
- `logcat -d` run later has lost these lines. The Bluetooth process logs
  `GKI_LINUX` every 100 ms, so logd prunes its lines first. Start a live
  capture before reproducing:

```
adb logcat -v time -s A2dpStateMachine:V bt-btif:V audio_a2dp_hw:V \
  BluetoothA2dpServiceJni:V bt-l2cap:V > bt.log
```
