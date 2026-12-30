# overdub

overdub runs on an unlocked Echo alongside stock Alexa, and presents the Echo
to Home Assistant as an **ESPHome device**. Home Assistant adopts it with its
own ESPHome integration: no custom component, no MQTT, and no Home Assistant
credential on the Echo.

- The action and mute buttons report presses and holds as events.
- After "Alexa", Home Assistant's Assist can answer instead of Amazon, through
  Alexa's own listening.
- The Echo joins Music Assistant as a Sendspin player, through its own speaker
  or a paired Bluetooth speaker.
- A Bluetooth speaker pairs from Home Assistant, without Amazon's app.
- A media player, sensors, and an update entity that installs signed releases.

## Install

You need [adb](https://developer.android.com/tools/releases/platform-tools)
and [uv](https://docs.astral.sh/uv/getting-started/installation/) on macOS,
Linux or Windows. With the Echo on USB:

```sh
uvx firebreak@latest unlock              # once: unlocked Fire OS 6 8349
uvx overdub-installer@latest kitchen     # overdub, named kitchen
```

Read [Before you install](#before-you-install) first.

- [firebreak](https://github.com/bboe/firebreak) unlocks the Echo. It leaves
  the Echo in setup mode, with an orange ring and no Wi-Fi: set it up in the
  Alexa app. firebreak has already blocked the update hosts.
- The name must be unique, in lowercase letters, digits, `-` or `_`. Home
  Assistant puts it in front of every entity id.
- The installer prints one line a step, the encryption key for Home
  Assistant, and the pairing token for Music Assistant.
- A first install reboots the Echo once, because init reads overdub's service
  only at boot. An Echo Studio is not rebooted.
- An Echo on Fire OS 5.5.5.4 moves to Fire OS 6 over USB. The installer runs
  firebreak, keeps the Echo's setup and keys, and reboots it.
- Over the network, run `adb connect <address>:5555` first. With more than one
  device, set `ANDROID_SERIAL` to the one to install on.

To remove overdub:

```sh
uvx overdub-installer@latest --uninstall
```

`@latest` is the newest release. `overdub-installer` is on PyPI from v0.4.1
on: `@0.4.1` installs v0.4.1, and `@0.4.2rc1` installs v0.4.2-rc1.
[docs/usage.md](docs/usage.md) shows the installer's output, how to verify a
release, and how to build and install from source.

### Supported Echos

These run Fire OS 6 8349 with firebreak's root adb:

- Echo Dot (2nd Generation), codename biscuit, model **RS03QR** on its
  underside. Everything here was measured on it first.
- Echo (2nd Generation), codename radar.
- Echo Dot (3rd Generation), codename donut.
- Echo Input, codename cupcake. The voice modes reach Alexa through her server
  setting rather than LIPC.

The Echo Studio (1st Generation), codename octave, has no unlock. It runs
overdub on a temporary root adb, which firebreak does not provide, and **a
reboot or a power cut ends both**. It has no voice modes, no restart button
and no `set_adb_keys` action.
[docs/usage.md](docs/usage.md#an-echo-with-a-temporary-root) has the rest.

Releases before v0.4.0 ran on Fire OS 5 with Magisk.

## Home Assistant

- The Echo announces itself over mDNS, under **Settings -> Devices &
  Services**. Adding it asks only for the encryption key.
- If it does not appear, add **ESPHome** by hand with the Echo's address and
  port `6053`. `adb shell ip -4 addr show wlan0` gives the address. Discovery
  does not cross subnets.
- Home Assistant dials in to the Echo on tcp/6053. The daemon opens that port
  in the Echo's firewall, so only the network between them can block it.
- Give the Echo a DHCP reservation. Home Assistant finds a moved device again
  only while discovery reaches it.

> **The key is the whole of the access control.** ESPHome has no peer
> allowlist. A host without the key can hold 1 of 8 connection slots for 10
> seconds at a time, and 8 such hosts keep Home Assistant out. The firewall
> rule matches the interface, not a source address, so a VPN client on another
> subnet is inside it. [SECURITY.md](SECURITY.md) has the details.

[docs/usage.md](docs/usage.md) lists every entity, and covers the button modes,
voice, playing audio, Alexa commands, network adb and troubleshooting.

## Before you install

- It runs on an Echo you own and have unlocked. Nobody supports it, and a Fire
  OS update can break it.
- **Alexa commands put the Amazon account at risk.** They call an undocumented
  Alexa app endpoint with the Echo's credential, which carries the whole
  account. Every registered Echo offers them. Read
  [Alexa commands](docs/usage.md#alexa-commands) before you use one.
- overdub takes the action button from Alexa. While it holds the button, the
  button does not stop timers or alarms, talk, or start setup mode. The
  `Action button mode` select gives it back.
- Alexa keeps the mute key by default. While the Echo is muted, overdub holds
  the volume keys; see [Muting](docs/usage.md#muting-holds-the-volume-keys).
- **The Sendspin pairing token is a password.** Any server that holds it can
  pair with the Echo. Until a server pairs, the Echo connects and plays
  nothing.
- With a Bluetooth speaker, Sendspin needs a strong Wi-Fi link: Wi-Fi and
  Bluetooth share one radio.

## Other projects

The community around unlocking Amazon devices and building custom projects on
them has grown tremendously. HuskerMinion put together a fantastic
[comparison page](https://huskerminion.github.io/techo5/comparison/) of some
of the more popular projects in this space. I happen to be partial to
[EchoMuse](https://github.com/wilbowes/EchoMuse), as I spend a decent amount
of time in its Discord.

Regardless, all these projects have one thing in common: they completely
replace Alexa. overdub keeps her, and adds to her.

## Videos

Both directions, filmed from start to finish. They show the scripts that
firebreak and `overdub-installer` replaced:

<a href="https://youtu.be/yB-SI6i5EZc"><img src="https://img.youtube.com/vi/yB-SI6i5EZc/maxresdefault.jpg" alt="Video: rooting a stock Echo Dot to Fire OS 5" width="49%"></a>
<a href="https://youtu.be/hwVIYQENaBY"><img src="https://img.youtube.com/vi/hwVIYQENaBY/maxresdefault.jpg" alt="Video: returning an unlocked Echo Dot to stock Fire OS 6" width="49%"></a>

## Documentation

`docs/` records what was measured on the hardware and what each decision
defends against.

- [Using overdub](docs/usage.md): installing, the entities, uninstalling,
  troubleshooting
- [Hardware](docs/hardware.md): the input nodes, and testing against a live
  Echo
- [Hard constraints](docs/constraints.md): what cannot change, and why
- [The button](docs/button.md): the grab, the clone, the modes, the gestures
- [The Home Assistant API](docs/api.md): the entities, the polls, the
  encryption
- [Finding the Echo](docs/mdns.md): the mDNS responder and its adverts
- [Network adb, and the microphone](docs/device.md): what Home Assistant can
  switch on the Echo itself
- [Audio](docs/audio.md): making a sound, and the chime
- [Alexa commands](docs/command.md): the credential, the text command
- [Voice](docs/voice.md): Alexa's session, intercept, the voice satellite
- [Music Assistant](docs/sendspin.md): the Sendspin client, its handshake, its
  clock
- [Things that fail silently](docs/pitfalls.md): failures that report success
- [Deployment](docs/deployment.md): the installer, releases, the boot script
- [Unlocking](https://github.com/bboe/firebreak/blob/main/docs/rooting.md):
  firebreak's record of each step, in its own repository

## License

- BSD 2-Clause; [LICENSE.txt](LICENSE.txt) carries the terms.
- The chime is original to this repository and covered by the same license.
  `internal/audio/chime.go` renders it at startup from 2 sine tones, 880 Hz
  then 1320 Hz.
- This repository contains no Amazon code. The Amazon names it carries identify
  things already on the device, so this software can interoperate with them.
- overdub is not affiliated with, endorsed by, or supported by Amazon.
