# Contributing

## Changing the code

- A change to what overdub or its installer does adds an entry under
  `Unreleased` in `CHANGELOG.md`, in the same commit. Put it under `Added`,
  `Changed`, `Removed` or `Fixed`. A change to docs, tests or CI alone adds no
  entry.
- A release renames `Unreleased` to its version and date. The date is in UTC.
  At the bottom of the file, the release adds its compare link and starts the
  `Unreleased` link at the new tag.
- A release with an `Added` or `Removed` entry raises the minor version. Any
  other release raises the patch version. Before 1.0.0, either can break
  something, as Semantic Versioning allows.
- An entry does not change after it ships. The one exception is a credit added
  later.
- Put no Echo serial numbers or IP addresses in commits, issues or docs. Write
  `SERIAL` for a serial number.
- `main` takes only signed commits, and the maintainer merges by
  fast-forward. The maintainer may rebase and sign your commits before the
  merge.

## Credit

A change can come from someone else. They wrote it, or they reported,
requested or tested what it fixes or adds. The change names them at the end of
its CHANGELOG entry, with a link to their GitHub account when it is known. Use
the name they give, else the name on their GitHub profile, else their login. A
word in all capitals keeps only its first capital. Any other mix of cases stays
as written. The same change adds them to [CONTRIBUTORS.md](CONTRIBUTORS.md), or
adds the new work to their line there. Ask someone known only outside GitHub,
as on Discord, which name to use.
