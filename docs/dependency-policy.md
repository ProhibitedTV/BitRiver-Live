# Dependency checksum policy

BitRiver Live keeps the default verification path offline:

- `GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off`
- `./scripts/verify.sh`

Those defaults are intentional and must remain unchanged for local and CI verification.

Production binaries and images use a separate, generated module graph:

```bash
go run ./cmd/tools/production-module --output go.production.mod
go mod download -modfile=go.production.mod all
```

The helper removes every local `third_party` replacement without mutating `go.mod`. Production builds must compile with `-modfile=go.production.mod` and pass `cmd/tools/verify-production-binary`; hand-maintained `-dropreplace` lists are prohibited because they drift as dependencies change.

## When maintainers may refresh `go.sum`

Refresh `go.sum` only when dependency metadata changes, including:

- updates to `go.mod` `require` entries,
- replacement strategy updates for `third_party/` mirrors,
- intentional checksum resync after dependency mirror refreshes.

Do **not** refresh `go.sum` as part of unrelated changes.

## Controlled checksum refresh procedure (network-enabled)

Run this from repository root in a network-enabled shell:

```bash
./scripts/refresh-go-sum.sh
```

The script derives the upstream graph through `cmd/tools/production-module`, downloads it in an isolated temporary module file, and writes a non-empty root `go.sum`.

## Required review before commit

Before committing a refreshed `go.sum`, maintainers must review the dependency diff:

```bash
git diff -- go.sum
```

Only commit expected checksum changes.

## Read-only guard

Use this read-only check locally or in CI to ensure `go.sum` was not cleared:

```bash
./scripts/check-go-sum-not-empty.sh
```

## Supported production lines

- Go 1.26.0 is the minimum source language version. CI and production builders use the exact patch in [`.go-version`](../.go-version). The December 2026 baseline is Go 1.26.12.
- Node.js: 24 LTS only for the viewer. `.nvmrc`, CI, release jobs, and the viewer image must agree on major 24.
- Next.js: 16.x Active LTS with React 19.3.x. Security and patch updates are reviewed within seven days; major upgrades require the full viewer build and Playwright gates.
- Lockfiles and checksums are release inputs. Dependency PRs must include the resolved diff, audit result, and applicable runtime tests.

Dependabot checks GitHub Actions, Go modules, and viewer npm dependencies weekly. Minor and patch updates are grouped by runtime area; major updates remain isolated for explicit migration review.

### Maintaining the Go toolchain

Review [Go release history and support dates](https://go.dev/doc/devel/release)
alongside weekly dependency updates. Evaluate the next Go line while both
lines are supported. Apply security patches to the current line in these steps.

1. Update `.go-version`, the reviewed version in `scripts/runtime_baseline_test.go`
   and the first stage of the root, transcoder, SRS controller and OME config
   Dockerfiles together. Keep each builder's image variant and local toolchain
   selection. A compiler patch alone needs no module or mirror edits.
2. Compare `go env GOVERSION` with the pin, then run `./scripts/verify.sh --viewer`
   and `./scripts/run-govulncheck.sh`. Check the compiler reported in the raw
   scanner configuration for the root and every replacement module.
3. Rebuild the images. Use `go version -m` on the extracted service binaries,
   bootstrap helper and OME configuration CLI to verify their compiler.
   Repeat the [media and release checks](release-gates.md) on the rebuilt
   images. A patched source tree leaves previously published artifacts unchanged.

Viewer lock updates must retain optional WebAssembly dependency entries used by
Sharp and the native resolver fallback, even when they are not installed on the
maintainer's host. Windows npm can accept a graph that Alpine's newer npm rejects
as incomplete. If that happens, regenerate the lock with the existing Node 24
Alpine builder and an empty dependency directory, then prove clean installs on
both Windows and Alpine. The structural WASM lock test catches missing entries;
it does not replace `npm ci`, version resolution, audit, or image qualification.

The current tooling pins Node types 26.6.12 and ts-jest 29.4.15.
Playwright 1.66.1 and axe-core 4.14.1 exercise the viewer built with
React 19.3.1, hls.js 1.7.5 and OvenPlayer 0.11.1. Keep TypeScript 6.0.3
until both ts-jest and eslint-config-next support the new compiler.
Node type package versions do not change the supported Node 24 runtime.
The earlier ts-jest 29.4.14 patch reverted compiler utility changes. Run
the transformed Jest suite as well as lint, the production build and browser
matrix. See the [upstream changelog](https://github.com/kulshekhar/ts-jest/blob/v29.4.14/CHANGELOG.md).

## Vulnerability gates and exceptions

`govulncheck` reachable findings and npm high/critical findings block CI and release. Critical findings cannot receive a release exception. A temporary high-severity exception requires all of the following in a dedicated security PR:

- advisory ID and affected package/module,
- reachability and deployment impact analysis,
- named owner and tracking issue,
- mitigation or compensating control,
- ISO expiry date no more than 30 days out.

Go exceptions live in `scripts/govulncheck-baseline.json`; the scanner rejects incomplete or expired entries. npm remains fail-closed and has no exception file. If an npm high finding must be accepted, maintainers must first add an equivalently validated, package-and-advisory-specific policy mechanism in the same reviewed security PR. Never use `continue-on-error`, lower the audit threshold, or run `npm audit fix --force` to bypass the gate.

## Current security mitigations

The December source update pairs Next.js and eslint-config-next 16.5.3
with Sharp 0.35.6. It also locks cross-spawn 7.1.2, ws 8.23.4, Zod 4.6.7
and both supported semver lines (6.3.2 and 7.8.6). Keep Browserslist 4.28.9,
PostCSS 8.5.28 and the brace-expansion 5.1.6 CommonJS adapter in place.

Jest, test-exclude and TypeScript ESLint still request older glob or
minimatch versions. The scoped overrides select glob 15.0.21 and minimatch
11.0.33 for those consumers while preserving ESLint's callable minimatch 3.
The lockfile also resolves @isaacs/nonrecursive-glob-match 1.1.15 and
keeps js-yaml on 3.16.1 for Istanbul and 4.4.1 for ESLint. Check both
js-yaml copies when refreshing the lockfile.
Recheck the overrides when the parent ranges change. Test file discovery,
lint, the browser suite and a clean Alpine build before removing them.
Windows lockfile updates can drop optional @emnapi/core and @emnapi/runtime
entries. Keep the optional dependency check and verify `npm ci` on both
Windows and Alpine before accepting a regenerated lockfile.

The October 7 refresh adopts Sharp 0.35.5 for the upstream librsvg fix
([GHSA-wq5f-xc86-pv6w](https://github.com/lovell/sharp/security/advisories/GHSA-wq5f-xc86-pv6w))
and pins source-map-js 1.2.2 for indexed source-map offset denial of service
([GHSA-68fv-2mgg-jv7q](https://github.com/advisories/GHSA-68fv-2mgg-jv7q)).
The high/critical audit gate remains unchanged. Report any moderate findings
separately even when that gate passes.
These source patches do not change already published RC23 bytes; that candidate
cannot be approved for stable promotion using the refreshed source audit.

The October 9 tooling refresh pins Handlebars 4.7.10, consumed by ts-jest,
for [unsafe template embedding](https://github.com/advisories/GHSA-xw65-4hp5-5hc7),
[AST type confusion](https://github.com/advisories/GHSA-8r5x-fm3f-whwj) and
[own-property check bypass](https://github.com/advisories/GHSA-p8wg-vrv2-v86f).
The latter two advisories are critical; the existing npm gate remains mandatory
even though this dependency belongs to development tooling. The lock guard checks
all nested copies. This source update also requires fresh candidate qualification;
it does not repair packages or images already published.

The unpatched `braces@3.0.3` nesting advisory GHSA-vfj7-8cjw-p6xm affects the
ESLint-only `fast-glob -> micromatch` dependency chain. A private MIT-licensed
fork in `web/viewer/vendor/braces` bounds syntax nesting and validates external
ASTs before recursive walkers. This is a real code mitigation, not an audit
exception. Package-name substitution means a clean audit is not independent
proof of safety: review the source and attack/compatibility tests too.

BitRiver Live maintainers own the fork and will review removal by 2026-10-16.
See its `UPSTREAM.md` for source provenance, limits, and removal procedure.
Do not remove dependency overrides without a clean install, audit, tests,
production build, and Docker qualification. No vulnerability gate is weakened.
