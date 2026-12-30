# overdub-installer

Installs [overdub](https://github.com/bboe/overdub) on an unlocked Echo Dot (2nd
Generation), Echo (2nd Generation), Echo Dot (3rd Generation) or Echo Input,
over adb. It also installs on an Echo Studio (1st Generation) that has a
temporary root. Each version carries the overdub release of the same number, binary included.

```sh
uvx overdub-installer@latest kitchen
```

`kitchen` is the name Home Assistant will know the Echo by. The Echo must be
unlocked with [firebreak](https://github.com/bboe/firebreak) first, and `adb`
must be on your `PATH`. To remove overdub again and give the button back to
Alexa:

```sh
uvx overdub-installer@latest --uninstall
```

overdub's README has the rest.
