# The button

## Interception

`internal/button` over `internal/evdev`.

- On biscuit `event1` carries the action button *and* mute, so an exclusive
  `EVIOCGRAB` takes both. docs/hardware.md has donut's layout, where they are
  apart. A `uinput` clone, named after the node it stands in for (`mtk-kpd`
  here), re-emits every key the daemon does not consume. Fire OS 6's key
  readers are restarted onto it; "The readers on Fire OS 6" below says why.
- Read the key bitmap with `EVIOCGBIT`, never from sysfs. The sysfs word size
  differs from `/proc/bus/input/devices` here, and a wrong guess silently breaks
  mute.
- The clone copies the node's name and its `struct input_id`, from
  `EVIOCGID`, so it presents as the node to whatever reads it. Fire OS 5's
  Android chose a keylayout by them. Which of them `acebuttond` checks is not
  measured. The daemon logs the id it cloned.
- The button is taken before the network is waited for, and the API waits for
  `wlan0` in its own goroutine. Mute passes through the read loop, so the read
  loop cannot wait either.
- The wait for `wlan0` never gives up. Nothing restarts a daemon that has not
  exited, so an expired wait would lose the API for the rest of the boot.

### The readers on Fire OS 6

- Fire OS 6 has no `EventHub`. `acebuttond` reads the keys, and
  `ace_usagestat_protod` counts them. Each opens every `/dev/input` node when
  it starts and never handles one going away.
- So a daemon restart breaks both. The old clone is destroyed, and each keeps
  polling its dead descriptor: `ls -l /proc/<pid>/fd` shows
  `/dev/input/event3 (deleted)`. The new clone takes the same node and is never
  opened. Keys passed on reach nothing, so the action button in monitor or
  pass through does nothing for Alexa, and the two burn CPU until a reboot.
- Mute does not need the clone. `acebuttond` reads the privacy driver at
  `/sys/devices/soc/10010000.keypad/amz_privacy`. Two presses of 113 injected
  into `event1` reached the daemon and the clone, and LIPC `muteState` stayed
  at 8. Its boot log reads `8-enable mic, 9-disable mic`.
- 138 written into the live clone reached Alexa: `FactoryResetNeo` logged
  `buttonName=uber`, and PuffinApp took `Dialog` for `SpeechRecognizer`.
- Measured on main-bedroom and overdub-test after a reinstall: `acebuttond` at
  44 to 64% in `top`, logged by `perfmonitord` at 150 to 190%, and
  `ace_usagestat_protod` at 26%. donut, with no daemon, showed neither.
- So the daemon restarts both, through `ctl.restart`, once its clone's node
  is ready. `UI_GET_SYSNAME` names the clone's sysfs entry, and the node is the
  `event` child under it. A restart took under a second, and each reopened the
  live clone and left `top`.
- The init services are `acebuttond` and `usagestat_protod`; the second runs
  `/system/bin/ace_usagestat_protod`.
- Ready means the keypad's owner, group and mode, not only present. ueventd
  makes the node, then sets its owner, and both readers run as non-root uids
  in group `input`. One restarted in between is refused the node, and opens
  nodes only at start.
- `setprop` exits 0 whether or not init acts, so a restart is read back: the
  service's binary must hold the clone's node among its descriptors within 30
  seconds. 5 was too few at boot: on a cold boot of overdub-test and biscuit,
  `ace_usagestat_protod` opened the clone, but past 5 seconds. With the longer
  wait, a boot read back in 10.7 and 8.2 seconds; after boot, about 1. Each
  reader is read back on its own, and one that fails does not stop the other.
- At boot `acebuttond` can pick up the clone itself: on 3 of 4 cold boots it
  held `event3` already, so it was left alone. A reader that already holds it
  is left alone, and only a service whose `init.svc.<name>` reads `running` is
  touched: empty means the Dot does not have it, and `stopped` means somebody
  stopped it.
- None of this holds up the daemon. It runs beside the API, and a failure is a
  logged warning: the button works without it, and only keys passed on are
  lost.
- Any node can go, not only the clone. `btmanagerd` makes an `AVRCP` node
  while a Bluetooth speaker is connected and destroys it at the disconnect. A
  reader restarted while a speaker was connected opens it, and after the
  disconnect spins on it: `acebuttond` held `/dev/input/event5 (deleted)` at
  25% of a CPU on donut, with the load average at 10. A reader started at boot
  usually never sees it.
- So a reader is settled only when it holds the clone and no destroyed
  `/dev/input` node. The daemon watches `/dev/input` with inotify and, on any
  deletion, runs the same restart. A reader that is settled is left alone, so
  most deletions restart nothing. On donut the disconnect restarted
  `acebuttond` in 818 ms; `ace_usagestat_protod` never held the node.
- The watch starts before the first restart, which can take a minute. A
  node destroyed during it waits in the queue and starts another pass, so a
  speaker that leaves while a reader settles is not missed.
- The clone's own deletion is skipped. It goes when the daemon stops, and the
  next daemon restarts the readers anyway.
- A watch that fails, or that the kernel removes, is logged once and not
  retried. A queue overflow counts as a deletion.
- Every restart of `acebuttond` plays Alexa's privacy earcon,
  `state_privacy_mode_off.wav`, or `_on` with the microphones muted. A new
  `acebuttond` sends LIPC `muteStateChanged` 0, then the driver's state. On
  biscuit PuffinApp logged the 0 as `muteState invalid value`, took the 8 as a
  privacy change, and `uxeventd` played the earcon 1.5 seconds later. At boot
  PuffinApp is not running yet, so a stock Echo never plays it.
- Both events come from `acebuttond` itself, so the earcon cannot be stopped
  for a restart, only the restart avoided. So a restart moves every `AVRCP`
  node out of `/dev/input`, to `/dev/.overdub-input-<node>`, until the
  readers settle, then renames it back. The readers never open it, as at
  boot, and a disconnect restarts nothing. On biscuit, with a uinput node
  named `AVRCP` in place as `event4`, `acebuttond` came back holding `event0`
  to `event3`; removing `event4` then restarted nothing and played nothing.
  On donut with a JBL Go 3 connected, `acebuttond` came back without its
  `event5`, and the disconnect restarted nothing.
- Holding the clone does not mean a reader has opened every node, so the node
  goes back only when the reader's count of open `/dev/input` nodes is
  unchanged for 500 ms.
- The node goes back by rename, not by link. A reader not restarted that holds
  the node then still sees it as `/dev/input/<node>`, and as a destroyed
  `/dev/input` node after the disconnect. Linked back, it would read
  `/dev/.overdub-input-<node> (deleted)`, which the daemon does not see.
- A node whose device went while it was moved does not open, and is removed
  rather than put back. One that ueventd made again under the same name
  is kept. A node left moved by a daemon that stopped mid-restart is put back
  at the next pass.
- The restart at start, onto a new clone, still plays the earcon.
- Uninstalling restarts both again, after the daemon stops, so they let go of
  the clone it removed.
- A restart can fail once. init kills with SIGKILL, and a new `acebuttond`
  that starts before D-Bus has released the old one's name exits with
  `initFailed: reason=lipcOpenFailed`; init starts it again 5 seconds later.
  The 30-second read-back covers that.

### The readers on cupcake

- cupcake's Fire OS 6 is full Android, so `system_server`'s `EventHub` reads
  the keys, and it follows nodes that come and go. After a daemon restart it
  held the new clone and no destroyed node, so the daemon restarts nothing.
- 138 injected into `event2` gave no event on the clone in `intercept`. In
  `monitor` and `pass through` it did, and `HlC_RegularUberButtonHandler`
  logged `On uber button press` with `STATE_DOWN`, `STATE_UP` and
  `STATE_SHORT`. Fire OS 5's `KeyEventObserver` lines do not appear.
- octave has the same `EventHub` and no `acebuttond`. All 4 keys share the node
  that is grabbed and cloned. 138 injected into `event2` opened her listening in
  `monitor` and `pass through`, and not in `intercept`.

### What is fatal, and why

- A failed grab. The real node still delivers to the key readers, so every key
  passed on would land twice, and a key the daemon keeps would reach Alexa
  anyway. Exiting gives the button back to Alexa.
- A failed re-emission. A write fails for the clone, not for one key, so the
  daemon would hold the grab with every key it passes on going nowhere.
- A key left down on the clone is a reset gesture held. Alexa resets to factory
  on the action button alone at 20 seconds, and does an advanced reset on mute
  and volume down at 8 seconds (docs/hardware.md). Exiting destroys the clone,
  which releases the key.
- `Close` destroys the clone before it releases the grab. The read loop can
  still run at close, so the reverse order leaves `event1` ungrabbed beside a
  live clone, and a key pressed then lands twice. Losing that key is cheaper.

## The modes

Two selects, `action_button_mode` and `mute_button_mode`. They are selects
rather than a reading of whether the grab took, because a person who looks at
that reading almost always wants to change it.

- Each keycode has its own mode and latch, because one key can be held while
  the other is pressed.
- The action button ships in **intercept**, mute in **monitor**. The zero value
  is intercept, because a key nobody configured is one this daemon keeps.
- The mute button offers `monitor` and `pass through` only, on every model.
  The privacy driver latches the microphones off at the press, before the key
  reaches userspace, so a grab cannot keep the mute. On biscuit in
  `intercept`, a press still lit the button's red light, and `muteState`
  stayed 8: Alexa drew no ring and played no tone. Intercept only hid the mute
  from her. radar has biscuit's keypad driver, and donut's mute is the
  driver's own switch.
- The three modes are two independent choices: whether Alexa sees the key,
  and whether Home Assistant hears of it. Measured on Fire OS 5 with 138
  injected into `event1`, counted against `uber` in logcat:

| mode | daemon reports | Alexa sees the key |
|---|---|---|
| `intercept` | yes | no |
| `monitor` | yes | yes |
| `pass through` | no | yes |

- Intercept is first in the list, so an unconfigured Dot keeps its button.
- A mode the listing did not offer is refused and logged. Home Assistant sends
  only listed options, so anything else comes from a peer that invented it.
- A command for the mode the button already has is turned away.

### What the modes do not touch

- The grab. Monitor and pass through re-emit 138 through the clone like every
  other key. Releasing the grab beside a live clone lands every key twice.
- On Fire OS 5, Alexa's app layer did not care which device sent the key.
  Measured in pass through with 138 injected into `event1` (`EVIOCGRAB` gates
  reads, not writes):

```
HeadlessKeyPolicyManager: KEYCODE_BUTTON_MODE, scanCode=138, deviceId=24, source=0x501
KeyEventObserver:         Received uber, keyCode=110, state=0
KeyListener:              STATE_DOWN -> STATE_UP -> STATE_SHORT
SPCH-SIM_StartSpeechCommand: mInitiator=SHORT_BUTTON_PRESS
SPCH-SIM_SimStateMachine:    ReadyState -> ListenState
```

- `deviceId=24` is the clone. That measures press-to-talk only. Stopping a
  timer and setup mode use the same `uber` key and `KeyListener`, and were not
  measured separately.
- Releasing the grab to pass a key through would give the readers two paths.
  A key held at the release keeps its native key-down and never gets an up:
  `EVIOCGRAB` synthesizes no release, and an up through the clone cannot clear
  it, because a reader tracks keys per device. On Fire OS 5, `BUTTON_MODE`
  held past 600 ms was setup mode.

### Latching

- A press latches its mode at the key-down until the key-up, because a toggle
  can arrive between the two. Consuming the down and passing the up is
  harmless. Passing the down and consuming the up leaves the readers holding
  the key for ever.
- A key held across daemon start has no latch: the readers took its key-down
  from the real node before the grab. Nothing is reported. The release reads the
  current mode, and is passed on unless that mode is intercept. It cannot clear
  the native key-down, but it can end the app layer's state machine, which
  ignores the device.
- Autorepeats of an unlatched key are dropped in every mode. Fire OS 5's
  `EventHub` read any non-zero value as a down, so a stale repeat on the clone
  was a fresh key-down. `acebuttond` is not measured, so the rule stays.
- `Interceptor` owns the mode and the server reads it. The read loop checks it
  on every event and cannot take the server lock, so one copy lives with the
  button.

### Publishing a mode change

- Nothing is published from `handle`. `handle` holds the server lock for its
  whole body, `publish` takes it, and `sync.Mutex` is not reentrant: that
  deadlocks the accept path. A mode change wakes `PollSensors` instead, which
  publishes the select.
- That wake is the one thing a peer can repeat on a connection it already
  holds, so `PollSensors` enforces `wakeGap`. The no-op guard does not bound it:
  a peer alternating two modes passes the guard every time.
- The log line for a mode change leaves `handle` on the connection
  (`conn.noted`), because the log is a file on `/data` and the lock gates the
  accept path. It goes through `untrustedLog` like every peer-caused line, so a
  peer past the run's ceiling changes modes unlogged. Exempting it would give a
  peer an unbounded write to `/data`.
- The select sends no `missing_state`: its state is what this end last set, and
  no device read can fail.

## What a press reports

- Each button is one ESPHome *event* entity, `action_button` and
  `mute_button`. An event is a moment, not a value: nothing replays it, and a
  client that was not connected missed it. Replaying presses would fire every
  automation on every reconnect.
- Home Assistant drops an event whose type the listing did not advertise.
  `event_test.go` holds `actionEvents` to the four types `FirePress` sends.
- The device class is `button`, and Home Assistant draws the icon from it, so
  the entity sends no icon. It sends no `entity_category`: a categorized entity
  is filed away from the device's controls.
- The gestures are Home Assistant's `ButtonEventType` verbatim, from its
  architecture discussion 1377 (July 2026). Automations written for any other
  button work here.
- Two of the six types are absent; none is mandatory. `press_start` was dropped
  as a trigger in that decision, and no gesture here needs a lone key-down.
  `multi_press_ongoing` costs a message per press for a signal nothing uses. A
  single press is `press_end`, not a `multi_press_end` of 1.

### The two timers

- A run of presses is one gesture. 350 ms of silence after a release closes it
  and reports the count, so a single press waits the full gap. The chime does
  not wait: it plays at the key-down, 33 ms in.
- The gap must stay under the hold threshold. `main_test.go` asserts this.
- A hold is reported while the key is still down. The 600 ms threshold was
  Alexa's on Fire OS 5: `BUTTON_MODE` held past it was setup mode.
  `acebuttond`'s is not measured.
- `AfterFunc` promises only "not before", so on a busy core the hold timer can
  lose to the release. The release then decides by the duration it carries,
  and fires `long_press_start` and `long_press_end` together. The alternative
  reports a long hold as a press.
- `long_press_start` and `long_press_end` are unpaired. An event carries no
  state, so a Home Assistant that missed the end leaves the hold's action
  running. Discussion 1377 accepted this cost; the alternative is a binary
  sensor of the raw key, which reports the key rather than the gesture.
- A hold ends the run in front of it, and the run is reported first. One lock
  held across a whole report orders the read loop and both timers.
- A run cannot close while a key is down. Otherwise a press inside the gap,
  then held, would have its run closed under it and be reported twice.
- A fired timer cannot be stopped, so a generation counter marks it stale. The
  key event bumps it, because the key is what made the timer stale.

### The count and the duration

- They ride a service call, because `EventResponse` carries only a key and a
  type. Home Assistant's ESPHome platform passes only the type string to
  `_trigger_event`, so the standard `multi_press_count` attribute has nowhere to
  go.
- The call is `esphome.overdub_pressed` with `is_event` set. It always carries
  `event_type`, `device` and `button`; `multi_press_count` only on
  `multi_press_end`; `held_ms` only on `long_press_end`. `button` is there
  because every button fires the same service name.
- A count on a single press is a 1 nobody asked about, and a run has no single
  duration, so both are absent rather than zero.
- Home Assistant fires an `is_event` call only for its own `esphome.` domain,
  and adds `device_id` itself.
- Numbers go in field 3, `data_template`. Every value in field 2, `data`, stays
  a string. Home Assistant renders `data_template`, and `_parse_result` turns a
  numeric string back into a number, so an automation gets integers.
- A literal is not compiled: without Jinja markers `is_static` is true and
  `async_render` returns the parsed value. This matters because a
  `TemplateError` drops the whole event.
- Strings stay in field 2, `device` especially. It is the operator's `-name`,
  and Home Assistant evaluates Jinja in a `data_template` value. A number this
  end formatted cannot carry a marker.
- The call needs a second subscription, `SubscribeHomeassistantServices`,
  tracked per connection. A peer that subscribed only to states gets the
  gesture without the numbers. Home Assistant asks for both.

### Sending

- The chime answers a different question: the daemon has the button. So it
  plays once per press, not once per gesture: 4 presses are 4 chimes and one
  `multi_press_end`. It plays only for the action button, and only in
  intercept.
- Gestures go out from whichever goroutine recognized them: the gap timer, the
  hold timer, or the read loop. `FirePress` holds the server lock only to queue
  a frame per subscriber, so mute through the read loop is not measurably
  delayed. A queue in between would drop presses it cannot take.
- A press with no server yet is logged and dropped. The read loop runs while
  `wlan0` is still awaited, and a queued press would arrive at a moment it did
  not happen.

### The gesture tests race their own timers

- `multipress_test.go` drives `MultiPress` with a 20 ms gap and a 60 ms hold,
  then sleeps, so every assertion races a timer.
  `TestARunDoesNotCloseWhileAKeyIsDown` uses a local hold of `10 * testGap`. A
  hold of `3 * testGap` fails 3 runs in 200 under `qemu-arm-static`.
- One race remains, never seen to fire: a `m.tap()` chained into what follows
  has only the gap to finish in, and 5 tests depend on 20 ms of wall clock
  arriving on time. A wider `testGap` would multiply every `settle()`.
