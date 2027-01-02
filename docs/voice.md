# Alexa's session

Alexa's session runs through this daemon on its way to Amazon.

Every Dot that installs the daemon works this way, whatever the voice mode,
which is what makes the install and the uninstall the part worth testing.

## What was measured

Measured on biscuit, Fire OS 6 8349.

- PuffinApp, Alexa's client on Fire OS 6, is Amazon's AVS Device SDK. It talks
  to Amazon through libcurl over HTTP/2, at the endpoint in
  `/system/etc/AlexaClientSDKConfig.json` (`acl.endpoint`,
  `https://avs-alexa-14-na.amazon.com`).
- The LIPC property `com.amazon.puffin AVSEndpoint` reads and sets that
  endpoint. A write takes effect at once: PuffinApp logs
  `MessageRouter:setAVSGateway`, drops its session with
  `reason=SERVER_ENDPOINT_CHANGED`, and dials the new endpoint. No app restart
  is needed.
- PuffinApp keeps the value in `/data/avs/resources/miscDatabase.db`, so it
  outlives a reboot.
- libcurl's CA path is `/system/etc/security/cacerts`, where each file is named
  by `openssl x509 -subject_hash_old`. Fire OS 6 also has
  `/system/etc/security/cacerts-sha1`, the same certificates named by
  `-subject_hash`. The daemon's authority goes into both. With it there,
  PuffinApp completed TLS and HTTP/2 with the relay and sent its requests: it
  does not pin Amazon's key.
- The relay's certificate names `127.0.0.1` and `localhost`, and the endpoint is
  `https://127.0.0.1:8443`.
- There is no `/etc/resolv.conf`, so the relay dials Amazon through the daemon's
  own resolver. With Go's default one, every request failed with
  `lookup avs-alexa-14-na.amazon.com on [::1]:53`.
- `OUTPUT` drops what no rule accepts, and loopback is not always among them.
  docs/pitfalls.md has what that looked like on donut.
- A reply that is merely written is a reply the device never sees. The
  long-lived request is answered with a status and nothing else until there is
  something to say, so the headers are flushed as soon as they are written.
- A request that ends with its headers goes on the same way. The HTTP/2 server
  hands the relay a body for every request, even one that ended with its
  headers, and the client sends any body with a length of 0 as a stream left
  open for one. So the downchannel `GET` went to Amazon as headers, then an
  empty data frame.
- A failure is answered with a failure. Amazon unreachable breaks the stream,
  which is what the device would see if the network ate the connection, and its
  own retry covers it. A status invented here is a status she never sent.

## Where the session goes

- The relay passes the session on to wherever `AVSEndpoint` pointed when the
  daemon started, until Amazon moves it. If it already pointed at the relay, a daemon before this one
  left it there, and the relay uses `acl.endpoint` from the SDK's config
  instead.
- The start always writes the relay, even if the endpoint already reads it. A
  daemon that found the relay there has just written `acl.endpoint`, and that
  write can land after the read.
- At boot the daemon starts before PuffinApp answers LIPC. On donut PuffinApp
  started 5 seconds before the daemon, and `lipc-get-prop` still exited 3. The
  relay did not start, and Alexa stayed `PENDING` on an endpoint with nothing
  behind it. So the first read is tried every second for up to 2 minutes.
- A daemon that cannot start the relay points the endpoint back at
  `acl.endpoint` if it still reads the relay. A daemon before it, stopped with
  SIGKILL, left it there, and nothing listens there now.
- The relay starts beside the ESPHome API, not before it. PuffinApp's LIPC
  calls can take 10 seconds each while its session changes, and the API would
  wait for all of them.
- The relay serves before the write, because PuffinApp dials the new endpoint
  at once, and the read-back can take 15 seconds.
- The daemon counts the relay as running from just before the write. A SIGTERM
  that arrives during the write's read-back still points Alexa back.

## When Amazon moves the session

Measured on donut, Fire OS 6 8888, with a US account.

- `acl.endpoint` is a North American endpoint on every build. An account from
  another region has a different home gateway: a German one's is
  `https://bob-dispatch-prod-eu.amazon.com`.
- After every endpoint change PuffinApp sends `Alexa.ApiGateway.VerifyGateway`.
  An endpoint that is not the account's home answers within 0.2 seconds with
  `Alexa.ApiGateway.SetGateway`, naming the home gateway. Pointed at
  `https://avs-alexa-eu.amazon.com`, the US Dot was sent to
  `https://bob-dispatch-prod-na.amazon.com`.
- PuffinApp then writes that gateway to `AVSEndpoint` itself, drops its
  session with `reason=SERVER_ENDPOINT_CHANGED`, and dials Amazon directly. The
  relay logs `req 1: relaying the response: context canceled`, and nothing
  after it: every turn bypasses the relay, and no mode applies.
- So the daemon reads `AVSEndpoint` every 30 seconds. A gateway other than the
  relay becomes the relay's upstream, and the endpoint is pointed back at the
  relay. PuffinApp verifies the gateway again through the relay, and Amazon
  accepts it. A move bypasses the relay for at most 30 seconds.
- Amazon can move the session before the first write is read back. The
  read-back then never sees the relay, so a different gateway there counts as
  a move, not as a failed start.
- A stop cancels the write that points Alexa back. The installer sends SIGKILL
  8 seconds after SIGTERM, and a stop that waited out a slow write would leave
  Alexa on a relay that is gone.
  A write of the relay can land late, canceled or not. So until a read shows the
  relay, a stop writes the gateway even if the endpoint already reads it.
- A stop leaves the endpoint alone when Amazon moved it and the daemon has not
  followed yet.
- PuffinApp verifies only after an endpoint change. After a SIGKILL of the
  daemon it reconnected to the next one with no `VerifyGateway`, and that one
  relayed to `acl.endpoint`. A power cut leaves the same state. So a daemon that
  finds the relay in `AVSEndpoint` writes `acl.endpoint` first, and its own
  write of the relay is then a change.
- A clean stop gives Alexa the gateway the relay last followed, not the one it
  started with. Otherwise every stop put a German account back on the North
  American endpoint, every start was moved off the relay again, and a restart
  never helped.
- PuffinApp keeps the gateway in `miscDatabase.db`, table
  `avsGatewayManager_verificationState`, as `gatewayURL` with `isVerified`.
- A live capture:

```
adb logcat -v time | grep -E 'setAVSGateway|ApiGateway|SERVER_ENDPOINT_CHANGED'
```

## The session on cupcake

Measured on cupcake, Fire OS 6, with a US account.

- Alexa is `amazon.speech.sim`, and its engine is the same AVS Device SDK. The
  relay, the certificate and `VerifyGateway` work as above. She does not pin
  Amazon's key. The authority in `cacerts-sha1` alone is enough, so the daemon
  leaves `cacerts` as it is: on Android every other app trusts that one.
- There is no LIPC. She reads `persist.amazon.scl.host` when she starts, and
  only then. About 3 seconds later she saves it as `gatewayURL` in
  `/data/data/amazon.speech.sim/databases/miscDatabase.db`, with `isVerified`
  false. She saves it whether or not the endpoint answers. She connects about 9
  seconds after that, and `isVerified` becomes true.
- With the property empty she uses the saved gateway. So clearing the property
  does not undo it: she kept dialing a relay that was gone.
- So a write sets the property, kills `amazon.speech.sim`, waits for the saved
  gateway to match, and clears the property. Android starts her again. The
  saved gateway is then the only state, as `AVSEndpoint` is elsewhere, and a
  read is a read of that database.
- Every write cuts off what she is saying. If she will not stay on the relay,
  the daemon tries again after 30 seconds, then after twice as long each time,
  up to an hour. An hour without a move, past the end of the wait, starts that
  over.
- A stop during the start's write ends it, and the start writes nothing after
  that. The stop then writes Amazon's gateway back. A write the stop could not
  cancel would land after the stop's own, on a relay that is gone.
- A daemon killed between setting the property and her saving it leaves it set,
  and she would take the relay up at her next start. So a daemon whose relay
  does not start clears it, even when the saved gateway is Amazon's.
- She can save it after the write's 15 seconds are over. The write then counts
  as failed and the property is still set, so the daemon clears it when it next
  finds the relay saved.
- `acl.endpoint` is inside her APK, so the daemon and the installer name
  `https://avs-alexa-14-na.amazon.com` themselves.
- No hybrid engine runs as a process of its own, and uid 5001 is not hers. So
  `intercept` cuts nothing off. In 3 intercepted turns the log held only the
  relay's own directives, and Amazon's `Speak` and `StopCapture` came in every
  turn of `monitor` just before. That is Amazon not answering, not a count of
  what was sent.
- `/proc/net/xt_qtaguid/stats` cannot give that count: it missed the audio the
  daemon itself sent to Home Assistant.
- The recognizer gives `Dialog` back before the answer plays, so the answer is
  not ducked. The clip started 20 ms after the release in 2 of 3 turns.

## Why octave has no voice modes

- Both halves need a permanent root. The certificate goes under `/system`,
  which verity seals there: docs/deployment.md, "A sealed system".
- The gateway Alexa saves is in `/data`, so it outlives a reboot, and the relay
  does not. After a power cut she would dial a relay that is gone, with no root
  left to point her back.
- So the daemon starts no relay there, and offers neither the voice select nor
  the satellite. `--uninstall` has nothing of Alexa's to undo.

## What it changes

- `com.amazon.puffin AVSEndpoint`, a property outside this daemon's namespace.
  On cupcake it is the gateway Alexa saves, set through
  `persist.amazon.scl.host` and a restart of `amazon.speech.sim`.
- One file under `/data/local/bin`, which the daemon creates on first run, and
  two under `/system`: `cacerts/4c55d173.0` and `cacerts-sha1/cbac1ab7.0`, of
  which cupcake gets only the second. Each
  always lands under the same name, so nothing has to be kept to remember it
  by; `internal/avs` pins both names with a test, and `--uninstall` names them
  directly.

`--uninstall` undoes all three and reads each one back. docs/deployment.md has
that order and why it is that order.

## What depends on it staying up

**If the daemon is not running, Alexa cannot answer.** The endpoint still points
at it. A clean shutdown puts it back, but init stops the daemon with SIGKILL, so
only `--uninstall` reliably does. The boot script restarts a daemon that died 5
seconds later.

## The voice mode

`voice_mode` is a select, kept in `persist.overdub.voice_mode`, and it starts
in `pass through`. The property is written after the mode changes, not while the
API holds its lock: `setprop` and its read-back can take seconds. The button modes are not kept; this one is, because a
reboot that changed how the house hears you would be a silent change.

| mode | what the relay does |
|---|---|
| `intercept` | answers each turn through Home Assistant |
| `monitor` | reads Alexa's answers and publishes them |
| `pass through` | passes the session on |

- In every mode, the relay parses the JSON of each event Alexa sends and uses
  only its namespace and name, to notice a change to one of her settings. It
  reads a copy as the upload passes, so it holds nothing back. It neither logs
  nor keeps the copy, and it skips the audio. docs/api.md has the events.
- `monitor` reads Amazon's replies, the answers to a wake word and the
  downchannel both, and changes nothing in them. Each `SpeechSynthesizer.Speak`
  gives its words to `alexa_reply`.
- The words are the cues of the Speak's WEBVTT `caption`. A line right before
  a timing line is a cue's identifier and is dropped; any other line is words,
  a bare number included. A Speak with no caption gives its SSML with the tags
  removed.
- One question can draw more than one Speak. Asked for the weather on an Echo
  Dot (3rd Generation), Amazon sent 2, 0.3 seconds apart, and another time 3,
  1.0 and 1.6 seconds apart. So each Speak is published as it arrives, as a
  state of its own, and the history reads as the whole answer.
- Joined, the answer outgrew the sensor: Home Assistant refuses a state over
  255 characters, and the weather ran past it. A Speak over 255 bytes is
  split at the last space that fits, or on a character when a word is longer.
- A joined answer also had to wait for its last Speak. Waiting 1 second for
  quiet published the 3-Speak weather 3 times, and no wait is long enough for
  every answer.
- Speaks are published in order by one goroutine, so a slow Home Assistant
  does not hold Alexa's reply on its way through. Its queue holds 16; a Speak
  past that is dropped and logged. One that reaches the head of the queue
  after `monitor` ends is dropped, and so is one that lands after the mode
  has changed.
- Leaving `monitor` empties `alexa_reply` and publishes it empty.
- The reply is published on its own, not by waking the sensor poll, which
  would run the firewall check and every other read to send one string.
- The poll does not carry the reply. It reads every sensor before it
  publishes, so a poll that read the old answer just before a new one was
  published would put the old one back. Each publish of the reply reads it
  under a lock of its own, so the last one sends the newest words.
- Amazon never sends what it heard. A reply carries the caption and SSML of
  the answer and no transcript, so the question cannot be published.
- The log gets the length of each Speak, not its words.
- A delimiter counts only at the start of a line, as the multipart format
  has it. Audio bytes that spell the boundary are audio.
- The relay looks only at JSON parts. An audio part is skipped as it passes,
  keeping less than one boundary of it. A JSON part is held to 64 KB, and a
  longer one is skipped.
- `monitor` asks Home Assistant nothing. Sending the audio to Home Assistant
  as well would run its whole pipeline, which acts on a command Alexa also
  acts on, and answers too.
- The relay is the same in both modes, so a mode change takes effect at once,
  without dropping Alexa's session. A part already passing when `monitor` is
  chosen is skipped.

## Intercept

In `intercept`, the relay answers each `Recognize` itself, through the
satellite, and Amazon never sees it.

- So no voice command reaches Alexa in this mode: her timers, alarms,
  reminders, music and smart-home control all stop, and so does what the
  hybrid engine runs offline. The Dot does what Home Assistant's pipeline
  does.
- The engine does not act behind Home Assistant's back. PuffinApp's router
  (`HR-RouterActor`) sends a turn's audio to the cloud and the engine
  (`routingMode=HYBRID`) and lets one win. Asked for a timer in `intercept`,
  the engine answered `ClearDecision` with `executionStrategy=CLOUD_ONLY` and
  aborted, the relay's directives won (`CloudWon`), and no timer was set.
- Home Assistant runs timers on a satellite only when it sets the timers
  flag, and this one does not, so a timer fails in Home Assistant too.

- The relay reads the first part of every event upload before it forwards
  any of it. The upload's boundary, `WhooHooZeerOoonie=`, ends in `=`, which
  a strict MIME parser refuses unquoted, so the boundary is read by hand when
  the strict parse fails. Without that, every turn passed to Amazon.
- `Alexa.AudioFrontEndController` events, `OneMicAudio` and
  `DeviceAudioFeaturesReport`, get a 204 from the relay. `OneMicAudio` is
  about 1.4 seconds of the wake word and what follows, and both arrive before
  the `Recognize`, so they are kept from Amazon whatever happens to the turn.
- PuffinApp sends every event twice: once on its AVS session, through the
  relay, and once to Amazon's hybrid engine, `AlexaHybridExecutor`, over local
  sockets. The hybrid engine's copy of a `Recognize` carries the audio as
  16 kHz PCM, and the engine has its own TLS connection to Amazon. With only
  the relay holding the turn back, the engine sent 140,856 bytes off the Dot
  during one turn and none in 20 seconds of quiet, and Amazon answered on the
  session's downchannel with the turn's own `dialogRequestId`: a `Speak`, a
  `StopCapture` and a `TurnOn`. Alexa then spoke over Home Assistant.
- So `intercept` also cuts the hybrid engine off the network:
  `OUTPUT ! -o lo -m owner --uid-owner 5001 -j REJECT`, inserted first in
  the chain, ahead of its `wlan0` accept. uid 5001 is `ahe` on biscuit, radar
  and donut, and Amazon's own `ahe_out` chain names it by number. The engine still answers PuffinApp locally, so Alexa logs no error.
  With it cut, the engine tried 4 connections, 240 bytes, and Amazon sent
  nothing for 2 turns.
- The rule goes in only once the relay is serving and Alexa points at it. A
  relay that fails to start leaves the engine alone, since Alexa then talks
  to Amazon directly.
- The rule is re-asserted every 30 seconds while `intercept` holds, because
  netd rebuilds the chain. The re-assert checks, under the chain lock, that
  the cut is still wanted, so one that lands just after a restore does not
  put the rule back. Leaving `intercept`, a clean shutdown, a daemon
  start in another mode and `--uninstall` all delete it. A reboot clears it
  too.
- No turn goes to Amazon in this mode. When Home Assistant has not
  subscribed, the Dot has no clip player, a turn is already running, or the
  decoder does not load, the relay answers the upload with a bare
  `RequestProcessingCompleted`. That is what Amazon sends for the wake word
  alone, and it ends the capture. A pipeline that fails ends the turn the
  same way, after the usual `SetEndOfSpeechOffset` and
  `RequestProcessingStarted`. The daemon then plays its error tone in most of
  these cases; docs/audio.md has which. A Dot with no clip player has no
  mixer to play it on.
- The audio goes to Home Assistant as 16 kHz PCM, 100 ms at a time, from the
  end of the wake word. A tap or a follow-up has no wake word, and goes whole.
- The audio is raised before it goes. Alexa's upload is quiet: spoken commands
  peaked at 213 to 1,254 of 32,767 on donut. Home Assistant Cloud returned no
  text for 5 of 9 such commands, and the same 5 failed again when replayed
  through its speech to text. Raised, all 9 were understood.
- The gain starts at 64 and falls so that the loudest sample so far reaches
  16,000. It never rises again in a turn, or a pause would raise the room's
  noise. Each 100 ms slides to its new gain, and a sudden shout is held under
  full scale.
- A fixed gain of 64 also gave text for all 9, but it clipped the loudest one
  until Home Assistant's speech detection never saw it start. Home Assistant's
  own auto gain, at its maximum, recovered 1 of the 5.
- The level of the wake word is not used. One speaker said it 5 times louder
  than the command after it, and a gain set from it left that turn without
  text. A tap has no wake word at all.
- The capture ends when Home Assistant hears the end of speech, when the
  pipeline ends, or when the Dot ends the upload. The relay then answers the
  upload with `SetEndOfSpeechOffset`, counted from the start of the audio, and
  `RequestProcessingStarted`, and the Dot closes the upload.
- If Home Assistant has heard no speech start (`STT_VAD_START`) in 7.3
  seconds, the relay ends the capture, as Amazon does. Once speech starts,
  Home Assistant's silence detection decides: 0.7 seconds of silence by
  default, 1.25 relaxed and 0.25 aggressive, set by the Dot's
  `finished_speaking_detection` select (`assist_pipeline/vad.py`).
- Home Assistant caps a command at 15 seconds: its `VoiceCommandSegmenter`
  has `timeout_seconds = 15.0`, counted from the start of the audio. A
  71-word question spoken without a pause ended there twice, 15.3 and 15.9
  seconds from the turn starting to the answer, with the first 300 or so
  characters transcribed. Amazon has no such cap: it listened to a recorded
  question for 20.7 seconds.
- The relay's own cap, 17 seconds, is only for a detector that never
  answers: Home Assistant's 15, with room for the audio starting after the
  wake word and for the end event to arrive. A whole turn has 60, because
  after listening come the conversation agent and the spoken answer, and an
  LLM agent can take tens of seconds.
- All of this assumes Home Assistant runs its own speech detection, which it
  does when the speech-to-text engine sets `requires_external_vad`, the
  default (Home Assistant Cloud, Whisper). A Wyoming engine that does its own
  detection gets no `STT_VAD_START` and no `STT_VAD_END` from Home Assistant,
  so the relay's 7.3-second limit would end every capture at 7.3 seconds. The
  satellite cannot tell: Home Assistant does not pass the setting on.
- A pause inside a question can end it early. A recorded 20-second question
  with a pause of about a second between sentences ended at that pause in 4
  of 7 plays, on both `default` and `relaxed`.
- Amazon ends a turn with nothing said after the wake word by sending
  `StopCapture`, and Alexa goes idle 0.2 to 0.3 seconds later. Timed from
  PuffinApp entering `LISTENING`, over 30 turns that Home Assistant's text to
  speech spoke from a nearby Echo:

  | Echo | turns | shortest | median | longest |
  |---|---|---|---|---|
  | Echo Dot (2nd Generation) | 12 | 6.26 s | 7.45 s | 8.83 s |
  | Echo (2nd Generation) | 12 | 6.54 s | 7.30 s | 8.43 s |
  | Echo Dot (3rd Generation) | 6 | 6.96 s | 7.13 s | 7.24 s |

  The spread suggests a silence detector, not a fixed clock. The median of
  all 30 is 7.25 seconds.
- When two Echos hear one wake word, Amazon lets one answer and sends the
  other `StopCapture` about 1.1 seconds in. Those turns are not counted above.
- Speech that stops part way ends the turn about a second later. "Alexa, what
  is" was cut 1.71 to 2.72 seconds after `LISTENING`, with
  `SetEndOfSpeechOffset` and `RequestProcessingStarted`, and answered.
- Speech that goes on is not cut. A recorded question of about 20 seconds
  kept Amazon listening for 20.73 and 20.75 seconds, the whole of it. A
  synthesized one of about 10 seconds ended at 10.04 to 10.19 seconds, which
  is where it stopped, not a cap.
- Amazon's cloud also rejects some wake words about 1.1 seconds in, with the
  same `StopCapture`, though no other Echo woke. The long question drew it
  more often than short ones.
- Each part is written with the next delimiter behind it. The Dot dispatches
  a part only when the delimiter after it arrives, so a part written alone
  would wait for the next one.
- The satellite turn closes once Home Assistant has answered, before the
  answer plays. Held open, it made a wake word said during the answer find a
  turn already running, and that turn went to Amazon.
- The answer is Home Assistant's FLAC, played by the clip player as an
  announcement. `RequestProcessingCompleted` goes before it plays, and the
  reply ends, so the answer and the error tone play after the turn, as
  Amazon's do.
- Sent after the answer, it kept the recognizer's hold on `Dialog` for the
  whole answer. Alexa releases `Dialog` when the turn ends: on a donut, the
  release came 12 ms after `RequestProcessingCompleted`. A clip ducks to 20%
  under `Dialog` (docs/audio.md), so every answer and every error tone played
  about 14 dB down.
- So the ring shows Alexa thinking only until Home Assistant answers. A wake
  word during the answer starts a new turn, and the answer plays on under it
  at the ducked level.
- No `Speak` is sent, so the Dot sends no `SpeechStarted` or
  `SpeechFinished`, which Amazon answers with a 400 for a token it never
  issued. No `TurnOn` is sent either, so there is no follow-up without the
  wake word.
- A turn has 60 seconds from its start to Home Assistant's answer, and the
  answer has 2 minutes to play.
- The log gives the length of what Home Assistant heard and said, not the
  words.

## The satellite

`internal/esphome` offers the Dot to Home Assistant as an ESPHome voice
satellite, so a pipeline can run over the API session Home Assistant already
holds. `intercept` starts its turns.

- `DeviceInfoResponse` sets 2 of `voice_assistant_feature_flags`: the voice
  assistant and API audio. Without API audio, Home Assistant takes no audio
  over the API, and drops what is sent.
- A Dot with no clip player is not a satellite. Its media player lists no
  announcement format, and Home Assistant then makes the answer in the TTS
  engine's own format, often MP3.
- The speaker flag is not set. With it, Home Assistant streams the answer as
  16 kHz WAV over the API. Without it, Home Assistant makes the answer in the
  media player's announcement format, FLAC, which the clip player already
  plays. `TTS_END` carries its URL.
- The announce flag is not set. With it, Home Assistant waits up to 5 seconds
  for a wake word configuration on every connect, and nothing here has one.
- A turn starts with `VoiceAssistantRequest` and no flags, so Home Assistant
  starts at speech to text. The audio goes as `VoiceAssistantAudio`, 16-bit
  little-endian PCM. `end` stops the run when the audio is done.
  `VoiceAssistantRequest` with `start` false aborts it, and a canceled turn
  sends that.
- The request carries `audio_settings` with `volume_multiplier` 1. Home
  Assistant 2026.12.0 and 2026.12.1 pass its 3 fields to the pipeline. A
  request without them gives a multiplier of 0, and the pipeline multiplies
  every sample by it. Speech to text then hears only silence, and the turn
  ends on the relay's 7.3-second quiet limit with `stt-no-text-recognized`.
  2026.11 ignores the field, and 2026.12.2 changes a multiplier of 0 to 1.
  Noise suppression and auto gain stay 0, so Home Assistant does not change
  the samples: the relay has already raised them.
- Audio goes in messages of at most 8,000 samples, half a second. The relay
  can hold more than that before a turn starts, when the `Recognize` metadata
  arrives late: 1.25 seconds once went as one 40,004-byte message, over the
  32,748-byte frame, and the daemon dropped Home Assistant's connection.
- The speech ends at `STT_VAD_END` or `STT_END`. The run ends at `RUN_END` or
  an `ERROR`.
- Events carry no run id, and Home Assistant sends `RUN_END` after an
  `ERROR`. So a turn ignores every event before its `RUN_START`, or a late
  `ERROR` or `RUN_END` from the last run would end the next turn. Home
  Assistant sends `RUN_START` before it validates the pipeline, so a run that
  fails validation still sends one.
- A turn has no deadline of its own. Home Assistant sends no event at all for
  a pipeline it cannot find, so the context a turn starts with must carry one.
- Closing a turn sends `VoiceAssistantAnnounceFinished`. Without it, Home
  Assistant shows the satellite as responding until the next turn starts.
- The last connection to subscribe is the satellite. A new one ends the old
  one's turn, and so does a disconnect. Events from any other connection are
  ignored.
- Every send checks, under the server lock, that the turn is still the
  current one. A disconnect closes the connection's send queue, and a send on
  a closed queue panics, which restarts the daemon.

## A directive of the daemon's own

- The relay writes `EqualizerController.SetBands` into the downchannel when Home
  Assistant sets the equalizer. docs/api.md has why it goes through Alexa.
- PuffinApp acts on a part only when the next delimiter arrives. So the relay
  writes the part and then a delimiter, and Amazon's next part starts after
  that one.
- It writes only where the last bytes that passed are a delimiter. Amazon leaves
  the stream there between directives, with or without the line end, and the
  relay handles both. Anywhere else the directive would land inside a part, so
  it is refused, and the daemon sets the level another way.
- A write to a response whose handler has returned panics in `http2`, and a panic
  ends the daemon. So the downchannel is closed, under its lock, before the
  handler returns.
- This directive is safe to add because only the Echo acts on it. Alexa
  reports the result to Amazon as she does for one of Amazon's own.

## What this does not do

- `monitor` and `pass through` change nothing that Amazon sends. The one thing
  the relay adds, in every mode, is the equalizer's directive.
- Outside `intercept`, nothing is cut: the hybrid engine reaches Amazon as
  it always did.
- No mode holds a Home Assistant credential. `intercept` uses the API session
  Home Assistant opened.

## The audio Alexa uploads

Measured on biscuit, Fire OS 6 8349, from turns that Home Assistant's text to
speech spoke to the Echo through another Echo's speaker.

- A turn is a `SpeechRecognizer.Recognize` event: a `metadata` JSON part, a
  `wakewordEngineMetadata` part on a wake-word or follow-up turn, then an
  `audio` part, streamed as the user speaks.
- The audio is Opus: fixed 80-byte packets, each one SILK wideband, 16 kHz
  mono, 20 ms (TOC configuration 9), padded to a constant 32 kbit/s. A packet
  decodes on its own, with no container around it.
- `internal/opus` splits the stream into packets, carrying a part packet into
  the next chunk. The 80 bytes never change, so no length prefix is read.
- The device decodes them. `/system/lib/libopus.so` is libopus 1.5.2 and
  exports `opus_decoder_create`, `opus_decode` and `opus_decoder_destroy`. It is
  the same file on biscuit, radar and donut, with md5
  `2f7b3859e3d6834cd02f646f756f862b`.
- A wake-word turn starts 0.5 seconds before the wake word.
  `initiator.payload.wakeWordIndices` gives the word's start and end in samples:
  8000 and about 17,100 to 18,100. Samples before `endIndexInSamples` are the
  pre-roll and the word. A tap (`TAP`) and a follow-up
  (`NATURAL_ATTENTION_SPAN`) carry no indices, and start where the user does.
- `wakewordEngineMetadata` is the wake-word engine's telemetry and an acoustic
  fingerprint (`KWFP`), not audio.
- Each wake also sends `Alexa.AudioFrontEndController.OneMicAudio`, about 1.4
  seconds of single-microphone Opus around the wake word, as an event of its
  own.

The decoder runs only on the device, so its test does too. CI runs the rest of
the package. From a tree that `build.sh` has built:

```sh
CC=$(ls "${ANDROID_NDK_HOME:-/opt/homebrew/share/android-ndk}"/toolchains/llvm/prebuilt/*/bin/armv7a-linux-androideabi22-clang) \
  CGO_ENABLED=1 CGO_LDFLAGS="-L$PWD/build/stublibs" GOOS=android GOARCH=arm GOARM=7 \
  go test -c -o build/opus.test ./internal/opus/
adb shell mkdir -p /data/local/tmp/opus-test/testdata
adb push build/opus.test /data/local/tmp/opus-test/
adb push internal/opus/testdata/turn.opus /data/local/tmp/opus-test/testdata/
adb shell 'cd /data/local/tmp/opus-test && ./opus.test -test.v'
adb shell rm -r /data/local/tmp/opus-test
```

`adb shell` exits 0 even when a test fails. Read the result in the `-test.v`
output: `PASS` on the last line.

`testdata/turn.opus` is one captured turn, "Alexa, what time is it?" in Home
Assistant's voice. The test checks its loudness every 100 ms against what
macOS's libopus decodes from the same packets.
