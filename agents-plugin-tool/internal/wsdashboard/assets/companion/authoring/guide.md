# Companion VRM pack authoring guide

A companion pack is the 3D VRM avatar and character data for the dashboard's
desktop companion: a `pack.json` manifest plus the `.vrm` model (and optional
`.vrma` animations or `.png`/`.webp` thumbnail) it references. This guide shows
how to make a pack, how to list packs in a marketplace, how to host them, and
how to check them before anyone installs them.

Pack models and clips are data. An optional declared `stateMachine` script
runs in the dashboard browser sandbox; the installer never executes pack files.

Two JSON Schemas describe the two files you write. They are served next to
this guide and work with any offline JSON Schema tool (draft 2020-12):

- `pack.schema.json` describes `pack.json` (`ws-companion-vrm/v1`).
- `marketplace.schema.json` describes `marketplace.json`
  (`ws-companion-marketplace/v1`).

The schemas cover the structure. The dashboard applies more checks (files that
must exist, sizes, GLB/VRM and image headers), so also run the import preview
described in [Validate before you publish](#validate-before-you-publish).

## Pack layout

One pack has a root directory named for its pack ID, with optional clip
subdirectories.

```text
sample-a/
  pack.json
  avatar.vrm
  thumb.png
  wave.vrma
```

- `pack.json` references the root-level `.vrm` model, optional `.png` or
  `.webp` thumbnail, `.vrma` animations, and optional `stateMachine` `.js`
  script. Root-level file names use letters, digits, `.`, `_` and `-`,
  starting with a letter or digit, at most 128 characters before the extension,
  with no `..`.
- Clip files occupy exactly one directory level: `clips-v2/<key>.clip2.json`
  or legacy `clips/<key>.clip.json` / `clips/<key>.vrma`. Keys start with a
  lowercase letter and contain at most 32 lowercase letters, digits or
  underscores. Include declared clips and their transitive blend dependencies;
  unreferenced backups and drafts fail archive validation.
- The pack ID is 1 to 64 characters: lowercase letters, digits, `-` and `_`,
  starting with a letter or digit. `default` and `auto` are reserved.

## A minimal pack

Four fields are required: `schema`, `id`, `name`, and `model`. The `id` must
equal the directory name (and the pack's `id` in the marketplace). The model
must be a valid GLB v2 `.vrm` file declaring VRM 0.x (`VRM`) or VRM 1.0
(`VRMC_vrm`) extensions.

```json example:pack-minimal
{
  "schema": "ws-companion-vrm/v1",
  "id": "sample-a",
  "name": "Sample A",
  "model": "avatar.vrm"
}
```

A fuller pack adds optional metadata, expression overrides, animations, and
character voice. Every optional key below can be left out.

```json example:pack-full
{
  "schema": "ws-companion-vrm/v1",
  "id": "sample-a",
  "name": "Sample A",
  "model": "avatar.vrm",
  "thumbnail": "thumb.png",
  "vroidSourceUrl": "https://example.invalid/models/sample-a",
  "autoMatch": { "harnesses": ["example-harness"], "models": ["example-model"] },
  "persona": {
    "name": "Sample",
    "voice": "Calm and brief.",
    "quipLanguage": "en",
    "voice_by_lang": { "ko": "Short and friendly." }
  },
  "expressionMap": {
    "happy": { "preset": "happy", "weight": 0.85 },
    "smirk": { "custom": "Smirk", "weight": 0.7 }
  },
  "animations": {
    "wave": "wave.vrma"
  }
}
```

What the optional parts do:

- `thumbnail` names a `.png` or `.webp` preview image inside the pack
  directory.
- `vroidSourceUrl` is an optional `https:` link to the original character
  model page.
- `autoMatch` lists up to 32 `harnesses` and 32 `models` tags (1 to 128
  printable ASCII characters each) that make the automatic pack choice prefer
  this pack.
- `persona` gives the character a voice. It is read as quoted text, never as
  instructions. A malformed or too long persona is dropped; the pack still
  loads. An optional `voice_by_lang` map adds a per-language voice overlay,
  keyed by a language tag such as `ko` or `pt-BR`; the overlay that matches the
  reply language is added after `voice`. A malformed entry is dropped alone.
- `expressionMap` maps up to 16 expression IDs (`^[a-z][a-z0-9_]{0,31}$`) to
  either a VRM `preset` or a `custom` blendshape name (up to 64 characters),
  with an optional `weight` from `0` to `1`.
- `animations` maps up to 16 animation IDs (`^[a-z][a-z0-9_]{0,31}$`) to
  `.vrma` files (GLB v2 carrying `VRMC_vrm_animation`) in the pack directory.

**Unknown fields are ignored and kept.** A field a reader does not know does
not fail the pack, so newer packs still load in older dashboards.

## The marketplace manifest

A pack is installed from a **source**: a collection that holds a
`marketplace.json` listing its packs. The manifest is `marketplace.json` at the
root of the source. If a host wraps the files in one top-level folder, as
generated repository archives do, the manifest is read from that folder.

A self-contained marketplace keeps every pack in the same source. Each entry's
`path` names the pack directory:

```json example:marketplace
{
  "schema": "ws-companion-marketplace/v1",
  "name": "Example Packs",
  "owner": { "name": "Example Author", "url": "https://example.invalid/" },
  "packs": [
    {
      "id": "sample-a",
      "name": "Sample A",
      "version": "1.0.0",
      "author": "Example Author",
      "license": "CC-BY-4.0",
      "description": "A small example VRM pack.",
      "format": "vrm",
      "path": "packs/sample-a"
    }
  ]
}
```

The source then holds this tree. Files outside the listed pack directories
(a README, a license, source art) are ignored and never stored.

```text
marketplace.json
packs/
  sample-a/
    pack.json
    avatar.vrm
```

An external entry points at a separate pack zip instead of a directory. It
needs both `url` and `sha256`, the SHA-256 of that zip as 64 lowercase hex
characters (for example the output of `sha256sum sample-b.zip`):

```json example:marketplace-external-entry
{
  "id": "sample-b",
  "name": "Sample B",
  "version": "2.1.0",
  "license": "CC0-1.0",
  "format": "vrm",
  "url": "https://example.invalid/packs/sample-b.zip",
  "sha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
}
```

The pack zip holds `pack.json` and its assets at its root, or inside its one
top-level folder. The download is checked against `sha256` before it is
opened, so replace the hash whenever you republish the zip. One marketplace
can mix `path` and `url` entries.

Rules for entries:

- `id`, `name` and `version` are required. `author`, `license`, `description`,
  `format` (`"vrm"`), and `vroidSourceUrl` are optional.
- Exactly one of `path` or `url` is set. `sha256` goes with `url` only.
- `path` is a clean relative directory: no leading `/`, drive letter,
  backslash or `..` segment.
- `url` is an absolute `https:` URL without a user name or password.
- The entry `id` equals the `id` in that pack's `pack.json`. An `id` is listed
  once.
- Text fields hold no control characters.
- An entry that fails does not hide the other entries; the dashboard reports
  the error next to that entry.

## Hosting

### A git repository

Put `marketplace.json` at the root of the repository (or in the folder the
host wraps it in) and give users the repository's https address:

```text
https://example.invalid/author/example-packs
https://example.invalid/author/example-packs#v1.0.0
```

The optional `#ref` after the address is a branch, a tag, or a full 40-hex
commit. Without it the default branch (`HEAD`) is used. The dashboard resolves
the ref to a commit and downloads a zip archive of that commit. It never runs
git.

The host must serve commit archives at one of these addresses, tried in this
order:

```text
<repo>/archive/<sha>.zip
<repo>/-/archive/<sha>/<name>-<sha>.zip
```

`<repo>` is the repository address, `<sha>` the commit, and `<name>` the last
segment of the repository path without a trailing `.git`. If your host serves
neither, publish a zip instead.

### An https zip

Build a zip with `marketplace.json` at its root (or in one top-level folder)
and the pack directories beside it, upload it anywhere that serves the file
directly over https, and give users the zip's address. The address must end in
`.zip`. A page that merely links to the file is not enough: if the address does
not return a zip, the dashboard says so and suggests importing the file
instead.

### A local zip

A user can also import a zip file from disk in the dashboard. It uses the same
layout and rules as an https zip, so one zip can carry a whole marketplace and
its packs (for example a bundle shared from a personal drive). Use this when a
share link opens a web page instead of downloading the file. A local import
has no address to check again, so the user imports the new zip to update.

A zip of a marketplace must always include `marketplace.json`, even when it
holds only one pack. Users can also upload a standalone `.vrm` file directly
in Companion settings without packaging a zip.

## Supported archive files

A pack archive contains `pack.json`, its referenced root assets and
`stateMachine` script, plus declared clips and their transitive blend
dependencies. The following make that pack fail before it is stored:

- a file outside that reference set (a stray README, `.svg`, HTML, script,
  unused clip, or backup);
- a symbolic link or any other non-regular entry;
- a file inside any directory except the single-level clip paths above;
- a `.vrm`, `.vrma`, `.png`, or `.webp` file whose header does not match its
  extension.

Source files, drafts and licenses belong outside the pack directories.

## Names

- Names that differ only in letter case, such as `Avatar.vrm` and `avatar.vrm`,
  are refused, because some file systems treat them as one file.
- Reserved device names are refused for a pack ID and for a file name, with
  or without an extension, in any case, because some file systems cannot
  create them: `con`, `prn`, `aux`, `nul`, `com1` to `com9`, `lpt1` to
  `lpt9`.
- Archive entry names must be UTF-8 relative paths with no backslash, `..`
  segment, drive letter or duplicate. Only stored or deflated, unencrypted
  entries are accepted.

## Limits

Limits are counted on the bytes actually unpacked, not on the sizes an archive
declares.

| Limit | Value |
|---|---|
| `marketplace.json` size | 256 KiB |
| Packs listed in one marketplace | 32 |
| Installed local packs | 32 |
| Entries in one zip | 4096 |
| Files in one pack directory | 3072 |
| Compression ratio of one entry | 100:1 |
| Unpacked bytes in one install | 64 MiB |
| `pack.json` size | 512 KiB |
| One VRM model file | 32 MiB |
| One VRMA animation file | 4 MiB |
| One thumbnail raster file | 2 MiB |
| One pack directory, total | 40 MiB |
| All installed local packs, total | 128 MiB |
| Thumbnail width or height | 4096 px |
| Tags per `autoMatch` field | 32 |
| `autoMatch` tag length | 128 characters |
| `expressionMap` entries | 16 |
| `animations` entries | 16 |
| Pack ID length | 64 characters |
| Asset file name length | 128 characters before the extension |
| URL length | 2048 characters |
| Archive path length | 512 characters |
| Marketplace and pack name | 64 characters |
| Pack version | 32 characters |
| Author and license | 64 characters |
| Pack description | 280 characters |
| Persona name | 40 characters |
| Persona voice | 2000 characters |
| Persona `voice_by_lang` entries | 32 |
| Persona `voice_by_lang` overlay | 2000 characters |
| Source zip download | 64 MiB |
| External pack zip download | 40 MiB |
| Download time | 60 s |
| Redirects followed (https only) | 5 |

## How updates are detected

An installed pack is compared by its **content**: a hash of `pack.json` and the
assets it uses. A pack shows an update when the source now holds different
content for it. An external `url` pack shows an update when its entry `sha256`
changes. The `version` string is shown to the user and nothing more: change
the content and the update is found even with the same version, keep the
content and a new version number alone raises no update. An unrelated commit
in a repository with many packs does not make every pack show an update.

Checking and updating run only when the user asks. Nothing is fetched in the
background.

Installing a pack writes it, with an install record (`.ws-install.json`) that
remembers where it came from, into the user's companion pack folder. Only
directories that have an install record are ever replaced or uninstalled by a
source. A pack the user made by hand, a directory without that record, is
never replaced and never removed: an install that uses its ID is refused, and
the user has to delete the directory first.

## Validate before you publish

- **Import preview.** In the dashboard's companion settings, import your zip
  as a local file. The preview runs the same checks as an install without
  writing anything and lists each pack with its errors. It calls the endpoint
  `POST /api/companion/packs/validate` with the zip as the request body, which
  only the local dashboard session may use. For a git source, build the same
  zip from your checkout and preview that.
- **External packs are not downloaded in the preview.** An entry with `url`
  is listed with its status, and its zip is fetched and checked only when the
  user installs it. Check an external pack zip yourself by putting the same
  pack in a `path` entry of a local test marketplace and previewing that.
- **Schemas.** Run `pack.schema.json` against each `pack.json` and
  `marketplace.schema.json` against `marketplace.json` with any offline schema
  tool. This catches structure and typing errors early. It does not open the
  model or image headers or check file names against the folder.

## Trust

A source's packs are third-party content. The dashboard does not review them,
and only the user decides which sources to trust. Add a source only when you
trust its author. Pack text, such as names, descriptions and personas, is
treated as untrusted data and shown as plain text.
