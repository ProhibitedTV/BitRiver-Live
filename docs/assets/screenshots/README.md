# Refresh product screenshots

The images in this directory are real product captures, not generated mockups.
Keep the existing images until the new set is reviewed. Never use a production
host, real account, real broadcast or saved browser profile for a public capture.

## Prepare a disposable demo

1. Start the canonical source stack using the [quickstart](../../quickstart.md).
   Use a clean checkout and an isolated demo database, media volumes and
   generated demo credentials. Never reset or overwrite an existing deployment.
2. Create a fictional demo creator and channel using the real UI. Choose a
   distinctive title such as `BitRiver Demo Broadcast`. Use owned or synthetic
   media, no personal information or real donation addresses.
3. Start a test broadcast using OBS as described in the [README](../../../README.md).
   Confirm that the demo is visible on both the home page and Browse, and that
   real playback works. Keep the stream running throughout the capture.
4. Use Node/npm versions declared in [the viewer package](../../../web/viewer/package.json).

From the repository root, with the demo stack serving port 8080:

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
theme and fonts before capture. It records
four PNG files (1600×1000 desktop and 390×844 mobile, home and Browse) and a
manifest with the checkout commit and image SHA-256 hashes in a new temporary
directory. The commit identifies the checkout, not a verified server build:
the operator must ensure the stack was built from it.

## Review and publish

- Inspect every PNG at full resolution for loading skeletons, error states,
  clipping, broken images, personal details, secrets, and real account data.
- Verify the matching source revision, capture timestamp and manifest hashes.
  The helper does not perform secret scanning or certify media playback.
- Manually capture the channel/player with real decoded video, creator setup
  with stream key masked, and control centre with only synthetic status data.
  Inspect these separately; do not include credential dialogs, logs, real
  network addresses, browser toolbars or account identifiers.
- Replace the two existing PNGs only after review; optionally add the reviewed
  mobile and additional captures with descriptive alt text. Include the
  sanitized provenance record in the PR and distinguish real Compose evidence
  from any fixture-based browser tests.
- Run `python3 scripts/check_doc_links.py` and `./scripts/verify.sh` from the
  repository root before merging.

Screenshots show the interface at one moment; they do not replace the release
or production acceptance gates. Do not publish raw browser traces or session data.
