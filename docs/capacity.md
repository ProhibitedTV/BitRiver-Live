# How much server and upload capacity do I need?

For a **one-channel pilot**, start testing on a dedicated 8 vCPU, 32 GB RAM
host with NVMe storage. Check the server's **upload** speed first. Ten
direct 1080p viewers at the measured steady rate would use about 62 Mbps
of media. A connection with 100 Mbps of **sustained usable upload** is a
reasonable first test for that audience. Allow more for other traffic and
bursts. Test from outside your network before inviting viewers.

This is a planning example. The measurements below come from a short
Windows Docker Desktop run. The [Ubuntu production profile](production-single-host.md)
still needs testing with a signed candidate on the intended machine.
No stream count is guaranteed. The 4 logical CPUs, 8 GiB RAM and 20 GiB free
in [quickstart](quickstart.md) are startup checks.

## Budget for your audience

1. **Upload** — multiply simultaneous viewers at each quality by the measured
   Mbps for that quality, add the results, then divide by 0.70 for 30% spare
   capacity. Add overhead for HTTP, TLS, retries and other services. The
   default spike moved 81.7 Mbps of media alone. That calls for at least
   117 Mbps before overhead. Test a faster link for that peak. Lower quality
   options only save bandwidth when viewers select them.
2. **Transfer and storage** — each sustained 1 Mbps transfers 0.45 GB per
   hour in decimal units. At 6.20 Mbps one viewer transfers 2.79 GB per hour.
   For recordings, multiply the sum of the bitrates **you retain** by 0.45
   and the hours kept. One retained 6.20 Mbps copy for 100 hours takes about
   279 GB regardless of the number of viewers. Budget separately for sources,
   other renditions, temporary files, logs, databases and backups. Keep the
   startup free-space reserve available.
3. **CPU and RAM** — add one publisher at a time. Keep at least 30% of both
   free at peak and check each container's limit. In the two-publisher spike
   the encoder averaged 3.35 cores and reached 2.61 GiB. The optional
   [limits overlay](../deploy/docker-compose.limits.yml) defaults to 4 cores
   and 4 GiB for the transcoder. That CPU ceiling leaves little margin.
   Test with the actual overlay before enabling it. Reduce the ladder or
   publisher count if media stops advancing, CPU throttles or queues grow.

## Measured source run on 20 December 2026

Both profiles passed all four phases. We observed **0 errors in 4,497
workload operations**, including media, playlists, directory reads and chat.
All 64 samples had healthy probes and the expected stream and encoder counts.
Both runs drained to zero streams and jobs. Each API already had one HTTP
5xx before load. On the default stack that request was for `/viewer`.
Neither run added any 5xx. Wait for the viewer to load before starting a test.

| Outputs | Phase | Live inputs / HLS clients | Seconds | Mean / peak CPU cores | Peak RAM (GiB) | Mbps per viewer | Segment p95 (ms) |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Single | Warm-up | 1 / 1 | 31.6 | 0.82 / 0.92 | 1.38 | 2.70 | 31 |
| Single | Steady | 1 / 4 | 62.9 | 0.88 / 0.96 | 1.45 | 2.72 | 47 |
| Single | Spike | 2 / 12 | 31.9 | 1.50 / 1.58 | 2.39 | 2.68 | 79 |
| Single | Soak | 1 / 4 | 122.8 | 0.82 / 0.93 | 1.58 | 2.74 | 62 |
| Default | Warm-up | 1 / 1 | 31.8 | 1.90 / 2.30 | 1.54 | 5.96 | 62 |
| Default | Steady | 1 / 4 | 63.0 | 1.56 / 2.03 | 1.62 | 6.20 | 109 |
| Default | Spike | 2 / 12 | 32.7 | 3.56 / 3.78 | 2.98 | 6.81 | 375 |
| Default | Soak | 1 / 4 | 122.9 | 1.67 / 1.91 | 1.78 | 6.30 | 94 |

The encoder used about **94% of project CPU** in the default spike.
Segment fetch p95 rose from 109 ms to 375 ms as the load rose, while
directory and chat p95 stayed below 80 ms. Segment time measures one HTTP
download. It does not measure glass-to-glass latency or buffering.

Download the [phase totals and p95 timings](benchmarks/capacity-phases.csv)
and [project samples](benchmarks/capacity-samples.csv). `single` and
`ladder` label the two runs. The CSVs retain numeric observations only.
Times are milliseconds, 100% CPU is one logical core, and peak RAM is the
largest simultaneous sum across the nine running containers. Mean CPU
is the arithmetic mean of those sums. Rates use media bytes × 8 divided
by actual phase seconds, clients and 1,000,000. Fresh phase clients may
fetch the latest segment again. Host free space covers the workspace drive.

Docker block-write counters grew by about 23 MB and 75 MB respectively
between the first and last samples. Network counters include internal hops.
These counters cannot predict sustained disk writes, recording size or WAN
usage. Docker caching and unrelated host activity affect the measurements.

## Reproduce the comparison

- **Build** — [source 8450f348](https://github.com/ProhibitedTV/BitRiver-Live/commit/8450f34805481b2122b76cbc1c522fd9b845f73c),
  Docker Engine 29.9.3, Compose 5.7.1, PostgreSQL 15, Redis 7, SRS 5.0.185,
  OME 0.16.0. Windows 10 Pro, Ryzen 7 2700X (8 cores, 16 threads), 32 GiB
  nominal, Docker VM with 16 logical CPUs and 23.47 GiB. Other services
  shared the machine. No optional limits overlay or GPU encoding.
- **Stack** — use a disposable development stack built from the same source
  for each run. We used the [quickstart smoke fixture](../scripts/test-quickstart.sh)
  with private loopback ports, a named volume at `/work`, test signup enabled,
  protected API metrics and reachable HLS at `http://127.0.0.1:9080/hls`.
  Use unique secrets. Keep the metrics token in a private file outside the
  artifact directory. Never point the harness at a customer installation.
- **Video** — first use `BITRIVER_TRANSCODE_LADDER=1080p:2500`, then use
  the empty default on fresh test volumes. Confirm one then three outputs
  (1080p, 720p and 480p at 6000, 4000 and 2500 kbps). Both use CPU libx264
  veryfast with AAC in FFmpeg 8.0.1. Inputs are FFmpeg 9.0 synthetic RTMP
  1920×1080 at **15 fps**, H.264 ultrafast 2500 kbps with 128 kbps AAC.
  Each stack passed the [product check](../scripts/test-production-golden-path.sh)
  including HLS decode, chat, moderation and VOD before the ramp.
- **Load** — [small scenario](../scripts/capacity-scenarios/rc-qualification-small.json),
  SHA-256 of canonical JSON `12b7215c3f62f81be66f27776710bc9bf65cc828cdedd744aa25d163e130d092`.
  Clients poll the 1080p playlist once per second and fetch the newest
  segment when it changes. Directory requests per second are 1, 2, 4, 2
  and chat messages per second are 0, 1, 2, 1 across the four phases.
  The five-second wait plus collection time yielded about one sample
  every eight seconds. The table includes collection time. Startup and
  shutdown fall outside phase timings.

Run from the repository root with the updated harness, Bash, Python 3.12,
Docker and FFmpeg on the host. Set `SOURCE_COMMIT` to the full SHA of the
**deployed build**, `PROJECT` to the test Compose project, `DATA_DIR` to its
host storage path, `TOKEN_FILE` to the private metrics file and `PROFILE`
to `single` or `ladder`. Adapt the loopback URLs to your isolated setup.
This command persists test accounts, channels and media.

```bash
./scripts/test-capacity-qualification.sh --live --source-rehearsal \
  --confirm-dedicated-environment --client host --collector-mode co-located \
  --source-commit "${SOURCE_COMMIT:?}" --compose-project "${PROJECT:?}" \
  --data-path "${DATA_DIR:?}" --metrics-bearer-file "${TOKEN_FILE:?}" \
  --base-url http://127.0.0.1:18080 --rtmp-base-url rtmp://127.0.0.1:1935/live \
  --media-host-override 127.0.0.1 --artifact-dir ".artifacts/capacity-${PROFILE:?}"
```

Check `capacity-rehearsal.json` for `passed`, every phase, zero final jobs
and streams, and a successful secret scan. If Windows rejects
`-hide_banner`, use `where.exe ffmpeg` and `ffmpeg -version` to check that
the real encoder precedes any Python wrapper in PATH.

## Before publishing a production limit

The client ran on the same host over loopback. Project totals exclude the
load generator, OS and VM overhead. Windows provided disk samples only at
host level. The 5 GiB emergency stop is separate from the 20 GiB setup
requirement. Short sampled peaks can miss stalls. These runs did not
exercise a browser audience, WAN, TLS, WebRTC, 30/60 fps, hardware
encoding or sustained VOD work.

Repeat with the [verified candidate procedure](operations.md#capacity-qualification-harness)
on the intended Ubuntu host, external clients and the real proxy. Test
real content at the intended frame rate for hours. Record dropped frames,
playlist progression, playback stalls, Postgres pool waits, Redis backlog,
disk latency and network peaks. Confirm graceful overload and recovery
before setting an admission limit. Track that work in
[#1303](https://github.com/ProhibitedTV/BitRiver-Live/issues/1303).
