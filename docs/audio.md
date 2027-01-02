# Audio

What it takes to make a sound on this Dot. One of the obvious routes damages the
device until a reboot.

## The topology

- Card 0 is `mtsndcard` with 26 PCM devices. The speaker is **device 23**,
  `TLV320AIC3204 Playback`, a discrete codec on I2S1. The MediaTek internal
  codec's amps all read `Off`. Routing is already live.
- Device 23 has **1 substream**. The audio HAL in `mediaserver` holds it open
  for the whole boot and idles in `XRUN` between sounds.
- At rest, `trigger_time` sits about 8,000 seconds behind `tstamp`. That is the
  normal steady state, not damage.

## Raw ALSA is closed, and trying it does harm

- A second open of `/dev/snd/pcmC0D23p` gets **`EBUSY`** with `O_NONBLOCK`, and
  blocks for ever without it. `tinypcminfo` hangs until killed.
- Front-ends 0, 2, 8, 20 and 25 accept a non-blocking open; 5 and 18 answer
  `EINVAL`. They reach the speaker, which is the trap.
- `tinyplay` to device 25 is audible and useless. The front-end has no clock of
  its own: `hw_ptr` resets to 112 again and again, and never passes about 7,568
  of the 240,000 frames in a 5-second clip.
- Played while Alexa speaks, her `hw_ptr` goes backwards (7360, 4544, 3072,
  1072): her playback restarts under ours.
- The damage outlives the writes. The driver logs
  `mtk_pcm_I2S0dl1_get_next_write_timestamp: MEM path to DL1 isn't enable` and
  `mtk_pcm_I2S0dl1_pointer underflow` fast enough to empty the kernel ring
  buffer. Every sound pops, and every playback measurement is off by about
  5.4%. Only a reboot clears it.

## The mixer is the way in

Fire OS 6 has no AudioFlinger and no OpenSL ES. Amazon's own mixer,
`/system/bin/mixer` (uid `audio`), holds the speaker's PCM, device 23, and mixes
every client into it. Alexa is one of those clients.

- Clients reach it through `libmixerAPI.so`, a C API over a C++ class,
  `mixer::DataTrans`. Every client on the Dot links it: Alexa, `BTSinkPlayer`
  and the WebRTC stack. The daemon loads it with `dlopen`, so the binary links
  nothing that Fire OS 5 lacks or Fire OS 6 lacks.
- `MixerOpenPlay(rate, channels, bits, name)` returns the `DataTrans` itself. Its
  rate must be 4 to 96 kHz and its sample size 16 or 32 bits.
- The open writes a record to `/data/mixer_streams/`, mode `0660`, and the mixer
  finds the stream through it. The mixer is uid `audio` in group `aipc`
  (2901), so a record owned by `root:root` cannot be read. The mixer logs
  `AddStream:Failed to open /data/mixer_streams//mstream...`, takes nothing, and
  the client's queue fills and stops. So `audio_open` opens with an effective
  group of 2901. The change is per thread under Bionic, and the cgo call holds
  its thread.
- **The name is the stream type, and an unknown one is silent.** A stream named
  `overdub-tone` was read at the full rate and never heard, with only
  `Invalid meta type [overdub-tone]` in the mixer's log. `Music` and `Earcon`
  are heard. The player opens as `Music`, so the speaker mute and Alexa's
  ducking treat it as music.
- A killed client leaves its record behind, named `mstream<pid>_<n>`. Alexa's
  records share that prefix: delete one by its full name, never by a pattern.
  A deleted record of hers comes back only with a reboot.

### The queue

- Each stream has 16 blocks of 50 ms, whatever the rate or the fourth argument
  of `MixerOpenPlayAdv`. A block may be committed short, and the mixer then
  plays only what was committed: 5 ms blocks drained at 200 a second.
- So `audio_write` commits 960 bytes, 5 ms of 48 kHz stereo, and the queue holds
  80 ms, as OpenSL's did on Fire OS 5.
- **The mixer starts reading only once all 16 blocks are full.** Capped at 8 or
  12, a stream never started. So the writer never caps the queue below 16.
- `MixerGetBufPlay` waits up to 1.5 seconds for a block, and the writer must not
  block. `DataTrans::GetWriteBuff` takes the wait as an argument; called with
  0, a full queue answers at once with no buffer and status 11 (`EAGAIN`).
  `CommitWriteBuff` and `GetNumBlkReady` complete the writer. They are
  exported C++ methods, called by their mangled names with the handle as
  `this`.
- `MixerGetNumBytes` and `MixerGetBufSize` are stubs that answer 0, so the
  pending count is the ready blocks times what each held, as before.
- An underrun is not a stall. Starved for half a second, the queue drained to
  0, refilled, and played on.
- **A stream must be written within a few seconds of opening.** Written 2
  seconds after the open it played; after 6 or 12 seconds, the mixer never read
  it, and the writer gave up after its 1-second wait. So the player is opened
  when a sound starts and closed once its queue drains, not held for the life
  of the daemon. Each press of a chime then shows in the mixer's log as one
  `AddNewInput` and one `removeInputStream`, about 0.4 seconds apart.
- `rest` waits up to `drainWait` (250 ms) for the queue to empty before closing,
  so a sound's last 80 ms is not cut off.
- A stream to the mixer at 44.1 kHz played cleanly on the 48 kHz speaker: the
  mixer converts the rate. On a donut it then plays late, and nothing reports
  it: 11 of 12 starts were 16 to 19 ms behind another Echo playing 48 kHz, and 1
  was 29. So `OutputLagMS` takes the stream's rate too, and counts 17 ms there.
  8 starts were then between 5 ms behind and 1 ahead, 7 of them within 2.2 ms.
  At 48 kHz, 8 starts beside them were between 4 ahead and 7 behind. Over
  Bluetooth it counts nothing.
- A biscuit does the same: beside a donut playing 48 kHz, 7 of 10 starts were 21
  to 24 ms behind, and 3 were 11 to 17. In a later run its 44.1 kHz starts were
  18 ms behind its own at 48 kHz. So a run moves the figure by several ms, and 17
  is counted here too, for the same mixer. Then, in 1 run, 4 starts at 44.1 kHz
  were 6 to 7 ms ahead of a donut at 48 kHz, as its 48 kHz starts were (5 to 6).
  With both at 44.1 kHz it was 1 to 3 behind.
- radar is late at both rates: 24 to 28 ms behind a donut at 48 kHz, the medians
  of 2 runs with a reboot between, and 38 to 47 at 44.1. `OutputLagMS` counts 26,
  and 17 more at 44.1 kHz. In 2 runs the medians were then between 9 ahead of the
  donut and 3 behind, and within 2 ms of a biscuit. 1 start of 56 was 50 behind.
  biscuit and radar share their hardware, but not `libasp.so`, the mixer or the
  audio HAL.
- The jack plays before the speakers on all 3, so `OutputLagMS` takes 20 off
  there, and does not count radar's 26. Each jack was recorded by cable, beside
  the speakers of the other 2 at a microphone. The medians were 19 and 20 ahead
  on biscuit, 20 and 27 on radar, and 18 and 20 on donut, at both rates: the 17
  ms holds on the jack too. With the 20 counted, donut's 8 starts were between 5
  ahead and 5 behind. The other 2 were not measured again.
- Amazon's own multi-room delays agree only in part.
  `/system/etc/whad/btdevice.db.json` has a `skewMs` for each output, lower when
  it plays later:

  | model | speaker | jack |
  |---|---|---|
  | biscuit | -0.436 | 20.166 |
  | donut | 12.145 | 35.949 |
  | radar | -35.118 | 20.467 |

  Against biscuit's speaker, the jacks of biscuit and radar agree within 2 ms,
  and radar's speaker is 9 off. Both of donut's are 13 to 16 off, though the
  difference between them agrees within 4. So the figures here are ours, not Amazon's.

### OpenSL ES, on cupcake and octave

- Both have AudioFlinger and no `libmixerAPI.so`, so `audio_android.c` picks
  `sles_android.c` at the first open. It plays on Android's music stream. The
  numbers are cupcake's unless they name octave.
- `audioserver` owns the PCM there, so the output is found by that process.
- The queue is 16 blocks of 10 ms, and behind it the track holds 6,144 frames,
  128 ms, which the queue's own count leaves out. So `audio_pending` is the
  frames written less `GetPosition`.
- Over Bluetooth the track holds more, 12,572 frames at 44.1 kHz and 13,706 at
  48 kHz, about 285 ms, and takes them in larger steps. A queue of 8 blocks
  then ran empty 30 times in 5 seconds, and speech broke up. 16 blocks did not
  run empty in 25 seconds under full CPU load, at either rate.
- `GetPosition` returns to 0 when the queue runs empty, while the track still
  has sound to play. Counted on from there, one starved stream read 0 ms queued
  where 200 ms was. So a position that goes back closes the player, and the
  next write opens another.
- Started on 1 block, the player could run empty before the second, and the
  depth then read 20 ms high for as long as it stayed open. So it starts when
  the queue is full, or when the writer rests with less than that.
- On octave over Bluetooth, the writer sends 5 seconds of silence after a stream,
  before `rest`, so the next stream reuses the player. There a player opened
  again at once often played at the Echo's own volume index, not the speaker's:
  7 of 9 quick starts were 14 dB down. With the silence, none of 9 were.
  - A stream that starts just after those 5 seconds can still play too quietly.
  - It does not make the timing better: each connection and each opened player
    has its own error.
  - A chime in those 5 seconds joins behind the full queue and track, about 450
    ms later than on a new player. So the silence follows a stream alone, and
    never plays on the speaker or the jack.
  - cupcake is not measured, and does not do it.
- `rest` waits another 400 ms before it closes the player, because closing
  drops what the track still holds. Over Bluetooth the last frame was taken
  between 227 and 331 ms after the queue ran empty. On the jack, the chime's
  19,200 frames all played with a wait of 100 ms.
- A sound that starts while the queue still drains joins it. One that starts
  after waits out the 400 ms: the position has gone back by then, so its first
  write would reopen the player and cut off the end of the last sound.
- The position also goes back when its 32-bit frame count wraps, after 24.9
  hours at 48 kHz. A step back within a minute of that is the wrap, and any
  other is a queue that ran empty.
- Measured 2026-12-29 with 8 blocks: depth with the PCM's `delay` read 216 to
  229 ms in a steady tone and after 9 of 10 forced gaps. After a gap of 0.15
  seconds it read 232 and 242. No track reported an underrun. 16 blocks add 80
  ms.
- The daemon was stopped for half a second in a 20-second Sendspin stream. The
  stream read 364 ms out of step, was placed again once, and played on.
- On the jack, AudioFlinger's mixer writes to a pipe, and its fast mixer feeds
  the PCM from there. Neither `GetPosition` nor the PCM's `delay` counts the
  pipe. Chirps recorded with one microphone put the Echo Input 92, 98 and 123
  ms behind a donut, so 120 ms are added. The mixer takes 1,152 frames, 24 ms,
  at a time, so these readings are marked `Bursty`, as Bluetooth's are. The
  Echo Input was then 13, 19 and 24 ms behind.
- On octave a 48 kHz track goes straight to the fast mixer, so it skips the
  pipe: `dumpsys media.audio_flinger` marks it `F`. Its PCM runs 6 channels in
  periods of 768 frames with a buffer of 1,536. With cupcake's 120 ms added, its
  speaker played 71, 71, 66 and 72 ms ahead of a donut beside it, by the same
  microphone. So `OutputLagMS` takes 70 ms off the 120 there, and 4 starts were
  then 3.1 ms ahead, 0.6 behind, 0.5 ahead and 0.3 behind. The correction is
  measured, not derived.
- A 44.1 kHz track cannot take that path. AudioFlinger resamples it in the
  normal mixer and it crosses the pipe, uncounted: 3 starts played 142 to 144
  ms behind a donut. A fixed correction does not fix it: with 143 ms taken off,
  10 starts were 3 to 35 ms behind. At 48 kHz, 7 of 8 starts were within 3 ms
  and one was 6.5 ahead. So octave offers a Sendspin server 48 kHz alone
  (docs/sendspin.md, "Following the output").
- Sync over Bluetooth is below, with its 257 ms.

### The writer

- There is one player per process: the handle and the pool's sizes are C
  globals. A second `Chime` would overwrite the first's handle.
- `Close` returns early the second time. That makes `closed` mean "the player is
  going", and stops a second `close(c.stop)` panicking the daemon.
- Sounds are added to a mixer, not played. A second press rewinds the chime
  instead of stacking a copy.
- The player opens at the stream's rate, and `internal/sendspin` asks the server
  for the output's rate (docs/sendspin.md). A stream at another rate joins only
  after the writer closes the player and opens it at that rate, so no block of
  it plays at the old rate. A chime sounding when the rate changes is cut off;
  at the new rate it would play off pitch.
- A full queue is ordinary. The writer retries every 2 ms and gives up after
  1 second, about 12 times the queue's depth. Only a queue that has stopped
  draining reaches that.
- The writer loops over short writes, because the Go block (10 ms) and the C
  chunk (5 ms) are sized separately.
- A failed write closes the player, and the writer opens another. It used to
  stop. On donut, the mixer was killed during a stream: init had a new one up
  within 2 seconds, and Alexa recovered, but every later sound of ours was
  dropped until the daemon restarted.
- A player that will not open does not stop the writer either. It drops blocks
  at the sample rate, tries the open again every `openRetry` (1 second), and
  logs once each way: `the player would not open at ... Hz` or `the player was
  lost at ... Hz`, then `the player opened again`.
- `the player opened again` waits for 32 blocks, 320 ms, to be taken since the
  last failure. A new player takes 80 ms whether or not anything drains it, so
  one that never drains would otherwise log 2 lines every 2 seconds. On cupcake
  a new player takes up to 446 ms, its queue and its track over Bluetooth, so
  there it waits for 48. The chime is 40 blocks at most, so the count runs on
  from one sound to the next.
- The writer stops when nothing plays, apart from octave's 5 seconds above, and
  the output reaches standby on its own. Writing silence for good would hold the
  amp awake for the life of the daemon.
- `chime_android.go` and the C beside it need `GOOS=android` and an NDK, so no
  test covers them. The mixer and `Stream` are plain Go and fully tested.

### What the queue does, measured on Fire OS 6

- A 1-second tone at 50 ms blocks took 16 blocks at once and then 1 every
  50 ms, with about 4 refusals per accepted block.
- At 5 ms blocks the writer was refused about 2 times in 3, as a healthy
  writer was under OpenSL.
- A Sendspin stream from Music Assistant, 44 seconds, read the player 133 ms
  ahead of the speaker and dropped nothing late; Fire OS 5 read 131 to 144 ms.
- That depth is our queue plus the PCM's `delay` and `OutputLagMS`. It does not
  count anything else the mixer holds between taking a block and writing it to
  the PCM, so a similar figure does not show the Dot in sync. By microphone, a biscuit and a donut on
  their own speakers played 3 and 6 ms apart.
- The rest of this page's timing was measured on Fire OS 5 and has not been
  repeated through the mixer, except the 231 ms for Bluetooth.

## Latency is process startup, not hardware

Measured on Fire OS 5, against OpenSL ES.

Press to sound, timed to the codec substream going `RUNNING`, 5 trials each:

| route | mean | own work | RSS |
|---|---|---|---|
| Alexa's `SpeechSynthesizer` | 691 ms | -- | -- |
| native helper, spawned per sound | 366 ms | 4 ms | -- |
| Java via `app_process`, spawned per sound | 511 ms | 10-20 ms | -- |
| native helper, resident | 33 ms | 0.4-1.8 ms | 10.0 MB |
| Java, resident | 25 ms | 4.9-28.6 ms | 25.3 MB |
| cgo in the daemon, resident | 33 ms | 1.8-6.9 ms | +9 MB |

- A spawn costs 333 ms of `exec` and linking `libOpenSLES`. Residency is the
  whole saving, so the daemon holds the player.
- Java's jitter is its garbage collector. Java gets audio focus, and so ducking,
  through `ActivityThread.systemMain()` by reflection. Music ducks, but the
  process segfaults on teardown inside `app_process32`.

## The clock

- Take the DAC clock from the mixer's playback status: `hw_ptr` with
  `tstamp`, from period interrupts on CLOCK_MONOTONIC, Go's `time` base.
- The mixer's PCM is `pcm23p` on biscuit and `pcm6p` (`DL1_Playback`) on
  donut. So it is found, not named: the `RUNNING` status under
  `/proc/asound/card*/pcm*p/sub0/` whose `owner_pid` is a thread of
  `/system/bin/mixer`. `owner_pid` names the thread that opened the PCM, not
  the process: 782 on both boards, in a mixer of pid 433 and 409. The one found
  is kept while it runs. While none is found, the glob is read again every
  100 ms: a stream asks every 10 ms block, and a one-second wait at its start
  came close to the 100 readings after which it calls itself silent.
- The mixer's pid is kept while `/proc/<pid>/cmdline` still names it, so a
  rescan reads the PCM statuses, about 30 small files, and not every process.
  A mixer that cannot be found is looked for at most every 5 seconds, because
  that reads every process's cmdline under the chime's lock. Over A2DP nothing is
  looked for: no codec PCM runs, and the delay is a fixed one.
- With the path fixed at `pcm23p`, a Sendspin stream on donut never learned
  where the speaker was and played silence for its whole length. The log read
  `the player has not said where its audio has reached for 100 readings`.
- Over 292 seconds it fits a line at **48000.19 Hz** (+3.9 ppm), residual
  0.136 ms mean and 0.485 ms worst.
- Do not trust `AudioTrack.getTimestamp`. Three runs gave 48000.000, 48028.07
  and 48053.01 Hz, residuals 0.007, 19.3 and 24.1 ms, because
  `getMinBufferSize` returned 18432 on one run and 36864 on the next. A perfect
  48000.000 Hz is computed, not observed.

### How long until a written sample is heard

About **95 ms** from the first write to the first audible frame, with the queue
empty.

- The first frame is audible at `T - (position - delay)/48000`: `GetPosition`
  gives frames AudioFlinger has played from our track, and ALSA `delay` gives
  what the HAL still holds.
- 5 starts, 40 samples each:

| start | origin, after writing began | spread over the run |
|---|---|---|
| cold, from standby | 68.7 ms | 16.4 ms |
| warm | 95.7 ms | 3.3 ms |
| warm | 90.5 ms | 3.3 ms |
| warm | 97.1 ms | 13.5 ms |
| warm | 95.7 ms | 13.3 ms |

- The instrument floor is about 3 ms: `GetPosition` is quantised to 1 ms and
  moves in bursts, and `delay` moves a period at a time. **±1 ms is not a claim
  these instruments support.**
- The DAC timeline is known to 0.485 ms. Only the bridge to our frames is
  ±3 ms, and that mostly cancels between two Dots.
- 3 Dots playing one stream reported pipeline depths of 144, 142 and 141 ms,
  and sounded like one speaker.
- The figure depends on conditions: about 95 ms inside the daemon, about 75 ms
  from a standalone binary on the same Dot minutes later.
- The cold start reads 27 ms low with the widest spread. The HAL buffer is still
  filling, so `delay` understates.
- This is **not** Sendspin's `output_delay_ms`, which covers delay past the
  device's audio port. The queue does not add to it: the first frame is at the
  head of the queue.

### Asking the player how much it still holds

- **`GetPosition` is not a cumulative playback head.** It restarts from zero
  each time our track resumes, and read 0 for 6 seconds after a chime ended.
  Read as cumulative, it placed a stream 3.66 seconds out, dropped every chunk
  as late, and reported nothing wrong.
- So depth comes from the near end: `audio_pending` (frames in the buffer queue)
  plus the HAL's `delay`. `Chime.ahead` returns that with the moment of reading.
- `audio_pending` sums C state the writer mutates with no lock. Only the writer
  goroutine may call it.
- After a chime and 6 seconds idle, the player reported **131 to 144 ms** across
  5 runs: 80 ms of queue plus 58 to 64 ms of HAL buffer.
- A negative `delay` is refused on its own. The queue holds up to 3,840 frames,
  so a `delay` from -1 to -3,840 sums to a plausible depth and places every
  frame late.
- The sum is still checked against 0 to 1 second: a `delay` near the top of
  `int64` wraps it.
- `Chime.ahead` refuses after a close. `audio_close` clears the pointer and then
  destroys the object, so a racing reader would use a freed vtable.
- The `/proc` read is slow (253 to 389 us) and goes before the timestamp. Read
  after, `delay` is stale by the read, and every origin comes out early.
- `internal/device` globs for any status file because it asks whether anything
  plays. This package names one path because it wants the delay on the stream
  ours mixes into.
- **A reading needs something of ours playing.** Between our sounds our
  position freezes while Alexa's does not, and the origin slides back 1 second
  per second. With nothing of ours playing, the output read `RUNNING` with
  `delay` wandering from 2,464 to 3,072 frames for minutes.
- So readings stop about 80 ms before a sound ends: the mixer drains into the
  queue faster than the speaker empties it.
- A reading also needs the output `RUNNING`. Between 2 chimes 4 seconds apart
  it read `XRUN` with `delay: 0`, which is about 57 ms wrong.
- The first sample of a sound is off by several ms either way (6.3 ms early,
  8.9 ms late), while later samples agree to 90 us. The first frame count is
  always exactly **-3,056**; the variation is in the HAL's delay.
- The HAL's `delay` holds 2,768 to 3,072 frames: 58 to 64 ms.
- The HAL's `delay` counts 48 kHz frames whatever the stream's rate, and
  the Bluetooth delay is kept in the same frames. `point` converts both into the
  player's frames. Unconverted, a 44.1 kHz stream is placed about 5 ms off on
  the speaker and 20 ms off over Bluetooth.

## Playing audio at a time somebody else chose

`Stream` is a mixer source whose samples carry the moment they are due. There is
one at a time, as there is one player.

- The stream slot is an `atomic.Pointer`. The writer retires an ended stream and
  then blocks on an empty mixer, so a slot under the player's lock stays full
  until another sound plays. Music Assistant starts the next stream 60 ms after
  one ends.
- `OpenStream` clears the slot itself after closing a spent stream. `Close`
  logs before it clears the slot, so a second caller returns early and still
  finds it full.
- `Resume` reports whether it took. A separate spent check leaves a gap where
  the writer retires the stream.
- The writer checks the stream again before it parks. A stream that retires
  itself during a block would otherwise never reach `Close`, which is the only
  place it reports what it did with the audio.
- `Chime.Close` retires a held stream after the writer stops and before the
  player is destroyed. Otherwise the handle takes writes into a dead mixer with
  no error.
- `OpenStream` checks and attaches under one hold of the player's lock. Lock
  order is the player's, then the mixer's, then the stream's.

### Placing a stream

- The frame-to-moment mapping is measured, so the 95 ms is subtracted nowhere.
  `Chime.ahead` gives the frames between the next write and the speaker.
- A stream plays silence until it has the mapping. Audio that arrives first
  waits.
- The mapping is the median of 5 readings, a block apart, after `anchorSettle`
  (100 ms). The first reading is worthless and the next few are noisy. Without
  the settle, 5 readings span 20 ms while the HAL buffer still fills.
- Across 9 runs a stream was placed 134 to 164 ms after it opened.
- A server needs about **308 ms** of lead: placement plus pipeline depth,
  164 + 144 ms in the worst run. 200 chunks of 1,200 frames, each run after a
  chime and 6 seconds idle:

| lead | placed | dropped late | re-placed |
|---|---|---|---|
| 500 ms | 5 s, all of it | 0 | 0 |
| 500 ms | 5 s, all of it | 0 | 0 |
| 500 ms | 5 s, all of it | 0 | 0 |
| 300 ms | 5 s, all of it | 0 | 0 |
| 200 ms | 4.88 s | 121.0 ms | 0 |

- 1,200-frame chunks and 480-frame blocks never share a boundary. The clean
  runs crossed 200 boundaries with no hole and no repeat.

### Correcting it

- Once placed, a reading arrives every tenth block. It moves the mapping only
  past `anchorSlip`, **50 ms**, for 3 readings in a row. Each correction is an
  audible skip.
- The reading swings about **22 ms** out and back, about 2 blocks of queue, and
  a swing can hold for **657 ms**. A 20 ms threshold fired on that alone.
- The anchor cannot drift except through 3.9 ppm, 0.7 ms over a 3-minute track:
  the queue paces output at the DAC rate. Only a large starve or a change of
  `OutputLagMS` invalidates it.
- A cable plugged in or pulled during a stream changes `OutputLagMS` by 20 or 46
  ms, under `anchorSlip`. So each reading carries the lag it counts, and the
  mapping moves by the difference at the first reading with a new one. While the
  route cannot be read, the last one known holds.
- On donut, 2 pulls and 1 plug during a stream each also stalled the output by 61
  to 69 ms, so the stream was placed again as well. Sound came back within about
  a second, with the jack within 8 ms of the speaker, on a server that sends
  chunks of 4,608 frames. biscuit and radar were not tried.
- A correction places the next chunks exactly, however late (`jump`). Without
  that, a 65 ms stall dropped 1 chunk of 1,200 frames, and the 40 ms left was
  under `snapAbove`, so easing it away took about 40 seconds in simulation. On
  donut, 3 forced stalls left the sound 24 to 40 ms late without it, and within
  5 ms of where it started with it.
- At 50 ms it has not fired in steady play: 0 corrections across 3 Dots playing
  one stream for about 10 minutes. It stays because a real slip is silent.
- `deadBand` is **5 ms**; the spec suggests about 100 us. At 100 us the
  per-chunk correction chased the instrument: 613 edits in 30 seconds, 303
  undoing the other 303. At 5 ms: 168, all one direction.
- `smoothOver` is **50 chunks**. At 400 the average lagged, overshot each
  crossing and oscillated: 1,163 edits in 30 seconds.
- Every count and position here is in frames, and a copy, a trimmed or inserted
  frame, or a smoothed seam moves both channels together. One sample moved
  alone would swap left and right for the rest of the stream.

### Over Bluetooth

- A2DP never touches the MTK PCM device. While a speaker plays, the status file
  reads `XRUN` with `delay: 0`, so a reading from it fails and nothing is
  placed.
- The route comes from `/proc/net/unix`: a connected
  `@/data/misc/bluedroid/.a2dp_data` socket (state `03`) means audio goes to a
  speaker. The A2DP output never enters standby while a speaker is connected,
  so the socket stays up between sounds.
- On cupcake it does enter standby once `audioserver` has restarted, and the
  socket then goes between sounds. Sendspin declared the jack's lead, and the
  next stream lost its first 748 ms. So there, the rate and the lead Sendspin
  declares follow the route in `dumpsys audio` as well as the socket.
- The socket table is about 170 lines. A read costs about 1 ms, 3 times the PCM
  status.
- The socket is checked before the PCM. A sound mirrored to the speaker can
  leave the PCM running while ours goes over the air.
- The depth over Bluetooth is our queue plus 231 ms, measured with a JBL Go 3
  and one microphone at about an equal distance from both players:
  - With 407, a donut played 185, 199 and 202 ms before a second Echo, one 13
    to 24 ms behind a donut on its own speaker. With 231 it was 16, 21 and 23
    ms before, so in step with its own speaker.
  - With 231, a biscuit played 4, 5 and 10 ms before a donut on its own
    speaker. On its own speaker the same biscuit was 3 and 6 ms before it.
- The 407 was measured on Fire OS 5, through AudioFlinger, and outlived the
  move to Amazon's mixer.
- radar is not measured. The 3 models share `libmixerAPI.so`, but each has its
  own `mixer` and Bluetooth stack.
- On cupcake it is 257 ms. The count there holds the track as well, about 285
  ms over Bluetooth against 128 on the jack. With 407 it played early on the
  same JBL Go 3: a donut on its own speaker sounded in step with it when set
  150 ms early. With 257, by microphone, it was 2, 14 and 37 ms early in 3
  starts. Within a start each speaker held to 0.2 ms, so what is left comes
  from the start.
- octave uses cupcake's 257 too. Beside a donut on its own speaker, the same JBL
  Go 3 was between 10 ms early and 21 late in 10 starts at 48 kHz, 16 late at
  the median. In 5 at 44.1 kHz it was between 4 early and 23 late. The link runs
  at 44.1 kHz, so offering 48 kHz alone costs a conversion there and no sync.
- Each figure belongs to one speaker model: a speaker's own buffer is part of
  it. The output delay can only make another one earlier, and it applies on
  every route.
- The mixer pulls the A2DP output about every 66 ms, irregularly: 4 to 5, 7,
  or 11 to 12 blocks at a time. One reading lands anywhere in about 100 ms of
  that cycle. The mean of 50 readings holds within 2 ms, and the readings
  drift 59 ppm.
- The anchor's 5 readings share one burst, so a stream starts up to about
  50 ms off. A Bluetooth reading is marked `Bursty`, and the stream then:
  - averages its first 20 readings, about 2 seconds, and jumps the mapping
    there once. The jump cuts or pads up to about 50 ms; 25 ms measured.
  - follows a running average over 128 readings, about 13 seconds, and moves
    the mapping only past 4 ms. The audio follows, eased, once it is 5 ms out
    (`deadBand`). That tracks drift and walks a poor first settle in.
- A slip past 150 ms for 3 readings in a row, wider than the bursts ever swing,
  places the stream again at once and settles again. The average alone takes
  over 20 seconds to follow a 1-second slip.
- Easing is 1 frame per chunk: 0.83 ms a second with Music Assistant's
  1,200-frame chunks. Eased instead of jumped, a 25 ms first correction took
  28 seconds, heard as doubling in a group.
- On Fire OS 5, with 407, measured with a microphone against chirps scheduled on
  one server clock, 6 fresh starts: the JBL settled at a median of 2.9 ms from a Dot on its
  speaker, from -2.7 to +14.9 ms, about 2 seconds in. Over 2 minutes it moved
  about 3 ms.
- A settle 11 ms off held for 20 seconds with the readings agreeing with it,
  so part of that spread is past what the Dot can see. The speaker's own
  buffer is the likely cause.
- Measure with both clocks converged. A fresh connection over a busy radio
  moved one Dot's clock 17 ms in 30 seconds, which the stream then eased.
- A change of output drops the mapping and any readings toward one, and the
  next 5 readings anchor it again, without the 100 ms settle a new stream
  waits. The depth moves by about 170 ms.
- A reading names its output as well as its bursts. On cupcake the jack is
  `Bursty` too, so a change seen in the bursts alone went unseen there. The
  average then walked the difference in, and a speaker connected during a song
  was heard out of step with a donut.
- **Within one stream, switching back to the speaker is not handled.** The
  speaker's output had been idle, and the re-anchor read 82 ms against a warm
  141. The mapping was then placed again 3 times in 15 seconds, and the stream
  stayed off until the next one. A switch with the output already awake read
  141.
- A server that honors the Dot's `format` replaces the stream instead. The
  Dot asks for 48 kHz once the speaker goes, and the new stream is placed
  afresh. Twice it was placed at 142 and 143 ms and played on.
- That costs about 1 second of audio at each disconnect: the new streams were
  placed 0.93 and 1.08 seconds after they opened. It is the route change, not
  the reopen or standby: a stream on a speaker idle for 3 minutes was placed in
  143 ms.
- At a lead of 350, connecting cost about 0.3 seconds. The new 44.1 kHz
  stream's first chunk was due 343 ms ahead, and 320 ms was dropped as late.
  docs/sendspin.md has the cost at the Bluetooth lead, under "Over Bluetooth".
- A stream opening over Bluetooth loses its start the same way. Music
  Assistant's first chunk was due 141 ms ahead of a 429 ms pipeline, and 548 ms
  was dropped. A 48 kHz stream over Bluetooth dropped 495 ms the same way.
- A longer lead and buffer over Bluetooth fix that start. docs/sendspin.md
  has them, under "Over Bluetooth".

### What a peer's audio can cost

- The queue is ordered by due time. Only the head is examined, so one chunk
  stamped far ahead would otherwise hold everything behind it, silently. A
  chunk the mixer is partway through keeps its place.
- `streamHold` is 30 seconds of frames, `aiosendspin`'s `max_duration_us`.
  `buffer_capacity` counts bytes, and FLAC through a quiet passage reaches that
  cap; PCM fills to 2.4 seconds. 30 seconds of 16-bit stereo is 5.8 MB, against
  a daemon resident at 9.3 MB and about 105 MB available on the Dot.
  `streamAhead` refuses a chunk due more than 30 seconds either way.
- `streamChunks` (3,000) bounds entries, because a server picks the frames per
  chunk. With 1-frame chunks, an earliest-stamped insert walks the whole queue
  under the mutex the mixer takes for every block. On a development machine:
  10,000 chunks cost 0.26 seconds, 50,000 cost 7.3 seconds, 200,000 reached
  113,443 entries in 40 seconds of unbroken CPU.
- A gap past 2^31 frames (12.4 hours) is clamped, not cast. Cast to the 32-bit
  `int`, it goes negative and `fill` spins for ever inside the mixer's lock: the
  Dot is silent with nothing logged until reboot. `streamAhead` does not bound
  that gap: it bounds a chunk against now, not against the mapping's origin.
- `frameCount` splits a duration into whole seconds and the rest before it
  multiplies by the rate. Nanoseconds times 48,000 overflow `int64` after 53
  hours, and the time since the origin grows for as long as one stream is open.
  Past that, every chunk was placed wrongly.
- Queued audio keeps its monotonic reading. `Round(0)` would make `frameAt`
  fall back to the wall clock, and a wall-clock step would move every frame
  while the slip check reads zero.
- A stream with no `stream/end` is never retired. Music Assistant keeps one
  stream open across a track change and a pause, so an idle timeout would lose
  the audio on resume. The cost: a server that stops sending keeps the amp
  awake.
- `stream/clear` empties the jitter buffer only. Up to 80 ms already in the
  queue plays out; clearing it would need the mixer's `MixerFlush`, which is
  not wired.

## Ducking while Alexa holds focus

- Measured 2026-11-14 on overdub-test. The mixer does not duck a stream for
  Alexa. A `Music` stream played across one of her replies at full level:
  her `TTS` stream was added beside it and no duck line was logged.
- So the duck is the daemon's. The Sendspin volume is Alexa's own level, which
  her speech plays at too, so it cannot be a stream volume. It is a gain on the
  stream's own samples, applied after placement, so timing and sync are
  untouched.
- PuffinApp, Alexa's client, logs each audio channel it takes and gives back,
  and `alexa.FocusWatcher` follows `logcat -s PuffinApp`:

```
I/PuffinApp( 1003): [e:5e] FocusManager:acquireChannel:channelName=Dialog,interface=SpeechRecognizer
I/PuffinApp( 1003): [e:5f] FocusManager:acquireChannel:channelName=Dialog,interface=SpeechSynthesizer
I/PuffinApp( 1003): [e:5e] FocusManager:releaseChannel:channelName=Dialog
I/PuffinApp( 1003): [e:5f] FocusManager:releaseChannel:channelName=Dialog
```

- That is one spoken turn. The recognizer takes `Dialog`, her reply takes it
  over, and the recognizer's release is logged 12 ms later, while she is still
  speaking. Her reply's release came 2 seconds after.
- A release line names the channel but not who gave it up. The bracket names
  the executor that logged it, and each part of the client takes and gives
  back on its own: `e:5e` for the recognizer, `e:5f` for her speech and `e:69`
  for alerts, in every turn seen. So a release counts only from the executor
  that holds the channel.
- On cupcake the same lines come under the tag `GALACTUS` with no bracket, so
  nothing says who gave a channel up. In a turn with a reply her speech took
  `Dialog` over, and the recognizer's release came 34 ms later. Counted as
  hers, it put the music back up for the whole reply.
- Her speech logs `SpeechMediaPlayer:releaseForegroundFocus` just before its
  own release, and the recognizer does not. So a release after that line is
  hers, and any other is not. A new question can take `Dialog` between the 2
  lines, so the recognizer taking it does not end the wait. The dialog going idle,
  `DialogUXStateAggregator:executeSetState` with `to=IDLE` and
  `validTransition=true`, ends her hold too, if no such release is seen. In 2
  replies it came 10 ms before her release and 4 ms after.
- Only `Dialog` is told apart that way. On `Content` a release from a player
  she has left would read as her music stopping, and Sendspin would play over
  the next one. No such handover has been measured.
- cupcake logs no `SpeechSynthesizerState`, so nothing renews her hold there:
  a reply longer than 15 minutes loses its duck.
- A typed command takes `Dialog` too. A timer ringing takes `Alert`, and
  "stop" opened a recognizer turn on `Dialog` while it rang.

| channel | who | stream level |
|---|---|---|
| `Dialog` | listening and speaking | 20% |
| `Alert`, `Communications` | alarms, timers, calls | 10% |
| `Content` | her own music | the stream ends: see below |
| anything else | | 100%, and not held |

- `Communications` is not measured. The channel names are the Alexa SDK's,
  and all five are in the binary.
- The deepest holder wins. The levels match sendspinlite's on an Echo Show.
- An announcement from the media player ducks the stream to 20% too, and the
  deeper of it and Alexa's level wins.
- Her own music ends the stream. Two full-level streams over each other help
  nobody, and a gain cannot settle which one wins. While PuffinApp holds
  `Content`, the Sendspin client reports `available: false`, the spec's word
  for a player in use by an external system. The server then sends
  `stream/end` and takes the Dot out of its group, so a group playing on
  other speakers carries on without it. docs/sendspin.md has the client side.
- Measured on overdub-test, "play NPR on TuneIn" took `Content` on `e:63` and
  played as a `WHA` mixer stream from the multi-room daemon; "stop" released it
  on `e:63`. The Alexa SDK puts Bluetooth from a phone and Spotify Connect on
  the same channel, unmeasured here.
- "pause" releases `Content` and "resume" takes it again, so a paused song
  gives the Dot back to Sendspin. Her player logged under `e:63` from 5
  different threads in that one session: the executor is stable, the thread is
  not.
- Her music runs for hours, so its hold never expires. Instead the watcher
  keeps the pid of the PuffinApp that logged first, and releases every channel
  once `/proc` no longer has that process: when a line arrives under a new pid,
  and on the 2-second sweep, so a PuffinApp that dies silently is caught too.
  A new pid while the first process still runs changes nothing.
- The pid comes from `threadtime`, which prints the process id apart from the
  thread's. At boot on a radar Echo, `brief` showed one line under 1562, a
  thread of PuffinApp 1074.
- The gain moves linearly, a full swing taking 50 ms down and 300 ms up: 100%
  to 20% in 40 ms, and back in 240 ms. No click on either edge.
- At full gain the samples are not touched, so an unducked stream is
  bit-identical to before.
- A stream opened while a holder is held starts at the ducked level.
- It fails toward full level: each holder expires after a while, and when
  logcat exits the set is cleared before the retry.
- `Alert` and `Communications` expire 15 minutes after they were taken.
  `Dialog` expires by what PuffinApp last logged for it:

  | last line | expires after |
  |---|---|
  | her reply takes the channel | 15 minutes |
  | `SpeechSynthesizerState=PLAYING` | 15 minutes |
  | any other `SpeechSynthesizerState` | 1 minute |
  | her listening takes the channel | 1 minute |

- So the minute starts only once a line says she has stopped speaking. A
  missed release of her reply would otherwise hold the music at a fifth for 15
  minutes. The minute is a choice, not a measurement.
- A speech state line renews `Dialog` whoever holds it, and nothing else.
- A segment that plays longer than 15 minutes with no line loses its duck at
  the expiry. A reply that logs no state line keeps its duck for up to 15
  minutes.
- A story is many segments. On a radar, one ran at least 95 seconds as at
  least 29 segments, each logging `GAINING_FOCUS`, `PLAYING` and `FINISHED`.
  Each one started within 20 ms of the last one finishing. She took the
  channel once, at the start.
- A state line with no `Dialog` held takes nothing.
- Each start of logcat begins at that moment, with `-T` and the epoch time.
  `-T 1` replays the newest buffered line, and a channel taken in it may have
  been released while logcat was down. It prints a `beginning of main` divider
  first, and the replayed line may be any tag's, so dropping its first line
  would not do.
- So the watcher knows only what it has seen since it started. A daemon that
  starts, or a logcat that restarts, while her music plays reports the Dot
  available until she next takes the channel. That fails toward two streams
  playing, as Fire OS 5 always did.
- A channel that neither ducks nor is her music is not held.
- A call or an alarm longer than 15 minutes loses its duck at the expiry.
  Nothing in PuffinApp's log refreshes a call or an alarm.
- A follower that cannot start says so once. A tail that ran for a while and
  then failed is a new fault and is logged again.
- PuffinApp logs about a line a second, and logd prunes its lines out of the
  buffer: a `logcat -d` taken a minute later showed `chatty ... expire 18
  lines` where her focus lines had been. A live follower reads them as they
  arrive and caught every one. So read her focus by following, not by dumping.
- Fire OS 5 read `MediaFocusControl` from `system_server`, which logged
  Android's focus requests. biscuit, radar and donut have no Android audio
  stack, and nothing logs that tag there.

### Android's focus, on octave

- octave's Alexa logs neither `PuffinApp` nor `GALACTUS` focus lines, so the
  watcher follows `MediaFocusControl` there and nothing else:

```
AudioFocus  requestAudioFocus() from uid/pid 10044/2911 clientId=... req=3
AudioFocus  abandonAudioFocus() from uid/pid 10044/2911 clientId=...
```

- `req` is the kind of focus. Her music asks for 1, a full gain, and holds
  `Content`. Her speech and her timers both ask for 3, a transient gain that
  lets others duck. A client under `amazon.alexa.alerts` holds `Alert`, and any
  other transient gain counts as her speech.
- Each client holds and gives back its own, so none of the handover above
  applies, and 2 of a kind are held apart. A holder whose process is gone is dropped on the sweep.
- During her reply to a typed command a 440 Hz tone fell 14 dB, which is 20%,
  and came back after it, over the speaker and over Bluetooth.
- Her listening asks for 3 as well, under a client of its own. The 2 lines differ
  only in 2 hashes that change with the process, so nothing says which one
  listens. So `playing` reads `dialog` from the wake word on, and a hold whose
  release was missed lasts 15 minutes, not 1. Her reply's client
  asked 15 ms before the listening one gave its hold back, so the duck held
  across the 2: a tone fell at the wake word and came back after the answer.
- In a group with a donut, only octave ducked for her reply, and the donut kept
  its level. Her music took octave out of the group, and the donut played on.
- A timer read `alert` in `playing`. Its effect on a stream was not heard.

## A clip in the mixer

- A clip from the media player is a third source in the daemon's own mixer,
  beside the chime and a Sendspin stream. All three reach Fire OS 6's mixer as
  one stream. docs/api.md has where the clip comes from.
- The decoder writes into a queue that holds 2 seconds and makes it wait when
  full, so a fast fetch is not buffered whole in memory.
- Nothing sounds until 300 ms are queued or the clip has ended, so a slow
  fetch does not stutter from its first block. A clip shorter than that plays
  once it ends.
- The clip arrives at 48 kHz. The player runs at whatever rate a Sendspin
  stream last asked for, 44.1 kHz over Bluetooth, so the clip is resampled
  linearly when the two differ. At the same rate no sample is touched.
- The rate can change mid-clip, when a Sendspin stream opens at the other one.
  The read position then keeps a fraction, so the next frame is checked
  whatever the two rates are. Checking it only when they differed read one
  frame past the queue at the clip's end, and the panic took the writer and
  the daemon with it.
- A clip is not placed in time. It plays as it decodes.
- A clip ducks under Alexa with the same ramp as the stream, at the mixer's
  rate. It follows her level only: an announcement ducks the stream, and is
  the clip.

## Testing audio here

- **Never test with a sustained pure tone.** A 20-second 440 Hz sine pulses
  through every route, Alexa's included, and reads as a device-wide fault. The
  Echo's echo canceller misbehaves on a stationary tone. Use a sweep.
- Keep two controls: her own speech, from a typed command, and the file on
  the development machine.
- With a cable in the jack, Android routes to `headset`, but raw ALSA writes
  still reach the speaker. `STREAM_MUSIC` has a level per route.
- Device 23 stays `RUNNING` for about 10.5 seconds after a sound (`XRUN` by
  11). Wait for it between trials.
- The Dot hums while the substream is up. The stock volume sounds do the same
  with no daemon running.
- `sendevent` forks once per event, so an injected press costs 235-322 ms. Use
  it to compare two builds, not to time latency.

## The chime

- A press plays the daemon's own sound through the mixer, as a stream beside
  Alexa's.
- The chime is a mixer source so a stream plays through a press. A second press
  inside the first chime hears up to 80 ms of it before the restart.
- The player is stereo, and the chime is the same in both channels. The
  speaker sums them, so a chime in one channel would sound 6 dB quieter.
- On Fire OS 5, Alexa's `SpeechSynthesizer` took 691 ms against 33 ms, and
  needed four quirks of `SpeechInteractionManager`, one exact mp3 encoding, and
  a stack a debloated Dot may not run. Fire OS 6 offers no way to hand her a
  sound at all: docs/api.md has the search.
- A separate resident helper also measured 33 ms, but costs a second binary, a
  pipe, a child to supervise, and 10 MB.
- The target is `GOOS=android`. Go's linux runtime hangs before `main` against
  Bionic, with no output. Bionic folds pthread into libc while cgo still links
  `-lpthread`, so `build.sh` makes empty `libpthread.a` and `librt.a` stubs.
- The package is behind a build tag, so `GOOS=linux` still builds, with a stub
  player.
- The tones are the original recording's, measured by DFT: 880.0 Hz and
  1320.0 Hz, within 2 cents of A5 and E6, with no partial above the fundamental
  that matters.
- The chime is generated at both rates, once at startup. A mono 48 kHz clip
  took 12.7 ms on the Dot; the stereo clips are not timed. The resident cost is
  about 163 KB: clips of 76,800 and 70,560 bytes, and the 15,360-byte pool.

## The error tone

- `intercept` plays it when Home Assistant cannot answer a turn: it is not
  connected, the decoder does not load, the pipeline fails or takes more
  than 60 seconds from the turn's start, or the clip player refuses the
  answer's URL.
  docs/voice.md has the turn.
- It does not play when an answer plays, even one that came with an error.
  Home Assistant can leave after it sent the URL, for example.
- It does not play when a command worked and the pipeline had nothing to
  say.
- It does not play for a turn Alexa canceled, by a barge-in, a tap or a new
  wake word. That turn's answer is not played either, so it does not talk
  over what came next.
- It does not play for a wake word heard while the last turn is still
  closing. That wake word finds a turn already running.
- It does not play when nobody spoke after the wake word. Home Assistant
  reports that as an error, `stt-no-text-recognized`, but Amazon ends such a
  turn silently, and a television saying the wake word would otherwise beep.
  The same error after Home Assistant heard speech start (`STT_VAD_START`)
  means it could not make out what was said, and that plays the tone.
- A clip that the player accepts and then fails to fetch or decode ends in
  silence: the player reports that to Home Assistant, not to the relay.
- It is 3 beeps at A4, 440 Hz, 0.11 seconds each with 0.08-second gaps:
  low, so it does not read as the chime, and three short sounds, the S of
  SOS.
- It is generated like the chime, by the same renderer, with the same ramps,
  fade and gain, at both rates at startup. Its last beep ends at 0.49
  seconds and the clip at 0.60, so the fade falls on silence and the beeps
  are whole. The clips are 115,200 and 105,840 bytes, which takes the chime's
  resident cost from about 163 KB to about 384 KB.
