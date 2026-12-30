# CLAUDE.md

A single Go binary that takes over the action button on an Echo on Fire OS 6,
unlocked by firebreak -- the Echo Dot (2nd Generation), biscuit; the Echo (2nd
Generation), radar; the Echo Dot (3rd Generation), donut; the Echo Input,
cupcake -- and presents it to Home Assistant as an ESPHome device. It runs on
the Echo itself, as root, alongside stock Alexa. The Echo Studio (1st
Generation), octave, has no unlock: it runs overdub on a temporary root, which
a reboot ends. Never reboot one.

`README.md` has the basics, the install steps and the videos; `docs/usage.md`
says how to use it. This file and the rest of `docs/` say why, and most of it
was measured on hardware rather than reasoned out.

## Commands

```sh
./build.sh                  # the only supported build; needs an NDK
# build, push, install; then remove it again and give the button back
uv run --no-project --python 3.12 installer/overdub_installer/__main__.py <name>
uv run --no-project --python 3.12 installer/overdub_installer/__main__.py --uninstall
gofmt -l .                  # expected to be silent
GOOS=linux GOARCH=arm GOARM=7 go vet ./...    # the target, not the runner

# the suite, as 32-bit ARM: under qemu-user-static, or under Docker
GOOS=linux GOARCH=arm GOARM=7 go test -exec qemu-arm-static ./...
docker run --rm --platform linux/arm/v7 -v "$PWD":/src \
  -v "$HOME/go/pkg/mod":/go/pkg/mod -w /src golang:1.26 go test -count=2 ./...

# -race has no 32-bit ARM build, so it runs as 64-bit Linux
docker run --rm --platform linux/amd64 -v "$PWD":/src \
  -v "$HOME/go/pkg/mod":/go/pkg/mod -w /src golang:1.26 \
  go test -race ./internal/alexa/ ./internal/audio/ ./internal/avs/ \
  ./internal/clip/ ./internal/device/ ./internal/esphome/ ./internal/flacread/ \
  ./internal/mdns/ ./internal/opus/ ./internal/sendspin/ \
  ./internal/untrustedlog/ ./internal/update/

git ls-files -z '*.sh' | xargs -0 shellcheck -S style   # as CI runs it
pre-commit run --all-files    # CodeSorter and ruff, as CI runs them
deploy/check-identifiers.sh   # Amazon identifiers still look like ones
D8_JAR=~/d8.jar deploy/check-jars.sh   # the committed jars match their source

# against the reference server; needs uv, and CI runs it in a job of its own
SENDSPIN_INTEROP=1 go test -count=1 -run Interop ./internal/sendspin/
```

- Tests cover what is hand-rolled and checkable in isolation: the wire formats,
  the event layout, the parsers, and the shape of the chime.
- They run as 32-bit ARM, because the tree compiles for nothing else.
- Anything touching the hardware or Amazon's stack is verified on the device.

## Layout

- `main.go` and `serve.go` hold the flag, the constants and the wiring.
- Each package under `internal/` opens with a doc block saying what it owns:
  `go doc ./internal/<name>` is the map.

## Comments

- The code carries no explanatory comments. The why goes in `docs/`, on the
  page that already covers the area; how to use it goes in `docs/usage.md`.
  `README.md` keeps only basic information, install instructions and video
  links.
- Do not add prose comments back, even when a change makes one tempting.
- Four things stay, because the code cannot recover them:
  - one doc block per package: `// Package button ...`,
    `// Command overdub ...`
  - Go and cgo directives: `//go:build`, and the `#cgo` and `#include`
    preambles in `chime_android.go` and `decode_android.go`. They are compiler
    input, and deleting one is silent.
  - a label on a bare number: a protobuf field name
    (`msg.str(13, s.name) // friendly_name`), an ioctl derivation
    (`// _IOW('E', 0x90, int)`), the `uinput_user_dev` layout, a byte in a
    test fixture (`// code = 138`)
  - each shell script's opening usage paragraph
- Everything else goes: rationale, measurements, and notes saying a line is
  deliberate.

## The rest

`docs/` carries the measurements and the traps, mostly silent failures. The two
pages imported below apply to everything. Read the page for a subsystem
**before** you touch it:

- `docs/button.md`: what a key press does -- the grab, the clone, the modes,
  the gestures
- `docs/api.md`: the volume keys and the grab the mute holds them with; any
  entity; the polls, the deadlines, the key
- `docs/mdns.md`: the mDNS responder, or what a service advertises
- `docs/device.md`: network adb, restarting the Dot, the microphone mute, a
  persisted setting
- `docs/audio.md`: making a sound, or playing one
- `docs/deployment.md`: the installer, the uninstall, the boot script
- unlocking: firebreak's
  [docs/rooting.md](https://github.com/bboe/firebreak/blob/main/docs/rooting.md).
  `deploy/dot_firmware.py` only translates its arguments and runs firebreak.
- `docs/command.md`: the Alexa command path, the credential, the headers
- `docs/hardware.md`: anything run against the real device
- `docs/sendspin.md`: the Sendspin client, its WebSocket, its handshake
- `docs/usage.md`: what a user runs and sees -- the installer's output, the
  entities, uninstalling, troubleshooting
- `docs/voice.md`: Alexa's session, the audio she uploads, the voice
  satellite, `intercept`, what routing it through this daemon changes, and
  what has to be undone

@docs/constraints.md
@docs/pitfalls.md
