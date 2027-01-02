# Refresh product screenshots

The images in this directory are real product captures, not generated mockups.
Keep the existing images until the new set is reviewed. Never use a production
host, real account, real broadcast or saved browser profile for a public capture.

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
- Capture the control centre separately in a fresh local browser using only
  synthetic data. Exclude credential dialogs, logs, network addresses,
  browser toolbars and private account identifiers.
- Replace the PNGs only after review. Use descriptive alt text. Include the
  sanitized provenance record in the PR and distinguish real Compose evidence
  from any fixture-based browser tests.
- Run `python3 scripts/check_doc_links.py` and `./scripts/verify.sh` from the
  repository root before merging.

Screenshots show the interface at one moment; they do not replace the release
or production acceptance gates. Do not publish raw browser traces or session data.
