import { useEffect, useState, type ReactNode, type RefObject } from "react";
import Hls from "hls.js";
import type { Playback } from "../lib/viewer-api";

export function bufferAhead(video: HTMLVideoElement) {
  const { buffered, currentTime } = video;
  for (let i = 0; i < buffered.length; i++) {
    if (buffered.start(i) <= currentTime && currentTime < buffered.end(i)) {
      return buffered.end(i) - currentTime;
    }
  }
  return 0;
}

function bitrate(bps: number) {
  return bps >= 1e6 ? `${(bps / 1e6).toFixed(1)} Mbps` : `${Math.round(bps / 1000)} kbps`;
}

function resolution(height: number) {
  return height === 2160 ? "2160p (4K)" : `${height}p`;
}

function readLevels(hls: Hls | null) {
  const levels = hls?.levels.map(({ height, bitrate: bps }, index) => {
    const name = height ? resolution(height) : `Level ${index + 1}`;
    return { height, label: bps ? `${name} · ${bitrate(bps)}` : name };
  }) ?? [];
  return { levels, selected: hls?.manualLevel ?? -1, current: hls?.currentLevel ?? -1 };
}

function readStats(video: HTMLVideoElement, hls: Hls | null) {
  const bandwidth = hls?.bandwidthEstimate;
  const latency = hls?.latestLevelDetails?.live ? hls.latency : undefined;
  return {
    "Buffer ahead": `${bufferAhead(video).toFixed(1)} s`,
    "Dropped frames": video.getVideoPlaybackQuality?.().droppedVideoFrames ?? "Unavailable",
    "Estimated bandwidth": bandwidth && Number.isFinite(bandwidth) ? bitrate(bandwidth) : "Unavailable",
    "Live delay": latency && Number.isFinite(latency) ? `${latency.toFixed(1)} s` : "Unavailable"
  };
}

export type PlaybackEngine = "native" | { hls: Hls; selectLevel: (index: number) => void };

type Props = {
  videoRef: RefObject<HTMLVideoElement | null>;
  engine: PlaybackEngine;
  renditions: Playback["renditions"];
  children: ReactNode;
};

export function PlaybackQuality({ videoRef, engine, renditions, children }: Props) {
  const hls = engine === "native" ? null : engine.hls;
  const [{ levels, selected, current }, setQuality] = useState(() => readLevels(hls));
  const [size, setSize] = useState({ width: 0, height: 0 });
  const [open, setOpen] = useState(false);
  const [stats, setStats] = useState<ReturnType<typeof readStats>>();

  useEffect(() => {
    const video = videoRef.current;
    if (!video) return;
    const resize = () => setSize({ width: video.videoWidth, height: video.videoHeight });
    const refresh = () => setQuality(readLevels(hls));
    resize();
    refresh();
    video.addEventListener("resize", resize);
    video.addEventListener("loadedmetadata", resize);
    hls?.on(Hls.Events.MANIFEST_PARSED, refresh);
    hls?.on(Hls.Events.LEVELS_UPDATED, refresh);
    hls?.on(Hls.Events.LEVEL_SWITCHED, refresh);
    return () => {
      video.removeEventListener("resize", resize);
      video.removeEventListener("loadedmetadata", resize);
      hls?.off(Hls.Events.MANIFEST_PARSED, refresh);
      hls?.off(Hls.Events.LEVELS_UPDATED, refresh);
      hls?.off(Hls.Events.LEVEL_SWITCHED, refresh);
    };
  }, [hls, videoRef]);

  useEffect(() => {
    const video = videoRef.current;
    if (!open || !video) return;
    const sample = () => setStats(readStats(video, hls));
    sample();
    const timer = window.setInterval(sample, 1000);
    return () => window.clearInterval(timer);
  }, [hls, open, videoRef]);

  const offered = levels.some(({ height }) => height === 2160);
  const reported = renditions?.some(({ name }) => /\b(2160p?|4k|uhd)\b/i.test(name));
  return (
    <div className="playback-quality" data-testid="playback-quality">
      {children}
      {size.height > 0 && <span>Playing {resolution(size.height)}</span>}
      {engine !== "native" && levels.length > 1 ? (
        <select
          aria-label="Video quality"
          data-testid="video-quality"
          value={selected}
          onChange={(event) => {
            engine.selectLevel(Number(event.target.value));
            setQuality(readLevels(hls));
          }}
        >
          <option value={-1}>Auto</option>
          {levels.map(({ label }, index) => <option key={index} value={index}>{label}</option>)}
        </select>
      ) : !hls ? <span>Browser-managed quality</span> : null}
      <details onToggle={(event) => setOpen(event.currentTarget.open)}>
        <summary>Playback stats</summary>
        <dl>
          <div><dt>Video size</dt><dd>{size.height ? `${size.width} × ${size.height}` : "Waiting for video"}</dd></div>
          <div><dt>Active quality</dt><dd>{levels[current]?.label ?? "Unavailable"}</dd></div>
          {Object.entries(stats ?? {}).map(([name, value]) => (
            <div key={name}><dt>{name}</dt><dd>{value}</dd></div>
          ))}
        </dl>
        {size.height < 2160 && (
          <p className="muted">
            {!hls ? "This browser controls quality and does not list individual streams."
              : !levels.length ? "Waiting for a playlist."
              : !offered ? reported
                ? "The server reports 2160p, but this player has no selectable 2160p stream."
                : "No 2160p stream is listed by this player. Check the source and transcoder output."
              : levels[selected]?.height === 2160
                ? "2160p requested. If the picture stays at a lower resolution, try Auto."
                : size.height ? "2160p is available. The current picture is below 2160p." : "2160p is available."}
          </p>
        )}
      </details>
    </div>
  );
}
