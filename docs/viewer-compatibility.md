# Viewer browser and playback compatibility

This document defines the browser/device support boundary for the BitRiver Live v1.2.3 single-host release line. It is intentionally narrower than “works in every modern browser.” A browser class is supported only when the release-critical Playwright matrix and the documented media qualification agree.

## Release-blocking browser matrix

The viewer CI runs the complete existing regression suite on desktop Chromium and a focused release-critical suite on every browser/device class below. Playwright retries are disabled; a browser-specific failure must be fixed or explicitly removed from the support boundary rather than retried into green.

| Browser/device class | CI project | Qualification level | Notes |
| --- | --- | --- | --- |
| Chromium desktop | `chromium-regression` + `chromium-compat` | Supported | Full viewer regression plus the release-critical compatibility flow. |
| Firefox desktop | `firefox-compat` | Supported viewer shell; HLS capability-gated | The bundled Linux Firefox used by Playwright may expose neither an hls.js-usable MSE codec path nor native HLS. CI requires a visible playback-unavailable fallback in that case while chat, auth, accessibility, creator setup, and recovery remain functional. Shipping Firefox playback still depends on the browser/OS media capabilities described below. |
| WebKit desktop | `webkit-compat` | Supported WebKit engine class; Windows playback capability-gated | Playwright's Windows WebKit build exposes neither MediaSource nor native HLS and must show the unavailable fallback. Other CI hosts require attachment. Playwright WebKit is a Safari-equivalent engine check, **not evidence of testing a particular shipping Safari build** on Apple hardware. |
| Android/Chrome mobile | `android-chrome-compat` | Supported emulated mobile class | Playwright Pixel 7 profile with touch/mobile behavior. This is browser/device emulation, not a physical Android-device certification. |
| iPhone/WebKit mobile | `iphone-webkit-compat` | Supported emulated mobile class; Windows playback capability-gated | Playwright iPhone 15/WebKit profile with touch/mobile behavior. The Windows WebKit media limitation also applies here; this is not physical iPhone/Safari certification. |

The release-critical suite covers:

- channel watch/player initialization;
- HLS source attachment, native-HLS fallback, or an explicit unsupported-playback state when neither capability exists;
- chat history, send, and authentication fallback;
- transient playback/API recovery;
- signed-out navigation and the in-viewer authentication surface;
- WCAG A/AA axe checks on a critical public flow;
- creator live-setup rendering and server-authored ingest/stream-key state;
- mobile touch navigation and horizontal-overflow protection.

The desktop Chromium layout suite also checks the watch page at widths
from 320 to 1280 px. It checks that navigation clears the player, the
account button stays visible and the desktop chat form fits at 720 px
height. At phone widths it checks long names and messages, opens chat
options with a draft in progress, and checks watch links and chat contrast
in both themes. These tests use fixture APIs. They do not certify playback
or the on-screen keyboard on a physical phone.

Initial attachment and API retry use the same capability assertion. Recovery
must make a fresh playback request and clear the API error; supported engines
must attach a real source, while the already capability-gated builds must show
unavailable and prove the missing native/MSE path. Brief video visibility before
the unsupported state is not recovery evidence. No retry or timeout is added.

## Playback support boundary

### HLS and LL-HLS

HLS is the broad compatibility path. The viewer uses `hls.js` when Media Source Extensions are available. When `hls.js` is unavailable but the browser advertises native `application/vnd.apple.mpegurl` playback, the viewer assigns the manifest directly to the `<video>` element. The API may label the same broader-compatibility path as `ll-hls` with low-latency hints.

The compatibility suite requires source attachment on Chromium and Android Chrome, and on WebKit outside the Windows Playwright media limitation. Firefox and Windows WebKit may use the explicit unavailable state only when the browser lacks the required media capability. The suite also covers transient playback API recovery across each declared engine class. It does **not** replace the release candidate's real-media golden path, which is responsible for proving playlist advancement and decoded media through the actual SRS/transcoder/OvenMediaEngine stack.

Attachment tests hold their metadata-only example CDN manifest request pending
until fixture teardown. They still execute the real player's capability and
source attachment paths; uncontrolled DNS/HTTP failure must not race those
assertions. A separate explicit 404 case requires the unavailable state after
the player's bounded error lifecycle and keeps chat usable. Neither test
pretends that a pending request or a mocked playlist proves media decoding.

### WebRTC

The viewer has an OvenPlayer-backed WebRTC path when the API returns `protocol: "webrtc"`. WebRTC is **not promoted to a browser-wide support claim by the Playwright compatibility matrix alone**. NAT/ICE/TURN behavior, hardware/browser media behavior, and the real OME path require production-like media qualification. Operators must not infer physical-device WebRTC support from the mocked compatibility tests.

### Autoplay and audio

BitRiver Live does not promise audible autoplay. The HLS `<video>` element uses browser-native controls and is not marked `autoplay`; browsers may require a user gesture before playback. The WebRTC player requests `autoStart` with audio enabled, but browser autoplay policy can still require user interaction. A blocked autoplay attempt is therefore a browser policy outcome, not a supported guarantee that BitRiver bypasses.

### Fullscreen and picture-in-picture

HLS playback uses the browser's native video controls. Fullscreen and picture-in-picture are available only when the browser/device exposes them through those controls. BitRiver Live does not currently ship a separate cross-browser fullscreen/PiP control layer and does not make a stronger support promise than the underlying browser.

### Quality selection

On a live channel press **Play**. **Auto** lets hls.js adapt to the connection.
When the playlist offers multiple playable levels, use **Video quality** below
the video to choose one. Choose **Auto** again if playback stalls. Changing
the stream or retrying playback resets the choice. Native HLS delegates quality
to the browser. Single-level streams and WebRTC have no manual selector.

To check UHD playback, select **2160p (4K)** if offered. Allow buffered video
to finish, then open **Playback stats**. Check **Video size** for 3840 × 2160.
**Active quality** shows the current playlist level and its advertised bitrate.
**Playing** reports the video element's actual picture height. A menu selection
alone does not prove that the browser decoded a UHD picture.

- If the server reports 2160p but the menu omits it, compare the published
  playlist with the codecs the device can play. A single 2160p level needs no menu.
- If both omit it, check the encoder's input dimensions, the transcoder's
  configured outputs and the published master playlist in order. The viewer
  cannot establish the original source size or whether an output was upscaled.
- If playback fails, try **Retry playback**. A browser without either HLS
  path shows a compatibility message. This feature does not certify UHD delivery.

While stats are open the viewer samples contiguous buffered seconds, dropped
frames, estimated network bandwidth and distance from the live edge once a
second where available. Live delay excludes upstream production time.

### Local playback evidence

On 1 January 2027 (Mountain time), a Windows Docker Desktop source build
received a synthetic 1280 × 720 RTMP stream. The viewer opened the OME
LL-HLS playlist on the same `localhost:8080` origin. The table records
observations from Playwright on that host.

| Browser profile | Live channel result |
| --- | --- |
| Chromium 161.0.8219.4 desktop and emulated Pixel 7 | Video advanced at 1280 × 720. Playback stats opened. |
| Firefox 162.0.1 desktop | Video advanced at 1280 × 720. Playback stats opened. |
| Windows WebKit 27.2 desktop and emulated iPhone 15 | The browser lacked a usable HLS path and displayed the compatibility message. |

All five layouts fit the viewport. The [screenshots](assets/screenshots/README.md)
show the single-level live playlist. In a separate standalone viewer test with
fixture channel metadata and real FFmpeg HLS segments, Chromium desktop and
Pixel 7 emulation started in Auto, decoded 360p, switched to 720p and back
to 360p, then returned to Auto. These checks leave physical phones, shipping
Safari, 2160p delivery and production networking unverified.

## Mobile behavior

The release-blocking mobile projects require touch activation of primary navigation/auth surfaces and assert that the document does not horizontally overflow at the emulated supported viewport. Existing Chromium regression tests additionally cover multiple narrow widths, sidebar focus management, Escape/backdrop behavior, and populated channel/chat layouts.

Soft-keyboard behavior is browser/OS dependent and cannot be fully represented by desktop-hosted Playwright emulation. The mobile compatibility gate verifies that the composer/auth/navigation surfaces remain reachable and layout-safe; physical-device qualification is still required before claiming behavior tied specifically to Android or iOS virtual keyboards, orientation sensors, or browser chrome.

## Browser-version policy

- CI qualifies the browser engines bundled with the repository-pinned Playwright version.
- Dependency updates that change Playwright/browser revisions must pass the complete compatibility matrix before merge.
- A regression isolated to one engine is release-blocking for that supported class. The project does not use retries to hide it.
- If an upstream browser defect cannot be fixed safely, the support boundary must be explicitly narrowed here with the upstream issue, affected versions, user-visible fallback, owner, and removal/review date.
- Real Safari/iOS/Android version claims require evidence from those shipping browsers/devices; Playwright engine/device emulation is necessary evidence, not sufficient evidence for hardware-specific certification.

## Unsupported or not-yet-qualified combinations

The following are not implied by the supported matrix:

- every historical browser version;
- embedded webviews, smart-TV browsers, game-console browsers, or unusual Chromium forks;
- physical Safari/iPhone/Android certification from Playwright emulation alone;
- browser-wide WebRTC success across arbitrary NAT/TURN/firewall environments;
- guaranteed audible autoplay;
- uniform fullscreen/PiP behavior beyond native browser controls;
- uniform manual rendition selection.

Unsupported playback must fail visibly through the viewer's loading/reconnecting/unavailable states rather than silently reporting healthy playback.

## Release evidence

For a stable candidate, retain or link:

1. the protected Viewer CI run containing all five compatibility projects plus the desktop Chromium regression;
2. the Playwright HTML report for browser-specific failures/triage when needed;
3. the full-stack real-media golden-path result for the exact release candidate;
4. any physical-browser/device results used to make a claim beyond the Playwright engine matrix;
5. documented exclusions or temporary support-boundary reductions.

This matrix is an executable support contract, not a marketing list. If CI, real-media evidence, and documentation disagree, the narrower proven boundary wins.
