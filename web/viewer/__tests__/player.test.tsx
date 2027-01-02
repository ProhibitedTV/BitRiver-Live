import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import Hls from "hls.js";
import { Player } from "../components/Player";

jest.mock("../lib/viewer-api", () => ({
  __esModule: true,
  reportViewerQoE: jest.fn()
}));

jest.mock("next/link", () => ({
  __esModule: true,
  default: ({ children, href, prefetch, ...props }: any) => (
    <a href={typeof href === "string" ? href : href?.pathname ?? "#"} {...props}>
      {children}
    </a>
  )
}));

jest.mock("hls.js", () => ({
  __esModule: true,
  default: (() => {
    const loadSource = jest.fn();
    const attachMedia = jest.fn();
    const destroy = jest.fn();
    const on = jest.fn();
    const constructor = jest.fn(() => ({
      loadSource, attachMedia, destroy, on, off: jest.fn(), levels: [], currentLevel: -1, manualLevel: -1,
      set nextLevel(value: number) { this.manualLevel = value; }
    }));
    return Object.assign(constructor, {
      supported: false,
      loadSource,
      attachMedia,
      destroy,
      on,
      isSupported: () => constructor.supported,
      Events: { LEVELS_UPDATED: "levelsUpdated", MANIFEST_PARSED: "manifestParsed", LEVEL_SWITCHED: "levelSwitched", ERROR: "error" }
    });
  })()
}));

const mockHlsConstructor = Hls as unknown as jest.Mock & {
  supported: boolean;
  loadSource: jest.Mock;
  attachMedia: jest.Mock;
  destroy: jest.Mock;
  on: jest.Mock;
};

describe("Player", () => {
	beforeEach(() => {
		mockHlsConstructor.supported = false;
		mockHlsConstructor.mockClear();
		mockHlsConstructor.loadSource.mockClear();
		mockHlsConstructor.attachMedia.mockClear();
		mockHlsConstructor.destroy.mockClear();
		mockHlsConstructor.on.mockClear();
	});

  const playlist = {
    sessionId: "demo", startedAt: "2026-01-01", protocol: "hls", playbackUrl: "https://example.test/live.m3u8"
  };

  function emit(event: string, data = {}) {
    act(() => {
      for (const [name, callback] of mockHlsConstructor.on.mock.calls) {
        if (name === event) callback(event, data);
      }
    });
  }

  test("keeps Auto, manual selection and the actual picture distinct across polls and sessions", async () => {
    mockHlsConstructor.supported = true;
    const user = userEvent.setup();
    const { container, rerender } = render(<Player channelId="chan-1" playback={playlist} />);
    const hls = mockHlsConstructor.mock.results[0].value;
    expect(screen.queryByRole("combobox")).toBeNull();
    hls.levels = [{ height: 720, bitrate: 2400000 }, { height: 2160, bitrate: 16000000 }];
    emit(Hls.Events.MANIFEST_PARSED);
    const select = screen.getByRole("combobox", { name: "Video quality" });
    expect(select).toHaveDisplayValue("Auto");
    hls.currentLevel = 0;
    emit(Hls.Events.LEVEL_SWITCHED, { level: 0 });
    const video = container.querySelector("video")!;
    Object.defineProperties(video, {
      videoWidth: { value: 1280 }, videoHeight: { value: 720, configurable: true }
    });
    act(() => { video.dispatchEvent(new Event("resize")); });
    await user.selectOptions(select, "1");
    expect(hls.manualLevel).toBe(1);
    expect(select).toHaveDisplayValue("2160p (4K) · 16.0 Mbps");
    expect(screen.getByText("Playing 720p")).toBeVisible();
    await user.click(screen.getByText("Playback stats"));
    expect(screen.getByText(/2160p requested/)).toBeVisible();
    expect(screen.getByText("720p · 2.4 Mbps", { selector: "dd" })).toBeVisible();
    rerender(<Player channelId="chan-1" playback={{ ...playlist }} />);
    expect(select).toHaveValue("1");
    Object.defineProperty(video, "videoHeight", { value: 2160 });
    act(() => { video.dispatchEvent(new Event("resize")); });
    expect(screen.getByText("Playing 2160p (4K)")).toBeVisible();
    await user.selectOptions(select, "-1");
    expect(hls.manualLevel).toBe(-1);
    await user.selectOptions(select, "1");
    hls.levels.pop();
    emit(Hls.Events.LEVELS_UPDATED);
    expect(hls.manualLevel).toBe(-1);
    expect(screen.queryByRole("combobox")).toBeNull();
    rerender(<Player channelId="chan-1" playback={{ ...playlist, sessionId: "other" }} />);
    expect(screen.queryByText(/Playing 2160p/)).toBeNull();
    expect(mockHlsConstructor).toHaveBeenCalledTimes(2);
  });

  test("reports only contiguous buffer, distinguishes server metadata and hides unavailable choices", async () => {
    mockHlsConstructor.supported = true;
    const user = userEvent.setup();
    const renditions = [{ name: "2160p", manifestUrl: "https://example.test/private" }];
    const { container } = render(<Player channelId="chan-1" playback={{ ...playlist, renditions }} />);
    const hls = mockHlsConstructor.mock.results[0].value;
    Object.assign(hls, {
      levels: [{ height: 480 }], latestLevelDetails: { live: true }, latency: 4.2, bandwidthEstimate: 5600000
    });
    emit(Hls.Events.MANIFEST_PARSED);
    const video = container.querySelector("video")!;
    Object.defineProperties(video, {
      currentTime: { value: 2 },
      buffered: { value: { length: 2, start: (i: number) => [0, 20][i], end: (i: number) => [5, 30][i] } },
      getVideoPlaybackQuality: { value: () => ({ droppedVideoFrames: 12 }) }
    });
    await user.click(screen.getByText("Playback stats"));
    expect(await screen.findByText("3.0 s")).toBeVisible();
    expect(screen.getByText("12")).toBeVisible();
    expect(screen.getByText("4.2 s")).toBeVisible();
    expect(screen.getByText("5.6 Mbps")).toBeVisible();
    expect(screen.getByText(/server reports 2160p/)).toBeVisible();
    expect(screen.queryByRole("combobox")).toBeNull();
    expect(container.innerHTML).not.toContain("private");
  });

  test("keeps native controls usable when autoplay needs a gesture", async () => {
    jest.spyOn(HTMLMediaElement.prototype, "canPlayType").mockReturnValue("probably");
    jest.spyOn(HTMLMediaElement.prototype, "play").mockRejectedValue(new DOMException("blocked", "NotAllowedError"));
    jest.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(() => {});
    jest.spyOn(HTMLMediaElement.prototype, "load").mockImplementation(() => {});
    try {
      const { container, unmount } = render(<Player channelId="chan-1" playback={playlist} />);
      expect(await screen.findByText(/Press Play/)).toBeVisible();
      expect(screen.getByText("Browser-managed quality")).toBeVisible();
      expect(screen.queryByRole("combobox")).toBeNull();
      act(() => { container.querySelector("video")!.dispatchEvent(new Event("playing")); });
      expect(screen.queryByText(/Press Play/)).toBeNull();
      expect(screen.getByText("Live")).toBeVisible();
      unmount();
    } finally {
      jest.restoreAllMocks();
    }
  });

  test("renders loading state copy", () => {
    render(<Player channelId="chan-1" loading />);

    expect(screen.getByRole("heading", { name: "Loading stream" })).toBeInTheDocument();
    expect(screen.getByText(/preparing the player/i)).toBeInTheDocument();
  });

  test("renders stream starting soon when channel is live without playback details", () => {
    render(<Player channelId="chan-1" live />);

    expect(screen.getByRole("heading", { name: "Stream starting soon" })).toBeInTheDocument();
  });

  test("renders stream ended when channel is offline", () => {
    render(<Player channelId="chan-1" />);

    expect(screen.getByRole("heading", { name: "Stream ended" })).toBeInTheDocument();
    expect(screen.getByText("Offline")).toBeInTheDocument();
  });

  test("renders stream unavailable when playback URL is missing", async () => {
    render(
      <Player
        channelId="chan-1"
        playback={{
          sessionId: "session-1",
          startedAt: new Date().toISOString(),
          protocol: "hls"
        }}
      />
    );

    await waitFor(() => {
      expect(screen.getByRole("heading", { name: "Stream unavailable" })).toBeInTheDocument();
    });
  });

  test("offers retry and browse recovery when playback is unavailable", async () => {
    const user = userEvent.setup();
    const onRetry = jest.fn();

    render(
      <Player
        channelId="chan-1"
        onRetry={onRetry}
        recoveryHref="/browse"
        playback={{
          sessionId: "session-1",
          startedAt: new Date().toISOString(),
          protocol: "hls"
        }}
      />
    );

    await waitFor(() => {
      expect(screen.getByRole("heading", { name: "Stream unavailable" })).toBeInTheDocument();
    });

    const retryButton = screen.getByRole("button", { name: "Retry playback" });
    expect(screen.getByRole("link", { name: "Browse live channels" })).toHaveAttribute("href", "/browse");

    await user.click(retryButton);

    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  test("offers a live check action when a stream has ended", async () => {
    const user = userEvent.setup();
    const onRetry = jest.fn();

    render(<Player channelId="chan-1" onRetry={onRetry} recoveryHref="/browse" />);

    expect(screen.getByRole("heading", { name: "Stream ended" })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Check for live stream" }));

    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  test("renders playback when a recovered source replaces an unavailable one", async () => {
    mockHlsConstructor.supported = true;
    const { container, rerender } = render(
      <Player
        channelId="chan-1"
        playback={{
          sessionId: "session-1",
          startedAt: new Date().toISOString(),
          protocol: "hls"
        }}
      />
    );

    await waitFor(() => {
      expect(screen.getByRole("heading", { name: "Stream unavailable" })).toBeInTheDocument();
    });

    rerender(
      <Player
        channelId="chan-1"
        playback={{
          sessionId: "session-1",
          startedAt: new Date().toISOString(),
          protocol: "hls",
          playbackUrl: "https://example.test/live.m3u8"
        }}
      />
    );

    await waitFor(() => {
      expect(container.querySelector("video")).toBeInTheDocument();
    });
    expect(screen.queryByRole("heading", { name: "Stream unavailable" })).not.toBeInTheDocument();
  });

  test("shows unavailable when neither hls.js nor native HLS can play the source", async () => {
    const nativeCapability = jest.spyOn(HTMLMediaElement.prototype, "canPlayType").mockReturnValue("");

    try {
      render(
        <Player
          channelId="chan-1"
          playback={{
            sessionId: "session-1",
            startedAt: new Date().toISOString(),
            protocol: "hls",
            playbackUrl: "https://example.test/live.m3u8"
          }}
        />
      );

      await waitFor(() => {
        expect(screen.getByRole("heading", { name: "Stream unavailable" })).toBeInTheDocument();
      });
    } finally {
      nativeCapability.mockRestore();
    }
  });

  test("prefers hls.js over an unreliable native HLS capability signal", async () => {
    mockHlsConstructor.supported = true;
    const nativeCapability = jest.spyOn(HTMLMediaElement.prototype, "canPlayType").mockReturnValue("maybe");

    render(
      <Player
        channelId="chan-1"
        playback={{
          sessionId: "session-1",
          startedAt: new Date().toISOString(),
          protocol: "ll-hls",
          latencyMode: "low-latency",
          playbackUrl: "https://stream.example.test/live/channel/llhls.m3u8"
        }}
      />
    );

    await waitFor(() => {
      expect(mockHlsConstructor.loadSource).toHaveBeenCalledWith(
        "https://stream.example.test/live/channel/llhls.m3u8"
      );
    });
    expect(mockHlsConstructor).toHaveBeenCalledWith({ lowLatencyMode: true });
    expect(mockHlsConstructor.attachMedia).toHaveBeenCalledWith(expect.any(HTMLVideoElement));

    nativeCapability.mockRestore();
  });

  test("keeps live playback attached on metadata refresh and reconnects to a changed source", () => {
    mockHlsConstructor.supported = true;
    const source = {
      sessionId: "session-1",
      startedAt: new Date().toISOString(),
      protocol: "ll-hls",
      playbackUrl: "https://example.test/live.m3u8"
    };
    const { container, rerender } = render(<Player channelId="chan-1" playback={source} />);
    const video = container.querySelector("video");
    act(() => { video?.dispatchEvent(new Event("playing")); });
    rerender(<Player channelId="chan-1" playback={{ ...source, originUrl: "https://example.test/new.jpg" }} />);
    expect(mockHlsConstructor.destroy).not.toHaveBeenCalled();
    expect(mockHlsConstructor.attachMedia).toHaveBeenCalledTimes(1);
    expect(container.querySelector("video")).toBe(video);
    expect(video).toHaveAttribute("poster", "https://example.test/new.jpg");
    expect(screen.getByText("Live")).toBeVisible();

    rerender(<Player channelId="chan-1" playback={{ ...source, sessionId: "session-2" }} />);
    expect(mockHlsConstructor.destroy).toHaveBeenCalledTimes(1);
    const next = { ...source, sessionId: "session-2", playbackUrl: "https://example.test/alternate.m3u8" };
    rerender(<Player channelId="chan-1" playback={next} />);
    expect(mockHlsConstructor.loadSource).toHaveBeenLastCalledWith(next.playbackUrl);
    rerender(<Player channelId="chan-1" playback={{ ...next, latencyMode: "low-latency" }} />);
    expect(mockHlsConstructor).toHaveBeenLastCalledWith({ lowLatencyMode: true });
    expect(mockHlsConstructor.attachMedia).toHaveBeenCalledTimes(4);
  });

  test("retry reattaches the same source after the failed video has been removed", async () => {
    mockHlsConstructor.supported = true;
    const user = userEvent.setup();
    const onRetry = jest.fn();
    const source = { sessionId: "session-1", startedAt: new Date().toISOString(), playbackUrl: "https://example.test/live.m3u8" };
    const { container } = render(<Player channelId="chan-1" playback={source} onRetry={onRetry} />);
    jest.useFakeTimers();
    try {
      act(() => {
        container.querySelector("video")?.dispatchEvent(new Event("error"));
        jest.advanceTimersByTime(3500);
      });
    } finally {
      jest.useRealTimers();
    }
    expect(container.querySelector("video")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Retry playback" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
    expect(mockHlsConstructor.attachMedia).toHaveBeenCalledTimes(2);
    expect(mockHlsConstructor.attachMedia).toHaveBeenLastCalledWith(container.querySelector("video"));
  });

  test("delays stream unavailable to allow reconnect attempts", async () => {
    mockHlsConstructor.supported = true;
    jest.useFakeTimers();
    const { container } = render(
      <Player
        channelId="chan-1"
        playback={{
          sessionId: "session-1",
          startedAt: new Date().toISOString(),
          protocol: "hls",
          playbackUrl: "https://example.test/live.m3u8"
        }}
      />
    );

    const video = container.querySelector("video");
    expect(video).not.toBeNull();

    act(() => {
      video?.dispatchEvent(new Event("error"));
    });

    expect(screen.getByText("Reconnecting")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Stream unavailable" })).not.toBeInTheDocument();

    act(() => {
      jest.advanceTimersByTime(3500);
    });

    await waitFor(() => {
      expect(screen.getByRole("heading", { name: "Stream unavailable" })).toBeInTheDocument();
    });

    jest.useRealTimers();
  });
});
