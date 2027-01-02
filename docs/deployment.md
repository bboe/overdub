# Deployment

## The name and the boot script

- The device name is an argument to the installer, not an edit to the tracked
  boot script. A name kept there is one `git checkout` from empty, and the next
  install pushes that over a working Dot. The running supervisor still holds the
  old arguments, so nothing fails until the next reboot.
- init runs the boot script, through `deploy/overdub.rc` in
  `/system/etc/init`. It is a `oneshot` service started on
  `sys.boot_completed`, so init never restarts it, and the script's own loop
  restarts the daemon.
- The loop runs in the foreground, so the service is the loop: `stop overdub`
  kills it, and `init.svc.overdub` reads `running` for as long as it runs. A
  loop backgrounded from a oneshot service would outlive the service, and init
  would report it stopped.
- The service runs `/system/bin/sh` with `seclabel u:r:adbd:s0`. SELinux
  enforces on Fire OS 6. init may not execute a file in `/data`
  (`shell_data_file`), and may not start a service in `su`. `adbd` and `su`
  are the only permissive domains, and init may start a service in `adbd`, so
  the shell starts there and runs the binary from `/data`. Each denial is
  logged as `permissive=1` and allowed.
- On cupcake the daemon has to leave `adbd`. A permissive domain may call
  anything, but the servers that answer it are not permissive: `audioserver`
  may not call back into `adbd`, and `system_server` may not write to its pipe.
  AudioFlinger then refused the track, and `dumpsys audio` answered 0 lines.
  Both are logged as `permissive=0`, with `tcontext=u:r:adbd:s0`. The policy
  lets them answer `su`, so the daemon replaces itself through
  `runcon u:r:su:s0` as it starts. It does so once, and logs a move that did
  not take.
- The boot script cannot do this. An update from Home Assistant refuses a
  release whose boot script is not the Dot's, so a line added there for cupcake
  would stop that update on every model.
- `runcon` cannot run the binary itself: `/data` is mounted `nosuid`, where an
  exec may not change domain, and it fails with `Permission denied`. So it runs
  `/system/bin/sh`, which then runs the binary in the domain it is already in.
- `/system` is read-only and verity is off: firebreak's Fire OS 6 unlock turns
  it off. The installer remounts `/` read-write to write the `.rc` file and
  remounts it read-only after. Fire OS 6 mounts system as root, so the remount
  is of `/`.
- init reads its `.rc` files only at boot. A first install has no overdub
  service, and neither does a Dot whose `/system` was replaced. When init has
  none and no daemon runs, the installer reboots the Dot, as it does after a
  move from Fire OS 5, and waits for the daemon.
- A Dot that is still booting has no service yet either: init starts it on
  `sys.boot_completed`. So the installer waits for that before it decides to
  reboot.
- A network serial needs no `adb connect`. In one run, adb reconnected by
  itself 37 seconds after the reboot.
- After that, the installer restarts the service: a SIGTERM to the daemon, so
  its handler withdraws the mDNS records and keeps the Sendspin delay, then
  `stop overdub`, a wait for `init.svc.overdub` to read `stopped`, and
  `start overdub`. The new boot script is read when the service starts, so a
  rename applies at once.
- The wait matters. `stop` returns before init reaps the loop, and a `start`
  that arrives first finds the service still running and does nothing; the
  reap then leaves it stopped.
- It restarts whenever the running daemon may not match what is installed: no
  applied stamp for it, a changed boot script, or a running `-name` other than
  the one pushed, read from `/proc/<pid>/cmdline`. So a rename run that died
  part way is finished by the next run.
- A changed `.rc` file is different: init keeps the definition it read at
  boot, so the installer prints `REBOOT REQUIRED` when it replaces one with
  other contents. Writing one where none was, after an uninstall, warns of
  nothing: init holds the definition the removed file gave it at boot, and
  nothing on the Dot records what that file said. If the reinstall changed
  `overdub.rc`, reboot.
- Every remount is read back from `/proc/mounts`, and a `/` left read-write is
  reported. A reboot mounts it read-only again.
- The boot script is thin on purpose. It supplies the name and the rollback;
  the daemon does everything else.
- It is replaced by rename, as the binary is. The service's shell reads it as it
  runs, so a copy over it would leave the shell at its old offset in the new
  text when the loop exits.
- The service started 12.7 seconds into a boot, about when
  `sys.boot_completed` came. The daemon waits up to 60 seconds for its input
  node.
- An update would replace `/system` and remove root and the `.rc` file.
  firebreak's Fire OS 6 unlock disables `otad` and points Amazon's update hosts
  at `127.0.0.1`, so an unlocked Dot can go on Wi-Fi.
- The log is emptied each time the service starts: at boot, and at each
  restart the installer makes.
- The loop truncates the log every 20 restarts. Otherwise a daemon that exits at
  once -- no key, say -- appends a failure every 5 seconds for the whole boot.
  It counts restarts itself because this toolbox has no `wc`.
- The installer finds the daemon, to install and to uninstall, by matching the
  last `ps` field against the binary's path. This works because this toolbox's
  `ps` prints `argv[0]` alone. A `ps` that printed the whole command line would
  match the name instead, and both would report success having done nothing.
- After a start, the installer keeps the first pid it finds. A second look can
  miss a daemon that is running: on the Echo Input its restart through `runcon`
  keeps the pid, and `ps` reads `/system/bin/runcon` for that moment. 3 of 24
  starts showed it there. The installer then said the daemon did not start.

## A sealed system

- octave has no unlock. Its root adb comes from a kernel exploit and lasts
  until the next reboot, and verity still checks `/system`.
- `ro.boot.veritymode` is the signal. It reads `enforcing` there and `disabled`
  on biscuit, radar, donut and cupcake after firebreak's unlock. The daemon and
  the installer both ask it, not the model: an octave with a real unlock would
  then install as the others do.
- Only `disabled` counts as unlocked. The installer looks for a known value on a
  line of its own, because adb can add a line, and stops when it finds none.
- A daemon that cannot read the property, or reads it empty, exits, and the loop
  starts it again 5 seconds later. A wrong guess either way does harm: a write
  to a sealed `/system`, or an unlocked Echo whose Alexa has no relay.
- A write to a sealed `/system` could stop the Echo starting at all. So there is
  no `.rc` file, and the installer never remounts `/` or reboots. In the daemon,
  the reboot, the write and a change of the adb keys each refuse a sealed system
  themselves.
- The installer starts the boot script itself, with `setsid`, so the loop
  outlives the adb session. It sets the loop's `oom_score_adj` to -1000 first,
  and the daemon inherits it.
- With no service to ask, the loop is found by its full command line among the
  `sh` processes. To restart, the installer kills the loop and then the daemon,
  and waits for both to go before it starts another. An adb that failed is not
  read as gone.
- Killed with SIGKILL, the daemon was back within 8 seconds.
- The keys and the settings are in `/data`, so they survive the reboot that ends
  the daemon. After a new root, the same install starts it again.
- The daemon does not offer the restart button, nor the voice modes, nor
  `set_adb_keys`: docs/voice.md and docs/device.md have why.
- `--uninstall` leaves `/data/misc/adb/adb_keys` alone. There is no `/adb_keys`
  from firebreak, so that file can hold the only key that opens adb.

## Going back after an update

- An update leaves the binary it replaced at `bin/overdub.prev`. It also
  writes the trial marker, `bin/.overdub-trial`, holding the version on trial.
- While the marker exists, the loop counts each start. Before the 4th start it
  moves the previous binary back, removes the marker and logs
  `the update to <version> exited 3 times`. So a new binary that exits at once
  is tried 3 times, about 15 seconds, and the Dot goes back to what worked.
- The count starts again whenever the marker's text changes. A binary that
  passed its trial and then installs the next update never leaves the loop an
  iteration without a marker, so a count kept across that would give the next
  update fewer tries. On the Dot, one such update was tried only twice.
- A binary passes its trial 60 seconds after the first client subscribes to
  its states, which is Home Assistant's last step in connecting. Then it
  removes the marker, the `.prev` file and the failure record. Time since
  start alone would pass a binary whose API is dead, or one that crashes only
  when Home Assistant connects and Home Assistant came back after 60 seconds.
  With Home Assistant away, the trial stays open: a further install waits, and
  any 3 exits roll back, however far apart. Home Assistant has just pressed
  **Install**, so it is away for the trial only when the new binary's API is
  broken, which is the case the trial is for, or when it went down at that
  moment.
- It removes them only when the marker still holds the text it found at start,
  so a marker for a newer update survives. A binary that hangs without exiting
  and keeps its API up is not caught: nothing else measures health.
- A binary that starts under a marker naming another version comes from an
  install that stopped between writing the marker and renaming the binary. It
  removes the marker and `overdub.prev` and carries on as itself. Passing
  that trial instead would record a version that never ran.
- When the loop goes back, it writes the failed version to
  `bin/.overdub-failed`. The restored binary then tells Home Assistant that
  the release it offers already failed once; without the record it would
  offer the same release as a clean update.
- With the marker present and no `overdub.prev`, the loop logs that and keeps
  the new binary.
- The installer removes the marker, the failure record and the `.prev` file.
  Otherwise a binary it installed during a failing trial would be replaced by
  the loop's next rollback, after the installer had printed its md5 as verified.
- The loop sets `OVERDUB_ROLLBACK=1` for the daemon. The daemon reads it to know
  that the loop it runs under can go back. A boot script installed without a
  reboot does not give this: the running loop still holds the old script.
- The loop holds a counter, not a time, because a slow first start after a boot
  would look like a crash. A reboot during a trial starts the count again.
- Tested on the Dot: a binary that printed and exited 1 ran 3 times, and the
  4th start was the previous binary, by md5. A binary that ran removed the
  marker 60 seconds after a client subscribed.

## Updating over the API

- `internal/update` does what the installer does for the binary, from the Dot
  itself. docs/usage.md has what a user sees.
- It reads the first 10 releases GitHub's API lists, not `releases/latest`.
  One Latest mark serves every kind of Dot, so it cannot tell a Fire OS 5 Dot
  from a Fire OS 6 one, or let an older platform keep getting fixes once a
  newer one ships.
- GitHub orders that list by `created_at`, the date of the release's commit.
  A fix cut from an old commit sorts below every newer commit's release, and
  falls out of the 10 once 10 of those exist.
- Each stable release newer than the running one, newest first, and at most 3
  of them, has its `SHA256SUMS`, `SHA256SUMS.sig` and `release.json` read. The
  signature must check and `release.json` must match its line, so a release's
  rules are the release key's. A release with no `release.json`, as every one
  before the manifest, is passed over.
- A release whose signature does not check, whose `SHA256SUMS` does not name
  `release.json` or gives it another sha256, whose manifest does not parse,
  or whose `SHA256SUMS`, signature or manifest is over its size limit, does
  not fit, and the reason is its refusal. It stays wrong at every check,
  so it must not stop the check: a key change would otherwise keep every older
  Dot from the releases it can still trust.
- A read that fails by the network or an HTTP status fails the whole check,
  and the check is tried again in 30 minutes. It may succeed next time, so the
  release is not shown as refused.
- The first release whose manifest fits this Dot is offered. One that does not
  fit is offered only when none of the 3 fits, and then the newest's
  `refusal` heads the notes, `**This Dot cannot install <tag>:**`, and
  **Install** fails with the same words. The failure is not added as a second
  line, as other install failures are: it would repeat the first. The first
  line gains `Install failed.` instead, because the update entity has no other
  place to show that the button did something.
- The manifest says what runs it, so the words a Dot shows come from the
  release and not from the updater it was built with. v0.3.0's words are fixed
  in its code, so the decoy below has to steer it to the one that fits.

| field | a Dot fits when |
|---|---|
| `manifest` | it equals the updater's own, now 1 |
| `platforms` | it names the updater's, `fireos6` |
| `boards` | it is empty or names the board, `ro.product.device` before `_` |
| `from` | it is empty, or a stable tag not newer than the running version |
| `refusal` | -- the words for a Dot it does not fit |

- A `manifest` the updater does not know refuses with the one message the code
  keeps, that the release needs a newer updater and the installer. Raise it
  only for a change an older updater would read wrongly; a new field an older
  updater can ignore does not need it.
- `manifest` is read before the rest, so a new format may change any other
  field's type and an older updater still asks for the installer.
- A `from` that is not a stable tag, such as `0.4.0`, fits no Dot. Read as no
  `from` at all, a typo would skip the step it names.
- `deploy/release.json` is the manifest. The release job signs it with the
  tarball in `SHA256SUMS` and publishes it, and a test fails a manifest that a
  Dot on its own build would refuse, or one with no `refusal`.
- The tarball is downloaded only on **Install**. Each read has a size limit,
  and the whole request has a 5-minute deadline. Go's TLS reads Fire OS's CA store, which
  trusts both roots GitHub uses (USERTrust ECC for the API, ISRG Root X1 for
  the downloads): a 3.2 MB release tarball downloaded on the Dot.
- **Install** uses the `SHA256SUMS` the check verified, not a new download.
  The manifest the Dot checked is then the one that release installs under,
  even if the release's assets change in between. The tarball's sha256 must
  match the line that names `overdub-<tag>-fireos6.tar.gz`, and the tarball
  must hold the binary and the boot script under `overdub-<tag>/`.
- A check that finds another release clears the last install's failure, so a
  refused release's reason is not shown as a failure of the next one.
- The `-fireos6` in the name keeps a Fire OS 5 Dot from installing a Fire OS
  6 release. v0.3.0, the last Fire OS 5 release and the first with an
  updater, installs only a tarball named `overdub-<tag>.tar.gz`. Moving that
  Dot to Fire OS 6 takes USB and firebreak, which an update cannot do.
- So each release also carries a decoy under that name, built from
  `deploy/fireos5-decoy/`. v0.3.0 offers the release, and its notes open with
  `deploy/fireos5-decoy/notes.md`, which says to connect the Dot by USB.
- The decoy holds a placeholder binary and `mapdump.jar`, which v0.3.0 needs
  to be there, and a boot script that is not the Dot's. So **Install** stops
  at the boot script check, before anything is written, with v0.3.0's own
  words: "this release changes the boot script, which an update does not
  replace; run its install.py instead". With no placeholders it would stop
  earlier, at "the tarball has no ...mapdump.jar", which says nothing useful.
- With no decoy, v0.3.0 offers nothing. It logs that the release lacks its
  tarball and checks again every 30 minutes, and the user is never told.
- v1.0.0 removes the decoy, with its test and its lines in `deploy/package.sh`.
  Releases from v1.0.0 on carry none. v1.0.0 also removes
  `deploy/install-stub.py` and its lines in `deploy/package.sh`, for the same
  reason: it serves only Dots that missed every release in between.
- The release's boot script, with this Dot's name put in as the installer does
  it, must equal the installed one byte for byte. An update does not replace
  the boot script. A broken one would stop the daemon at the next boot, where
  no rollback reaches.
- The daemon refuses an install unless the loop set `OVERDUB_ROLLBACK=1`, and
  while the trial marker exists. A binary still on trial would otherwise
  remove the new marker and `.prev` when its own trial passed, leaving a
  failing update with nothing to go back to.
- A power cut between the marker's write and the binary's rename leaves the
  old binary under the new version's marker. It finds the marker names another
  version and forgets it, as "Going back after an update" says.
- The new binary is written beside its target, synced, read back and renamed
  into place. The old binary is hard-linked to its `.prev` name first.
- After the rename the daemon shuts down as it does on SIGTERM, and the loop
  starts the new binary 5 seconds later.
- The installer's applied stamp then names a pid and a binary md5 that do not
  match, so the next install restarts the daemon once.
- `releasesURL` is a variable so that a test build can point it somewhere
  else: `OVERDUB_VERSION='v0.2.9 -X main.releasesURL=http://127.0.0.1:8099/releases'`
  stamps both, because `build.sh` passes the variable inside `-ldflags`.
- Tested on the Dot that way, with a release served from its loopback and
  signed with the release key, and driven by aioesphomeapi: `v0.2.9` updated to
  `v0.3.0` in 7 seconds, and the trial passed. That build still carried the
  Fire OS 5 jar beside the binary; the jar is gone since.
  A signed `v0.4.0` whose binary exited at once ran 3 times, and the loop went
  back to `v0.3.0` by md5.

## What is pushed, and how it is verified

| file | on the Dot | owner, mode | staged in | checked by |
|---|---|---|---|---|
| `overdub` | `bin/overdub` | root, `0755` | `tmp` | md5, `-x` |
| boot script | `bin/overdub.sh` | root, `0755` | `tmp` | md5, `-x` |
| init service | `/system/etc/init/overdub.rc` | root, `0644` | `tmp` | md5 |
| API key | `bin/.overdub-noise-key` | root, `0600` | `0700` dir | text, mode |

`bin` is `/data/local/bin`, `0700`. `tmp` is `/data/local/tmp`. Every
command runs through root adb: firebreak's Fire OS 6 unlock leaves an adbd
that runs as root, and no `su`.

- `/data/local/bin` exists on no stock device. Only the `.rc` file goes in
  `/system`: an update rewrites `/system`, and the binary is updated from the
  Dot itself, so everything else lives in `/data`.
- Fire OS 6 has `md5sum` and no `md5`, and no busybox; `od` and `ls` are
  toybox's.
- The API pre-shared key is generated on the installing machine and printed
  once. An install that finds a key keeps it, so a reinstall does not lock Home
  Assistant out. The check "is there a key already" is the only one whose wrong
  answer destroys something, and it fails closed both ways. The key step runs
  before the binary is pushed, so a Dot whose key cannot be settled keeps the
  binary it had.
- `adb push` does not carry the local mode, and `/data/local/tmp` is
  world-traversable, so the API key goes through a `0700` directory. It
  is read back to confirm it is gone, and the installer removes it on any exit
  it can catch: an error, Ctrl-C, SIGTERM or SIGHUP, and Ctrl-Break on Windows.
- The first of those signals turns all of them off before cleanup starts. A
  closing terminal can send SIGHUP twice, and the second would otherwise kill
  cleanup, or the `adb` removing the key. Windows delivers Ctrl-C to every
  process on the console, so there cleanup also turns Ctrl-C off with
  `SetConsoleCtrlHandler`, which the `adb` it starts inherits.
- Each `adb` call in cleanup gives up after 30 seconds and prints the command
  to finish by hand. With interrupts off, a Dot that stopped answering would
  otherwise hold cleanup with no way out.
- Closing the console window on Windows ends the process without cleanup:
  Python gets no signal it can act on. A key left that way is never printed,
  and the next install keeps it. Delete it and install again.
- `--uninstall` removes the staging directory too, because a copy left there
  is the live key.
- No adb key is pushed: Home Assistant sets them, through the `set_adb_keys`
  action (docs/device.md). An install removes `bin/adb_keys`, where an
  earlier install put one, and the copy of it adbd read.
- Each file is compared with the Dot's copy before it is pushed, by md5. A
  match skips the push, not the read-back after it.
- The daemon restarts only when the running one may not match what is
  installed. After each verified restart, the installer writes
  `bin/.overdub-applied`: the new pid and the md5s of the binary and the API
  key. A later run skips the restart only when the running pid and both md5s
  match it.
- A stamp is written only after a restart, so a run stopped before its restart
  leaves an old one, and the next run restarts. A reboot changes the pid, so
  the first install after one restarts once.
- File times cannot decide this. The mtime of `/proc/<pid>` is set when the
  kernel creates its inode, which can happen again under memory pressure, and
  the Dot's clock is wrong until network time.
- The daemon reads the API key once, at start, so a change to it needs a
  restart to reach it.
- A restart drops Home Assistant and Music Assistant and hands the button to
  Alexa for about 5 seconds. A changed boot script restarts the init service
  rather than the daemon, because the loop holds the arguments it started
  with: killing the daemon alone would respawn the old name.
- A repair counts as a change, so that run does not end `Already installed`:
  a mode on `/data/local/bin`, the API key or the boot script.
- A run that changed nothing but warned, such as a rename awaiting a reboot,
  ends `Nothing changed; see the warning above.` instead, so the last line does
  not read as success.

## Moving from Fire OS 5

On a Dot that reports Fire OS 5, the installer moves it to Fire OS 6 before it
installs anything. firebreak's `unlock fireos6` does the move, in the
foreground with the installer's `ANDROID_SERIAL`, and asks its own question
before it writes.

- uv runs firebreak `>=1.4.1,<2`: what the move keeps was measured on 1.4.0,
  and 1.4.1 changed only progress labels. A later major release is not run
  unseen.
- uv answers a version range from its cached index, so with 1.4.0 cached it
  reported `No solution found` for `>=1.4.1` while PyPI had it. The installer
  passes `--refresh-package firebreak`.

- firebreak 1.4.0 and later move a Dot on 5.5.5.4 through Amazon's bridge
  build 4315 and keep `/data`. In 2 moves on 2026-11-16, the API key,
  the Sendspin key and pairings, and `persist.overdub.sendspin` all survived,
  so Home Assistant and Music Assistant only reconnected.
- firebreak reaches a Dot over USB only, so the installer refuses a network
  serial on Fire OS 5 rather than run it there.
- The move rewrites `/system`, and the Fire OS 5 daemon started from Magisk's
  `service.d`, so nothing starts overdub after it. The installer then installs
  as on any Fire OS 6 Dot, and reboots it itself, because init reads
  `overdub.rc` only at boot. It waits for a new `boot_id` and
  `sys.boot_completed`, then for the daemon.
- The reboot is `adb shell reboot`. `adb reboot` to a 3rd-generation Dot over
  network adb dropped the connection and left the Echo running, 23 hours up.
- A move keeps the Sendspin key and its pairings, so after one the installer
  does not print the pairing token when a pairing is already there. The next
  install prints it. A Dot that was never paired gets the token as usual.
- The installer takes only the models the daemon names, by `ro.product.device`
  up to its `_`, and checks that first, before a build or a move. Nothing else
  has been measured, and an install writes to `/system`. `--uninstall` does not
  check, so what an older installer put on another model can still be removed.
- The refusals that a move can meet, a network serial, no uv and no terminal,
  are checked before the build, so a refused run costs no build.
- Fire OS 5 leaves Magisk behind in `/data`: `/data/adb/magisk`, `magisk.db`,
  a 64 MB `magisk.img`, the Magisk app's `/data/app` and `/data/data`
  directories, and `/cache/magisk.log`. `/data/local/map` held `mapdump.jar`,
  which every Fire OS 5 install put there for the Alexa command path. Nothing on Fire OS 6 runs any of it: biscuit and donut, unlocked
  on Fire OS 6, have an empty `/data/adb`. Every install removes these paths
  and lists them, so a Dot moved by hand with firebreak is cleaned at its next
  install too.
- Any other Fire OS 5, and an Echo (2nd Generation) on Fire OS 5, is refused
  by firebreak with nothing written. `--factory-reset` erases one instead, and
  the installer does not pass it.

## Uninstall

`--uninstall` works in this order:

1. Delete the `.rc` file, alone, remounting `/` to do it. It is the only thing
   that starts the daemon at boot, so a reboot part way through leaves nothing
   running.
2. Delete the boot script, the binary, the previous binary, the trial marker,
   the failure record, the keys, the applied stamp and the staging directory.
   The binary goes before the kill because the supervisor is a live shell
   loop: deleting the boot script does not stop it, and it respawns a killed
   daemon 5 seconds later. The loop runs `while [ -x "$BIN" ]`, so removing
   the binary ends it. The kernel keeps a running executable's inode until the
   last descriptor closes.
3. Kill the daemon with SIGTERM, which reaches the handler that releases the
   grab, withdraws the mDNS records and keeps the Sendspin delay. With the
   binary gone the loop then ends, and `stop overdub` after the wait is only a
   safeguard: `stop` kills with SIGKILL, so the handler would not run.
4. Delete the log, wait 6 seconds, and sweep for leftovers. `ps` cannot find
   the loop: it shows as bare `sh`, and a `/proc/*/cmdline` scan matches its
   own subshells. The loop recreates the log every 5-second cycle, so a log
   that came back means the supervisor survived.
5. Restart `acebuttond` and `ace_usagestat_protod`, once the daemon is
   confirmed dead, if either holds a deleted input node: the clone the daemon
   destroyed. docs/button.md has why. A service not `running` is skipped.
   Each restart is read back, as the daemon's is: a new pid holding live input
   nodes and no deleted one within 5 seconds. Uninstall runs after boot, where
   one restart took about a second; a reader that misses it is warned about.
6. Delete the firewall rules, the relay's two loopback rules among them, once
   the daemon is confirmed dead. The daemon re-asserts `tcp/6053` and the
   loopback rules every 30 seconds, and `tcp/8928` while Sendspin is on, so an
   earlier delete would be undone. Each rule is deleted in a loop,
   because the chain is not ours alone, then read back. A rule left behind is
   reported, not failed on: nothing listens behind it, and another run removes
   it.
   The `OUTPUT` rule that cuts Amazon's hybrid engine off in `intercept` goes
   the same way.
7. Clear every `persist.overdub.*` property and remove its file, then read
   back the switch flag. Each property changes what the next install does: a
   Dot switched off through Home Assistant would come back off, and a tuned
   output delay would come back. The script enumerates
   `/data/property/persist.overdub.*`, so a new property needs no change here.

- The echoed leftovers are filtered in two passes. Fixed paths match exactly.
  The Sendspin key's temporary siblings match by prefix, because a run killed
  between the write and the link leaves one under a random suffix.
- A path swept but not filtered is dropped silently and reported as removed. So
  every path in the sweep must also be in the filter. The two staging files
  are not swept, and are removed without being verified.
- The same sweep runs first. With nothing swept present and no daemon, there
  is no supervisor to wait out, so the 6-second wait is skipped. A firewall
  rule deleted or a property cleared still counts as a removal, so a Dot
  left with only those ends `Overdub uninstalled.` with its notes.
  Otherwise the run ends `Already uninstalled; nothing to remove.`, or
  `Nothing removed; see the warning above.` when it warned.
- A run that stops at STILL SUPERVISED exits before the notes. The reboot
  that ends the loop leaves nothing, so the next run ends `Already
  uninstalled` and the notes are never printed. docs/usage.md's Uninstalling
  section says the same.
- The filter is an allowlist, not "anything echoed", because `adb` merges
  stderr into stdout and a linker warning would read as a leftover.
- The Sendspin paths are Go constants too. `main_test.go` checks that the
  installer names `sendspinKeyPath`, `sendspinPairsPath` and
  `sendspinLastPath`.
- The ports are Go constants (`apiPort`, `sendspin.Port`), which Python cannot
  read, so the script assigns its own constants. `main_test.go` compares them
  against both constants. The read-back alone would show a moved port only as a
  rule that would not delete.

## What Alexa's session leaves on the device

- Routing Alexa's session through the daemon writes outside this daemon's own
  namespace: PuffinApp's `AVSEndpoint`, and two files under `/system`, which
  needs `/` remounted. On cupcake it is the gateway Alexa saves, not
  `AVSEndpoint`, and one file: docs/voice.md has the write that undoes it.
- So uninstall has three steps the rest of the daemon does not need. Each is read
  back, and a failure warns rather than passing quietly:
  1. Point `AVSEndpoint` back at the `acl.endpoint` in
     `/system/etc/AlexaClientSDKConfig.json` if it still reads the relay, after
     the daemon has stopped. The daemon's `SIGTERM` shutdown puts it back
     itself; this covers a daemon that crashed, or that init stopped with
     SIGKILL. An endpoint left on the relay with nothing behind it is a Dot that
     cannot answer. Only an `https://` answer is taken for the endpoint: a
     one-line error from `lipc-get-prop` would otherwise read as an endpoint
     that is not the relay, and nothing would be put back.
  2. Remove the two files the daemon added under `/system`, in the remount that
     removes `overdub.rc`. They always land under the same names, so the paths
     are named directly rather than kept in a file.
  3. Delete `/data/local/bin/.overdub-avs-identity`, which is what the daemon
     made for itself on first run.
- The identity is deleted with the binary, in the first sweep.

## Releases

- A release is a tarball for the Dot's own updater and a wheel for the
  installer. Building needs an NDK, so both carry the built binary.
- v0.3.0 and earlier were Fire OS 5 builds. v0.3.0's update entity is
  offered a Fire OS 6 release and cannot install it ("Updating over the API"
  says how). That is the change-over, not a regression: no Fire OS 6 build
  runs on Fire OS 5, and the installer moves the Dot to Fire OS 6 through
  firebreak.
- The installer builds when it runs in a source tree, with `build.sh` two
  directories above it, and installs the binary it carries when it does not.
  The test is whether the file exists, not whether it can run;
  docs/pitfalls.md says why.
- The tarball's binary cannot be rebuilt from what is beside it and compared.
  So the release publishes `SHA256SUMS` and a provenance attestation naming the
  workflow run and commit, and `-version` names the tag. The source path stays
  the default, because none of that equals building it.
- The release also publishes `SHA256SUMS.sig`, an ed25519 signature over
  `SHA256SUMS`. The binary embeds the public key, `deploy/release-signing.pub`,
  and installs an update only when the signature checks. The attestation would
  prove the same, but checking it needs sigstore, a dependency far larger than
  the 64 bytes this costs.
- The private key is `RELEASE_SIGNING_KEY`, in PEM, a secret of the `release`
  environment. The environment admits only `v*` tags. A repository secret
  would reach every workflow run on a branch of this repository, and any
  collaborator can push one whose `ci.yml` prints it.
- The job signs with `openssl pkeyutl -rawin`, then verifies against the
  committed public key, so a missing or wrong secret fails the release before
  anything is published.
- A new key pair means a new binary. Dots running the old one refuse every
  release signed by the new key, so each needs one run of the installer.
- `SHA256SUMS` names the tarball, and the tarball's name carries the tag. So
  the signature binds the hash to a version. A signed older release cannot
  pass for a newer one only while the daemon checks both halves: that the name
  it finds is the tag it fetched, and that the tag is newer than its own.
- `THIRD-PARTY.txt` is in the tarball because the licenses compiled into the
  binary ask for it there. Source distribution does not need it.
- The tarball carries no installer: the wheel does, and unlocking is
  firebreak's. Its `deploy/install.py` is `deploy/install-stub.py`, which
  prints the `uvx overdub-installer@<version>` command for that release and
  exits 1. A daemon from v0.4 or earlier refuses an update that changes the
  boot script or needs a newer updater, and says "run its install.py". The
  stub keeps that sentence true. `package.sh` writes the version into it in
  PyPI's spelling: `v0.4.1-rc1` gives `0.4.1rc1`.
- The stub keeps the name `install.py` in the tarball, because that is the
  name those daemons give. A daemon with the merged installer names
  `overdub-installer` instead, so the stub matters only to a Dot still on
  v0.4 or earlier.
- Nothing runs the tarball's scripts before a Dot does, so
  `deploy/package.sh` lists the tarball and checks that the stub and the boot
  script are there and executable, and that the binary, the `.rc` file and
  both license files are there.
- `deploy/package.sh` builds the tarballs, `release.json`'s copy and
  `SHA256SUMS`. The release job runs it with the tag, and the build job runs
  it on every pull request with `v0.0.0-dev0`. So a packaging mistake fails
  the pull request, not the release. Only signing, the attestation and
  publishing are left to the tag.
- It runs with `pipefail`. Without it, tar's failure inside the pipe to gzip
  reads as gzip's success, and a cut-off tarball is hashed, attested and
  published.
- The same binary and tree give the same tarball. tar pins the names' order,
  the owner and every mtime to the commit's, and `gzip -n` leaves the name and
  time out of the header.
- The two triggers do not overlap. A push to a fork raises no event here, so
  `pull_request` tests a contributor's work. `pull_request` never fires for a
  tag, so `push` (main and `v*` tags) cuts a release and tests the merge onto
  main. Unfiltered, every branch with an open PR ran the suite twice.
- The release is a job in `ci.yml`, not a workflow of its own, so it can say
  `needs: [build, dot-scripts, pre-commit]`. `needs:` does not reach across
  workflows. A tag on a red commit produces nothing.
- The attestation names `.github/workflows/ci.yml` as the signer, which is what
  `--signer-workflow` wants. Moving the job would change what old and new
  releases attest to.
- A tag with a hyphen is published as a prerelease. Semver marks a prerelease
  with a hyphen, and GitHub infers nothing from the tag, so an rc would
  otherwise take the Latest banner.
- A published release cannot be re-cut. The repository has immutable
  releases on, so once a release is published its tag cannot move or be
  deleted, and its assets cannot change. PyPI refuses a second upload of a
  version, even after a delete. A re-pushed tag would leave PyPI's wheel
  holding the old binary. A fix after publishing takes the next number,
  `-rc7` after `-rc6`.
- A release that fails part way needs a hand. `gh release create` is not
  idempotent, so a re-run stops at "a release with the same tag name already
  exists". Delete the draft, then re-run the job from its run page, because
  pushing the existing tag again raises no event. Uploading over what exists
  would let a re-run replace the assets of a published release. The release is
  created as a draft and published only once both assets are up.
- A second workflow on `workflow_run` runs with the default branch as its ref,
  so `$GITHUB_REF_NAME` stops naming the tag and the attestation records
  `refs/heads/main`. It also fires for pull requests from forks, and the release
  job holds `contents: write` and `attestations: write`.

## The installer on PyPI

- `uvx overdub-installer@latest <name>` is the one-line install, and
  `uvx overdub-installer@latest --uninstall` the one-line uninstall. The
  installer is one module, `overdub_installer/__main__.py`, and the wheel
  carries the boot script, the `.rc` file and the binary beside it. Install
  and uninstall share its adb, output and read-back helpers.
- It needs Python 3.12 or later, as firebreak does. uvx fetches one when the
  machine has none.
- `--uninstall` is a flag rather than an `uninstall` subcommand, because
  `uninstall` is a valid device name. A second command in the same package
  would need `uvx --from`, since uvx runs the command named after the
  package.
- It bundles the binary rather than downloading a release. So it has no
  download, checksum or signature code of its own, and its version is the
  release's: `@0.4.1` installs v0.4.1. PyPI's trusted publishing ties each
  file to this workflow run, and the `installer` job attests the wheel as the
  release job attests the tarball, so `gh attestation verify` checks either.
- `overdub` on PyPI is an unrelated project, hence the longer name.
- `deploy/wheel.sh` builds the wheel around `build/overdub`, and checks that
  it carries the module, the boot script, the `.rc` file, the binary and both
  license files. Then it runs `--help` through `uvx`, which reaches the
  argument parser, so a broken entry point fails the pull request.
- It takes `installer/` from the commit with `git archive`, so an
  uncommitted edit or a local `__pycache__` does not change the wheel.
- The license expression names every license in the binary, not only
  overdub's: BSD-3-Clause and Unlicense for the Go modules, and Apache-2.0
  WITH LLVM-exception for compiler-rt. `THIRD-PARTY.txt` names each, and says
  why compiler-rt's text is not reproduced.
- The wheel's version is the tag without its `v`, so every tag must also be a
  valid Python version. `v0.4.0-rc6` becomes `0.4.0rc6`. `package.sh` accepts
  only `vX.Y.Z`, `vX.Y.Z-rcN` and `vX.Y.Z-devN`, with no leading zero in any
  number, since PEP 440 reads `rc01` as `rc1`. So another tag fails before
  anything is signed or published, not in the `installer` job after the
  release is up. That is why the pull-request build uses `v0.0.0-dev0`:
  `v0.0.0-ci` is not a version.
- `SOURCE_DATE_EPOCH` is the commit's time, so the same binary and tree give
  the same wheel, as they give the same tarball.
- The wheel is built in the `installer` job, not the release job. `uv build`
  fetches hatchling and its dependencies from PyPI and runs them. In the
  release job that code would run before the signing step, with the signing
  key's environment and `contents: write`, and could replace a tarball and
  its `SHA256SUMS` before they are signed. The `installer` job holds neither.
- `deploy/wheel-constraints.txt` pins hatchling and each dependency by hash,
  and `uv build --require-hashes` refuses anything else. The pins are resolved
  for Python 3.12, so the build runs on 3.12: below 3.11 hatchling also needs
  `tomli`, which has no pin. Each package lists a
  hash for its wheel and one for its sdist, and either one passes. The
  `installer` job still holds `id-token: write` for the attestation, so code
  that ran there could change the wheel before it is attested.
- The `installer` job takes the binary from the published release, not from
  the release job. It checks `SHA256SUMS.sig` against
  `deploy/release-signing.pub`, checks the tarball against `SHA256SUMS`, and
  extracts `build/overdub` from it. So the wheel carries the binary the
  release signed, with the mode the tarball gives it.
- The release job's last step publishes the release. A failure in the
  `installer` or `pypi` job leaves the release up and is finished by
  re-running the failed jobs. The `installer` artifact is uploaded with
  `overwrite: true`, because a re-run is the same workflow run and an artifact
  name is taken once per run.
- The `pypi` job publishes the `installer` job's wheel. It runs in the `pypi`
  environment with `id-token: write`, and PyPI trusts that workflow and
  environment, not a stored token.
- An rc is a prerelease on PyPI too. `@latest` skips it once any final
  release is there; until then uv takes the newest rc.
