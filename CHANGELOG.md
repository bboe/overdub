# Changelog

This file lists the changes in each overdub release that a user can see. The
format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and
the versions follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- A Bluetooth speaker can be paired, connected, disconnected and forgotten from
  Home Assistant, without Amazon's app.
- Support for the Echo Input, codename cupcake: the buttons, the sensors, the
  microphone mute, the volume, the chime, clips, Sendspin, the voice modes, Alexa
  commands and the Bluetooth controls. It has no LIPC, so the relay
  reaches Alexa through the `persist.amazon.scl.host` setting and the
  credential is read from the encrypted v2 store with a keystore helper.
- Home Assistant shows sliders for the bass, midrange and treble of an Echo (2nd
  Generation) and an Echo Dot (2nd and 3rd Generation). They stay in step with
  the equalizer in the Alexa app.
- On the same models, Home Assistant shows Alexa's do not disturb, her sounds at
  the start and end of a request and when Guard detects a sound, the volume of her
  alarms and timers, and whether an alarm gets louder gradually. The Echo Input
  has them too, except for do not disturb.
- Support for the Echo Studio (1st Generation), codename octave, on a temporary
  root. overdub runs there until the next reboot, and the installer never
  reboots it. It has everything but the voice modes, the restart button and
  the `set_adb_keys` action, which need an unlock that lasts, and Alexa's
  settings above. It also has a switch for the stereo spatial enhancement.

### Changed

- The installer stops before it changes anything on a device that is not a
  supported Echo.

### Fixed

- A Bluetooth speaker that connects while an Echo starts no longer stays much
  louder than the volume shows.
- A Sendspin stream gets back in step at once after its sound stalls. It could
  stay up to 50 ms late, and take a minute or more to catch up.
- The chime, clips and Sendspin work again after Amazon's sound mixer restarts.
  They stayed silent until the daemon restarted.
- Sendspin on a Bluetooth speaker no longer plays about 0.2 seconds before other
  players. Set back any output delay that made up for it.
- Sendspin on an Echo (2nd Generation) no longer plays about 26 ms after other
  players. Set back any output delay that made up for this or the next 2.
- Sendspin through the audio jack of an Echo (2nd Generation) or an Echo Dot (2nd
  and 3rd Generation) no longer plays about 20 ms before other players.
- Sendspin on an Echo (2nd Generation) and an Echo Dot (2nd and 3rd Generation)
  no longer plays a 44.1 kHz stream another 17 ms late.

## [0.5.2] - 2026-12-28

### Fixed

- `intercept` understands a quiet voice better. Alexa's audio reached Home
  Assistant so quietly that speech to text could return nothing, and the Echo
  played its error tone. The daemon now raises each command to a normal level
  before it sends it ([#175], for [#171]). Reported by
  [loki-sft](https://github.com/loki-sft).

## [0.5.1] - 2026-12-27

### Fixed

- Voice modes work again for an account outside North America. Amazon moved
  Alexa's session to the account's home gateway, and she then talked to Amazon
  directly, around the daemon, until the next restart moved her back and the
  cycle repeated. The daemon now follows the move ([#173], fixes [#172]).
  Reported by [loki-sft](https://github.com/loki-sft).

## [0.5.0] - 2026-12-12

### Added

- An illuminance sensor reads the Echo's ambient light sensor, in lux, once a
  minute. A reading is sent when it moves at least 5 lux and 10% from the last
  one sent.

## [0.4.3] - 2026-12-12

### Fixed

- `intercept` works again on Home Assistant 2026.12.0 and 2026.12.1. Those
  releases read a voice turn without audio settings as a volume multiplier of
  0, so speech to text heard only silence. A turn now sends a multiplier of 1
  ([#164], fixes [#163]). Reported by [heimoko](https://github.com/heimoko)
  and [DaSmarttus](https://github.com/DaSmarttus).

## [0.4.2] - 2026-12-07

### Changed

- The installer reboots the Echo to start the daemon when init has no overdub
  service, as after a first install, new firmware or a slot switch. It no
  longer asks you to reboot ([#162]).

## [0.4.1] - 2026-12-03

### Added

- The installer is on PyPI as `overdub-installer`. Run it with
  `uvx overdub-installer@latest <name>` ([#157]).

### Changed

- One installer installs overdub and, with `--uninstall`, removes it. It
  replaces the separate install and uninstall scripts ([#159]).

## [0.4.0] - 2026-12-02

v0.3.0 is the last release for Fire OS 5.

### Added

- Support for Fire OS 6 on the Echo Dot (2nd Generation) and the Echo (2nd
  Generation) ([#142]). Tested by
  [cirolaferrara](https://github.com/cirolaferrara) on an Echo Dot (2nd
  Generation).
- Support for the Echo Dot (3rd Generation). overdub finds the buttons by
  their keys ([#125]). Requested by
  [cirolaferrara](https://github.com/cirolaferrara) in [#112].
- The installer moves an Echo on Fire OS 5 to Fire OS 6 through firebreak, and
  keeps its keys ([#136]).
- Alexa's session goes through the daemon ([#135]). A voice mode select chooses
  what the daemon does with it: `pass through`, `monitor` or `intercept`
  ([#137]).
- In `monitor`, the daemon reads Alexa's answers ([#137]).
- The Echo is a Home Assistant voice satellite ([#148]). In `intercept`, Home
  Assistant answers Alexa's turns instead of Amazon ([#147], [#149], [#151],
  [#152], [#155]). The Echo beeps when Home Assistant cannot answer ([#150]).
- A restart button ([#146]).
- Pause and play on the Echo's speaker entity act on its Music Assistant group
  over Sendspin, so Home Assistant's pause and resume intents work ([#156]).
- Home Assistant sets the adb keys, listed by name ([#127], [#134]).
- The installer says why adb is open, and how to lock it, when
  `ro.adb.secure` is not 1 ([#128]).
- A sensor names what is playing: Alexa, a clip or Sendspin ([#132]).
- The update entity offers the newest release the Echo can run, from a signed
  manifest ([#139]).

### Changed

- Sound plays through Fire OS 6's mixer ([#118]). A media player clip plays
  through the mixer too, transcoded to FLAC by Home Assistant ([#123]).
- overdub installs through root adb and runs as an init service ([#119]).
- The volume and its mute go through LIPC ([#120]).
- The microphone mute goes through the privacy driver. Home Assistant can mute
  the microphones but not unmute them: only the button turns them back on
  ([#126]).
- The Alexa credential comes from `map.db`, and MapDump is gone ([#121]).
- The Sendspin duck follows Alexa's focus through PuffinApp, and the stream
  yields to her music ([#122]). A duck for her reply ends a minute after she
  stops ([#145]).
- The route comes from audiod, and the Bluetooth speaker from btclient ([#131]).
- The release tarball is named for Fire OS 6. An update on a Fire OS 5 Echo
  says how to move ([#138]).
- The blueprint is called the Echo action button, with an `echo` device
  input. Existing automations need the new path and input name ([#140]).

### Removed

- Support for Fire OS 5 ([#142]).
- The Network ADB select ([#127]).
- The jack and Bluetooth volume sensors ([#120]).
- The `speaker_playing` sensor. The `playing` sensor replaces it ([#132]).
- The `intercept` mode of the mute button ([#141]).

### Fixed

- The key readers restart onto the button clone after the daemon makes it
  ([#124]), and when one holds any destroyed input node ([#130]).
- The daemon moves a speaker's AVRCP node aside while a key reader restarts
  ([#133]).

## [0.3.0] - 2026-11-12

### Added

- The Sendspin stream ducks while Alexa holds audio focus ([#106]).
  Contributed by [Alastair McFarlane](https://github.com/alitheg).
- The daemon pairs with a Sendspin server over the pairing key, as
  aiosendspin 10 does ([#113]).
- The daemon plays only for a paired Sendspin server ([#115]).
- Music Assistant pairs through Home Assistant, with no pasted token ([#116]).
- Home Assistant updates the Echo through an update entity ([#117]).

### Changed

- The install and uninstall scripts are in Python and print one line per step
  ([#78]). The install skips what is already installed and restarts the daemon
  only when it must ([#79]). The uninstall says when there is nothing to remove
  ([#80]).
- `deploy/dot_firmware.py` roots an Echo through
  [firebreak](https://github.com/bboe/firebreak) ([#111]).

### Fixed

- The daemon keeps a Sendspin server that activates with no role, and ranks
  servers when every slot is taken ([#114]).

## [0.2.0] - 2026-09-25

### Added

- A Sendspin player. It plays what a Sendspin server sends, in FLAC and in
  stereo, and a switch turns it off ([#31], [#38], [#39], [#40], [#41], [#42],
  [#43], [#44], [#66], [#67]).
- A Sendspin server or Home Assistant sets the player's output delay ([#45],
  [#46]).
- The volume is set outright, and offered over Sendspin ([#49]).
- Home Assistant mutes the Echo, and the mute holds the volume keys ([#50]).
- The Sendspin stream plays on a Bluetooth speaker ([#61]), at 44.1 kHz ([#71]),
  with a longer lead and buffer ([#73], [#74]).
- Sensors for the level a paired speaker plays at ([#55]), the route the Echo
  plays out of ([#56]) and the name of its Bluetooth speaker ([#60]).

### Fixed

- The player corrects a stream's timing one frame at a time ([#47]).
- The player discards buffered audio when a server ends the stream ([#48]).
- The daemon reads the output delay under the lock that writes it ([#52]).
- Only one flash writer at a time holds a property ([#53]).
- The frame count no longer overflows after 53 hours ([#72]).

## [0.1.0] - 2026-09-13

The first release, for Fire OS 5.

### Added

- Home Assistant finds the Echo over mDNS and talks to it over ESPHome's
  encrypted API ([#2], [#4], [#5]).
- The action button: gestures Home Assistant knows, and three modes that hand
  each press to Home Assistant, to Alexa, or to both ([#18], [#19], [#20]).
  The mute key has a button of its own ([#21]).
- The chime sounds without Alexa ([#17]).
- Sensors for uptime ([#2]), the Wi-Fi signal ([#6]), the speaker volume
  ([#7]), the CPU temperature ([#9]), available memory ([#10]), the jack's
  volume and whether anything is in it ([#11]), whether the speaker is playing
  ([#14]) and whether the Echo is registered ([#29]).
- Home Assistant sets the volume ([#26]), mutes the microphone ([#23]) and opens
  adb over the network ([#22]).
- Home Assistant plays a clip through Alexa ([#28]) and runs Alexa commands
  ([#30]).
- Home Assistant shows which version is running ([#37]).
- Precompiled binaries on each release ([#34]).

[Unreleased]: https://github.com/bboe/overdub/compare/v0.5.2...HEAD
[0.5.2]: https://github.com/bboe/overdub/compare/v0.5.1...v0.5.2
[0.5.1]: https://github.com/bboe/overdub/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/bboe/overdub/compare/v0.4.3...v0.5.0
[0.4.3]: https://github.com/bboe/overdub/compare/v0.4.2...v0.4.3
[0.4.2]: https://github.com/bboe/overdub/compare/v0.4.1...v0.4.2
[0.4.1]: https://github.com/bboe/overdub/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/bboe/overdub/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/bboe/overdub/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/bboe/overdub/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/bboe/overdub/releases/tag/v0.1.0

[#2]: https://github.com/bboe/overdub/pull/2
[#4]: https://github.com/bboe/overdub/pull/4
[#5]: https://github.com/bboe/overdub/pull/5
[#6]: https://github.com/bboe/overdub/pull/6
[#7]: https://github.com/bboe/overdub/pull/7
[#9]: https://github.com/bboe/overdub/pull/9
[#10]: https://github.com/bboe/overdub/pull/10
[#11]: https://github.com/bboe/overdub/pull/11
[#14]: https://github.com/bboe/overdub/pull/14
[#17]: https://github.com/bboe/overdub/pull/17
[#18]: https://github.com/bboe/overdub/pull/18
[#19]: https://github.com/bboe/overdub/pull/19
[#20]: https://github.com/bboe/overdub/pull/20
[#21]: https://github.com/bboe/overdub/pull/21
[#22]: https://github.com/bboe/overdub/pull/22
[#23]: https://github.com/bboe/overdub/pull/23
[#26]: https://github.com/bboe/overdub/pull/26
[#28]: https://github.com/bboe/overdub/pull/28
[#29]: https://github.com/bboe/overdub/pull/29
[#30]: https://github.com/bboe/overdub/pull/30
[#31]: https://github.com/bboe/overdub/pull/31
[#34]: https://github.com/bboe/overdub/pull/34
[#37]: https://github.com/bboe/overdub/pull/37
[#38]: https://github.com/bboe/overdub/pull/38
[#39]: https://github.com/bboe/overdub/pull/39
[#40]: https://github.com/bboe/overdub/pull/40
[#41]: https://github.com/bboe/overdub/pull/41
[#42]: https://github.com/bboe/overdub/pull/42
[#43]: https://github.com/bboe/overdub/pull/43
[#44]: https://github.com/bboe/overdub/pull/44
[#45]: https://github.com/bboe/overdub/pull/45
[#46]: https://github.com/bboe/overdub/pull/46
[#47]: https://github.com/bboe/overdub/pull/47
[#48]: https://github.com/bboe/overdub/pull/48
[#49]: https://github.com/bboe/overdub/pull/49
[#50]: https://github.com/bboe/overdub/pull/50
[#52]: https://github.com/bboe/overdub/pull/52
[#53]: https://github.com/bboe/overdub/pull/53
[#55]: https://github.com/bboe/overdub/pull/55
[#56]: https://github.com/bboe/overdub/pull/56
[#60]: https://github.com/bboe/overdub/pull/60
[#61]: https://github.com/bboe/overdub/pull/61
[#66]: https://github.com/bboe/overdub/pull/66
[#67]: https://github.com/bboe/overdub/pull/67
[#71]: https://github.com/bboe/overdub/pull/71
[#72]: https://github.com/bboe/overdub/pull/72
[#73]: https://github.com/bboe/overdub/pull/73
[#74]: https://github.com/bboe/overdub/pull/74
[#78]: https://github.com/bboe/overdub/pull/78
[#79]: https://github.com/bboe/overdub/pull/79
[#80]: https://github.com/bboe/overdub/pull/80
[#106]: https://github.com/bboe/overdub/pull/106
[#111]: https://github.com/bboe/overdub/pull/111
[#112]: https://github.com/bboe/overdub/issues/112
[#113]: https://github.com/bboe/overdub/pull/113
[#114]: https://github.com/bboe/overdub/pull/114
[#115]: https://github.com/bboe/overdub/pull/115
[#116]: https://github.com/bboe/overdub/pull/116
[#117]: https://github.com/bboe/overdub/pull/117
[#118]: https://github.com/bboe/overdub/pull/118
[#119]: https://github.com/bboe/overdub/pull/119
[#120]: https://github.com/bboe/overdub/pull/120
[#121]: https://github.com/bboe/overdub/pull/121
[#122]: https://github.com/bboe/overdub/pull/122
[#123]: https://github.com/bboe/overdub/pull/123
[#124]: https://github.com/bboe/overdub/pull/124
[#125]: https://github.com/bboe/overdub/pull/125
[#126]: https://github.com/bboe/overdub/pull/126
[#127]: https://github.com/bboe/overdub/pull/127
[#128]: https://github.com/bboe/overdub/pull/128
[#130]: https://github.com/bboe/overdub/pull/130
[#131]: https://github.com/bboe/overdub/pull/131
[#132]: https://github.com/bboe/overdub/pull/132
[#133]: https://github.com/bboe/overdub/pull/133
[#134]: https://github.com/bboe/overdub/pull/134
[#135]: https://github.com/bboe/overdub/pull/135
[#136]: https://github.com/bboe/overdub/pull/136
[#137]: https://github.com/bboe/overdub/pull/137
[#138]: https://github.com/bboe/overdub/pull/138
[#139]: https://github.com/bboe/overdub/pull/139
[#140]: https://github.com/bboe/overdub/pull/140
[#141]: https://github.com/bboe/overdub/pull/141
[#142]: https://github.com/bboe/overdub/pull/142
[#145]: https://github.com/bboe/overdub/pull/145
[#146]: https://github.com/bboe/overdub/pull/146
[#147]: https://github.com/bboe/overdub/pull/147
[#148]: https://github.com/bboe/overdub/pull/148
[#149]: https://github.com/bboe/overdub/pull/149
[#150]: https://github.com/bboe/overdub/pull/150
[#151]: https://github.com/bboe/overdub/pull/151
[#152]: https://github.com/bboe/overdub/pull/152
[#155]: https://github.com/bboe/overdub/pull/155
[#156]: https://github.com/bboe/overdub/pull/156
[#157]: https://github.com/bboe/overdub/pull/157
[#159]: https://github.com/bboe/overdub/pull/159
[#162]: https://github.com/bboe/overdub/pull/162
[#163]: https://github.com/bboe/overdub/issues/163
[#164]: https://github.com/bboe/overdub/pull/164
[#171]: https://github.com/bboe/overdub/issues/171
[#172]: https://github.com/bboe/overdub/issues/172
[#173]: https://github.com/bboe/overdub/pull/173
[#175]: https://github.com/bboe/overdub/pull/175
