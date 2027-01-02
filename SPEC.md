# SPEC

## Ubuntu reboot acceptance

An operator can distinguish a real reboot of the installed BitRiver host
from restarting a container, verify recovery without exporting secrets,
and see which checks still require a target production deployment.
Fresh and upgraded installs must let the media server reach public HLS
without exposing private host directories or changing stored media.

## Viewer quality and product documentation

Viewers can see what quality is playing, choose an available HLS level or
return to Auto, and check the decoded video and playback health on a phone
or desktop. A browser that manages its own video should explain the limit.
READMEs should show the running product with real, safe demo content.

## Restore identity and migration history

An operator rehearsing a rollback or disaster recovery can require the
exact approved source commit. The restore command must reject conflicting
migration history before it creates a database and report which identity
checks it performed. Preserve existing backup formats and the post-restore
comparison against the actual database.

## Scheduled PostgreSQL backups

Operators can opt into nightly backups on a packaged single host, tell when
an upload fails, and verify remote copies independently. A finished dump
must release its database snapshot. An incomplete or damaged local copy
must never displace a verified set from the retention minimum.

## Hardware-aware first run

A new self-hoster can start a private source installation in one command.
The installer should explain and apply initial video and connection
settings for the available machine, without model-specific assumptions.
Operators can preview the recommendation and keep their own choices.
Re-running setup must preserve saved tuning and access credentials.

## Self-hosted payment preflight

Anyone can prepare a streaming installation without enabling payments.
An operator can inspect optional BTCPay configuration before startup,
without contacting a provider, creating secrets or authorizing payments.
The result must distinguish local file checks from live readiness.

## BTCPay pre-launch assurance

Only a least-privileged grant for the intended recipient may serve checkout.
Keep store secrets private and short-lived grants bounded. Confirmations must
match issued terms and distinct settled payments. Share provider capacity
fairly without interfering with authentication or playback. Operators need
a documented go/no-go decision with evidence before live use.

## Creator BTCPay connections

Channel owners can approve one store in BTCPay, verify Lightning readiness
and explicitly activate or disconnect it from Creator. No manual credential
copying. Only verified settlement may show a payment. An unauthorized
request, bad grant, outdated session or failed write cannot change routing.

## Lightning checkout and creator receipts

A guest can request a fixed-amount Lightning invoice for an enabled channel.
An on-chain invoice is also possible when the operator enables it. The creator
can see a payment arrive in the live workspace without reloading. Only matched
settled payments count. Opening a wallet, submitting a tip reference and
direct transfers to an untracked static address never count as confirmations.
The existing Bitcoin flow keeps working without provider setup.

## Bitcoin support

A creator can publish, change or remove a Bitcoin receiving address from
Profile. Anyone on their channel can open a wallet or scan an equivalent
payment request with an optional amount. The viewer can inspect the entire
destination and approves any payment in their wallet. BitRiver never asks for
private keys or infers payment from a click. Existing tip references remain
available separately.

## Multiple tabs

A second tab changes the visible connection total immediately. It does not
add a duplicate person or affect the video audience.

## Transcript consistency

A viewer can send a text action and recognize it after refresh. When an owner
or administrator deletes a saved message, connected viewers lose the same
row as viewers fetching history. No client can forge a removal.

## Chat identity

The roster only says online after a current snapshot. History and live chat
show matching server-provided identity and badges without granting rights.
Disconnected views use a clearly labeled recent-chatters fallback.

## Live room state

A subscribed room sees a single live or offline notice for each successful
transition. These ephemeral notices use server time and cannot interrupt
publishing or alter stored history.

## Live chat privacy

Ordinary viewers receive a useful moderation summary. The channel owner,
administrators and moderators can act on approved details. Evidence, filter
patterns and rejected text stay out of live room delivery. Preserve chat
commands, moderation records and audit history.

## Single-host operation

A first-time operator can find the next step from sign-in through the first
1080p broadcast and see how to recover when a required service is unavailable.
Only viewer settings reach the viewer. Redis starts and reports readiness
without password arguments. The integrated viewer installs on both Windows
and the shipped Linux image. Merging requires the protected repository gate.

## Security acceptance

Only a key holder may publish. Uploads must use approved media sources.
Authenticated mutations must retain the acting user, enforce cookie CSRF
protection and throttle MFA. External sign-in must prove email ownership
and browser continuity, including with the cross-site session option enabled.
Services should receive only necessary secrets.
Keep legitimate creator, viewer and operator flows working.

## Product Goal
BitRiver Live is a self-hostable live streaming website for communities that need the core Twitch-style loop without depending on a hosted platform: account signup, creator channels, RTMP ingest, live playback, chat, moderation, and published past broadcasts.

## User Goals
- Operators can deploy the stack with the repository's Docker Compose contract and verify it without private chat context.
- Viewers can sign up, browse live channels, watch a stream, chat while signed in, follow creators, and report abusive chat.
- Creators can create a channel, schedule upcoming streams, find ingest credentials, go live from a common encoder such as OBS, monitor stream health, and publish recordings as VODs.
- Moderators and channel owners can review reports and take action on disruptive chat behavior.
- Contributors can execute scoped work through `SPEC.md` -> `PLAN.md` -> `TASKS.md` in order.

## Product Success Criteria
- A clean checkout can render the Compose contract and boot the canonical stack from the documented quickstart.
- Public self-signup works when enabled, including sign-in, sign-out, session expiry, and creator onboarding.
- A creator can create or manage a channel and retrieve RTMP ingest settings without editing deployment files.
- A creator can publish an upcoming stream schedule that appears on the public channel page.
- A real ingest session transitions the channel live, exposes playback to viewers, and returns offline after publish stops.
- Live chat loads, sends messages, updates in near real time, handles auth-required states, and supports viewer reports.
- Completed recordings stay private until a creator publishes them; published VODs appear on channel and Videos pages.
- Operational docs cover backups, restore, deploy smoke checks, and manual acceptance of the live streaming happy path.

## Contributor Success Criteria
- `PLAN.md` is updated during initial read-only analysis before implementation.
- `TASKS.md` lists small, reviewable tasks in execution order with status, acceptance criteria, and check results.
- After each completed task, the assignee runs relevant tests/checks and records status in `TASKS.md`.
- Runtime behavior, operator workflows, or public contracts are reflected in source-of-truth docs.
- Workflow docs remain short working artifacts.

## Current Change Success Criteria
- Only a valid `vMAJOR.MINOR.PATCH-PRERELEASE` tag can enter the build workflow; validation credentials remain generated, consumed, and destroyed inside one job.
- The candidate publishes public first-party images by exact tag and digest, then blocks GitHub prerelease creation until the anonymous pull-only Compose stack passes the scanner-approved full product path.
- Every public candidate artifact, SBOM, image signature, dependency/image manifest, and fixed-schema gate result is rooted in complete checksums plus a keylessly signed deterministic release-set manifest.
- Stable publication is a manual, environment-reviewed promotion of one existing candidate manifest. It performs no build, copies candidate artifacts byte-for-byte, and retags the five exact image digests.
- A tracked promotion record binds clean-host, backup/restore, upgrade/rollback, capacity, OME resilience, SLO, security, and viewer evidence to one candidate manifest hash; missing, open, revoked, or cross-candidate evidence fails before write approval.
- Stable promotion is retry-safe, publishes through a draft release, refuses conflicting tag/asset/alias state, emits signed stable and rollback roots, and treats `latest` as optional and non-authoritative.
- Candidate revocation is signed and append-only, cannot change stable state, and prevents later promotion.
- A release candidate is not described as stable or clean-host approved until Ubuntu/XOA install, Nginx Proxy Manager/browser playback, reboot/recovery, and the other tracked production gates genuinely pass.

## Previous Change Success Criteria - production golden path
- One release-blocking harness exercises the real canonical Compose services rather than mocked adapters or only the storage package.
- The harness creates real accounts and a creator channel, publishes deterministic 1080p RTMP with audio, observes the live/offline lifecycle, and proves OME plus transcoder playback is decodable and advancing.
- Authenticated chat send/history and an owner moderation action pass through the real API and Redis-backed chat path.
- A generated short VOD is uploaded, transcoded, published, listed for viewers, and media-probed through the supported playback surface.
- Health, readiness, status, viewer metadata, and media content assertions use bounded retries that identify the failed stage instead of hiding hangs.
- Evidence is machine-readable, includes timing and media probe results, excludes secrets, and passes a sentinel-based release-evidence scan on both success and failure.
- The same running-stack assertions can be reused by source CI, tagged pull-only release promotion, and clean Ubuntu/XOA acceptance.
- Build-mode Docker Desktop/CI proof is not described as tagged pull-only, browser recovery/quality, reboot, or repeated-run stability evidence until those direct gates pass.
