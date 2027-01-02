# Refresh product screenshots

The images in this directory are real product captures, not generated mockups.
Keep the existing images until the new set is reviewed. Never use a production
host, real account, real broadcast or saved browser profile for a public capture.

## What the screenshots show

The [watch page](channel-watch.png) and [expanded stats](watch-stats.png)
show a synthetic, silent 720p mountain animation sent by FFmpeg through
RTMP ingest and played from the local OME LL-HLS playlist. The viewer was
signed out. Riverlight Studio, Nova Sketch and their chat messages were
created for this demo. The [control centre](control-centre.png) shows a
separate first sign-in with an empty database.

The source build used Docker Desktop on Windows and the application code
from `a0bcdcb1`. The capture helper at `12e84881` uses the same origin for
the viewer and media. The only differences between those revisions are
the helper and these instructions. Chromium 161.0.8219.4 captured the six
public views on 2 January 2027 at 01:25 UTC. Over three seconds of media
time it recorded 43 advancing frames on desktop and 45 on mobile, both
at 1280 × 720. See [browser results](../../viewer-compatibility.md#local-playback-evidence)
for the scope of these checks.

The expanded stats and the clean control centre were captured separately
at 01:27 and 01:32 UTC, respectively, in the same desktop browser.

<details>
<summary>Reviewed images and SHA-256 hashes</summary>

| Image | SHA-256 |
| --- | --- |
| [channel-watch-mobile.png](channel-watch-mobile.png) | `f05b79bb9f22dca7b2c4b3ca2aa976b30daf707fa7452a311406d3583c56865e` |
| [channel-watch.png](channel-watch.png) | `5a3fae620fdc980c1f92948a88f960f8b557404faf7e2b68ee52a9fd8d8a7a10` |
| [control-centre.png](control-centre.png) | `cac674877d2a1f162cd857513d92339efb6860510a32a1ac3673af345a986fec` |
| [live-directory-mobile.png](live-directory-mobile.png) | `47040669e658755d4ab6d1d6e69e1beb303d2be8aa2594a1f584064ae0fd38e4` |
| [live-directory.png](live-directory.png) | `6568b87e0b5193eff2bc9e4b1e5fab1a2786af3629e2e4477c350ca2020cbd1e` |
| [viewer-home.png](viewer-home.png) | `949e8f6ed44193f328f76d099bd312fe7850eabb834267f5f9a355b366e117d5` |
| [viewer-mobile.png](viewer-mobile.png) | `f5ac36748f54cfe3343738f93909d5611189f8affcc4526e016a479b82ae2f4e` |
| [watch-stats.png](watch-stats.png) | `f2c8c011c39d6fdff4717e50f04d28b34390f06d7b9be1e99c8260896bee83b5` |

</details>

## Prepare a disposable demo

1. Start the canonical source stack using the [quickstart](../../quickstart.md).
   Use a clean checkout and an isolated demo database, media volumes and
   generated demo credentials. Never reset or overwrite an existing deployment.
2. Create a fictional demo creator and channel using the UI or the signup and
   channel APIs exercised by the [golden path](../../../scripts/production_golden_path.py). Choose a
   distinctive title such as `BitRiver Demo Broadcast`. Use owned or synthetic
   media, no personal information or real donation addresses.
3. Publish a test broadcast with [OBS](../../../README.md#first-broadcast) or a
   looping FFmpeg source. Use the local HLS playback path.
   Confirm that the demo is visible on both the home page and Browse, and that
   real playback works. Keep the stream running throughout the capture.
4. Use Node/npm versions declared in [the viewer package](../../../web/viewer/package.json).

From the repository root, with the demo viewer and `/live/` both served
from `http://localhost:8080`, run the following commands. Using a different
loopback name for media can cause a cross-origin rejection.

```bash
cd web/viewer
npm ci
npx playwright install chromium
node test/capture-product.mjs --demo-only "BitRiver Demo Broadcast"
```

On Linux, Playwright may also require its browser system dependencies.
The command opens the local Compose viewer, not the mock API test server.
Use a clean checkout. The only exception is an unstaged change to the
generated OME configuration from startup. The manifest records this as a
boolean. Never stage that file. The helper waits for the demo title before
saving images. For the disposable quickstart smoke stack only, append
`--smoke` to select loopback port 18080 while the test channel is live.

The helper requests light mode and reduced motion and waits for the viewer
theme and fonts before capture. It opens the matching Browse card, plays
the channel muted and requires at least three seconds of advancing video
frames at each size. It rejects horizontal overflow. It records six PNGs
(1600×1000 desktop and 390×844 mobile, Home, Browse and Watch) and a
manifest with the checkout commit and image SHA-256 hashes in a new temporary
directory. The commit identifies the checkout, not a verified server build:
the operator must ensure the stack was built from it.

## Review and publish

- Inspect every PNG at full resolution for loading skeletons, error states,
  clipping, broken images, personal details, secrets, and real account data.
- Verify the matching source revision, capture timestamp and manifest hashes.
  Compare the frame counts and video dimensions in the manifest. The helper
  does not perform secret scanning or qualify every browser.
- At 1600 × 1000, open **Playback stats** on the playing channel and
  capture `watch-stats.png` after the readings appear.
- For `control-centre.png`, use a fresh browser and a separate empty
  deployment. Complete admin sign-in and MFA, then capture **Overview**
  once service checks settle. Exclude credential dialogs, logs, network
  addresses, browser toolbars and private account identifiers.
- Replace the PNGs only after review. Use descriptive alt text. Include the
  sanitized provenance record in the PR and distinguish real Compose evidence
  from any fixture-based browser tests.
- Run `python3 scripts/check_doc_links.py` and `./scripts/verify.sh` from the
  repository root before merging.

Screenshots show the interface at one moment; they do not replace the release
or production acceptance gates. Do not publish raw browser traces or session data.
