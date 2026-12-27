import { buildAuthUser, guestAuthState, mockUseAuth, signedInAuthState } from "../test/auth";
import { mockRouter, setMockParams, setMockPathname, viewerApiMocks } from "../test/test-utils";
import userEvent from "@testing-library/user-event";
import { act, render, screen, waitFor } from "@testing-library/react";
import ChannelRoutePage from "../app/channels/[id]/page";

function ChannelPage({ params }: { params: { id: string } }) {
  setMockParams(params);
  return <ChannelRoutePage />;
}

jest.mock("../hooks/useAuth");

jest.mock("../components/Player", () => ({
  Player: ({ onRetry }: { onRetry?: () => void }) => (
    <div data-testid="player">
      {onRetry ? (
        <button type="button" onClick={onRetry}>
          Retry player playback
        </button>
      ) : null}
    </div>
  )
}));

const fetchChannelPlaybackMock = viewerApiMocks.fetchChannelPlayback;
const fetchChannelVodsMock = viewerApiMocks.fetchChannelVods;
const fetchChannelChatMock = viewerApiMocks.fetchChannelChat;
const sendChatMessageMock = viewerApiMocks.sendChatMessage;
const followChannelMock = viewerApiMocks.followChannel;
const unfollowChannelMock = viewerApiMocks.unfollowChannel;
const subscribeChannelMock = viewerApiMocks.subscribeChannel;
const unsubscribeChannelMock = viewerApiMocks.unsubscribeChannel;
const createTipMock = viewerApiMocks.createTip;

const basePlaybackResponse = {
  channel: {
    id: "chan-42",
    ownerId: "owner-42",
    title: "Deep Space Beats",
    category: "Music",
    tags: ["lofi", "ambient"],
    liveState: "live",
    currentSessionId: "session-1",
    createdAt: new Date("2023-10-20T10:00:00Z").toISOString(),
    updatedAt: new Date("2023-10-21T11:00:00Z").toISOString()
  },
  owner: {
    id: "owner-42",
    displayName: "DJ Nova"
  },
  profile: {
    bio: "Streaming vinyl sets from a solar-powered cabin.",
    avatarUrl: undefined,
    bannerUrl: undefined
  },
  live: true,
  follow: {
    followers: 10,
    following: false
  },
  donationAddresses: [
    { currency: "eth", address: "0xabc123", note: "Main" },
    { currency: "btc", address: "bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3t4" }
  ],
  subscription: {
    subscribers: 3,
    subscribed: false
  },
  playback: undefined,
  chat: {
    roomId: "room-1"
  }
};

const baseChatMessages = [
  {
    id: "msg-1",
    message: "Welcome to the stream!",
    sentAt: new Date("2023-10-21T12:00:00Z").toISOString(),
    user: {
      id: "owner-42",
      displayName: "DJ Nova",
      role: "host"
    }
  }
];

describe("ChannelPage", () => {
  beforeEach(() => {
    window.history.replaceState({}, "", "/channels/chan-42");
    setMockPathname("/channels/chan-42");
    jest.clearAllMocks();
    mockRouter.push.mockImplementation((href: string) => {
      window.history.pushState({}, "", href);
    });
    mockUseAuth.mockReturnValue(signedInAuthState());
    fetchChannelPlaybackMock.mockResolvedValue(basePlaybackResponse as any);
    fetchChannelVodsMock.mockResolvedValue({ channelId: "chan-42", items: [] } as any);
    fetchChannelChatMock.mockResolvedValue(baseChatMessages as any);
    sendChatMessageMock.mockResolvedValue({
      id: "msg-2",
      message: "Hello from viewer",
      sentAt: new Date("2023-10-21T12:05:00Z").toISOString(),
      user: {
        id: "viewer-1",
        displayName: "Viewer",
        role: "member"
      }
    } as any);
    followChannelMock.mockResolvedValue({ followers: 11, following: true } as any);
    unfollowChannelMock.mockResolvedValue({ followers: 10, following: false } as any);
    subscribeChannelMock.mockResolvedValue({ subscribers: 4, subscribed: true, tier: "Plus" } as any);
    unsubscribeChannelMock.mockResolvedValue({ subscribers: 3, subscribed: false } as any);
    createTipMock.mockResolvedValue({
      id: "tip-1",
      channelId: "chan-42",
      fromUserId: "viewer-1",
      amount: 5,
      currency: "ETH",
      provider: "viewer",
      reference: "txn-001",
      createdAt: new Date().toISOString()
    } as any);
  });

  test("shows recovery UI and retries playback fetch after failure", async () => {
    const user = userEvent.setup();
    mockUseAuth.mockReturnValue(guestAuthState());

    fetchChannelPlaybackMock.mockRejectedValueOnce(new Error("Network down"));
    fetchChannelPlaybackMock.mockResolvedValueOnce(basePlaybackResponse as any);

    render(<ChannelPage params={{ id: "chan-42" }} />);

    await waitFor(() => expect(fetchChannelPlaybackMock).toHaveBeenCalledWith("chan-42"));

    expect(
      await screen.findByRole("heading", { name: "We couldn't load this channel." })
    ).toBeInTheDocument();
    expect(
      screen.getByText(/Something went wrong while fetching playback details/i)
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Back to channels/i })).toHaveAttribute("href", "/browse");

    await act(async () => {
      await user.click(screen.getByRole("button", { name: "Try again" }));
    });

    await waitFor(() => expect(fetchChannelPlaybackMock).toHaveBeenCalledTimes(2));
    expect(await screen.findByRole("heading", { name: "Deep Space Beats" })).toBeInTheDocument();
  });

  test("renders playback details and supports follow, subscribe, and chat interactions", async () => {
    const user = userEvent.setup();
    mockUseAuth.mockReturnValue(signedInAuthState());

    render(<ChannelPage params={{ id: "chan-42" }} />);

    await waitFor(() => expect(fetchChannelPlaybackMock).toHaveBeenCalledWith("chan-42"));
    expect(await screen.findByRole("heading", { name: "Deep Space Beats" })).toBeInTheDocument();
    expect(screen.getByText(/streaming vinyl sets/i)).toBeInTheDocument();
    expect(await screen.findByText(/welcome to the stream/i)).toBeInTheDocument();

    const followButton = screen.getByRole("button", { name: /follow.+10 followers/i });
    await act(async () => {
      await user.click(followButton);
    });
    await waitFor(() => expect(followChannelMock).toHaveBeenCalledWith("chan-42"));
    expect(screen.getByRole("button", { name: /following.+11 followers/i })).toBeInTheDocument();
    expect(screen.getByText("11", { selector: "dd" })).toBeInTheDocument();

    const subscribeButton = screen.getByRole("button", { name: /subscribe/i });
    await act(async () => {
      await user.click(subscribeButton);
    });
    await waitFor(() => expect(subscribeChannelMock).toHaveBeenCalledWith("chan-42"));
    expect(screen.getByRole("button", { name: /subscribed.+plus/i })).toBeInTheDocument();
    expect(screen.getByText("4", { selector: "dd" })).toBeInTheDocument();

    const textarea = screen.getByRole("textbox", { name: /chat message/i });
    await act(async () => {
      await user.type(textarea, "Hello from viewer");
    });
    await act(async () => {
      await user.click(screen.getByRole("button", { name: "Send" }));
    });

    await waitFor(() =>
      expect(sendChatMessageMock).toHaveBeenCalledWith("chan-42", "viewer-1", "Hello from viewer")
    );
    expect(await screen.findByText("Hello from viewer")).toBeInTheDocument();
  });

  test("renders public schedule entries", async () => {
    const user = userEvent.setup();
    mockUseAuth.mockReturnValue(signedInAuthState());

    fetchChannelPlaybackMock.mockResolvedValueOnce({
      ...basePlaybackResponse,
      channel: {
        ...basePlaybackResponse.channel,
        schedule: [
          {
            id: "schedule-1",
            title: "Friday Night Runs",
            startsAt: "2026-06-05T20:00:00.000Z",
            durationMinutes: 90,
            description: "Community speedrun showcase",
            createdAt: "2026-03-21T00:00:00.000Z",
            updatedAt: "2026-03-21T00:10:00.000Z",
          },
        ],
      },
    } as any);

    render(<ChannelPage params={{ id: "chan-42" }} />);

    const scheduleTab = await screen.findByRole("tab", { name: "Schedule" });
    await act(async () => {
      await user.click(scheduleTab);
    });

    expect(screen.getByRole("tabpanel", { name: "Schedule" })).toBeVisible();
    expect(screen.getByRole("heading", { name: "Friday Night Runs" })).toBeInTheDocument();
    expect(screen.getByText("1 hr 30 min")).toBeInTheDocument();
    expect(screen.getByText("Community speedrun showcase")).toBeInTheDocument();
    expect(screen.queryByText(/hasn.t shared an upcoming schedule yet/i)).not.toBeInTheDocument();
  });

  test("refreshes follow and subscription state immediately after logging in", async () => {
    const authState = guestAuthState();

    const initialResponse = {
      ...basePlaybackResponse,
      follow: { followers: 10, following: false },
      subscription: { subscribers: 3, subscribed: false }
    };

    const loggedInResponse = {
      ...basePlaybackResponse,
      follow: { followers: 11, following: true },
      subscription: { subscribers: 4, subscribed: true, tier: "Plus" }
    };

    fetchChannelPlaybackMock.mockResolvedValueOnce(initialResponse as any);
    fetchChannelPlaybackMock.mockResolvedValueOnce(loggedInResponse as any);
    fetchChannelPlaybackMock.mockResolvedValue(loggedInResponse as any);

    mockUseAuth.mockImplementation(() => authState);

    const { rerender } = render(<ChannelPage params={{ id: "chan-42" }} />);

    await waitFor(() => expect(fetchChannelPlaybackMock).toHaveBeenCalledTimes(1));

    expect(await screen.findByRole("button", { name: /follow.+10 followers/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /subscribe/i })).toBeInTheDocument();

    await act(async () => {
      authState.user = signedInAuthState().user;
      rerender(<ChannelPage params={{ id: "chan-42" }} />);
    });

    await waitFor(() => expect(fetchChannelPlaybackMock).toHaveBeenCalledTimes(2));
    expect(fetchChannelPlaybackMock).toHaveBeenNthCalledWith(2, "chan-42");
    expect(screen.queryByText(/loading channel/i)).not.toBeInTheDocument();

    expect(
      await screen.findByRole("button", { name: /following.+11 followers/i })
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /subscribed.+plus/i })).toBeInTheDocument();
  });

  test("prompts authentication when the viewer is signed out", async () => {
    const user = userEvent.setup();
    mockUseAuth.mockReturnValue(guestAuthState());

    render(<ChannelPage params={{ id: "chan-42" }} />);

    await waitFor(() => expect(fetchChannelPlaybackMock).toHaveBeenCalled());
    const followButton = await screen.findByRole("button", { name: /follow.+10 followers/i });

    await act(async () => {
      await user.click(followButton);
    });

    expect(followChannelMock).not.toHaveBeenCalled();
    expect(await screen.findByText(/redirecting to sign in/i)).toBeInTheDocument();

    const subscribeButton = screen.getByRole("button", { name: /subscribe/i });
    await act(async () => {
      await user.click(subscribeButton);
    });

    expect(subscribeChannelMock).not.toHaveBeenCalled();
    expect(await screen.findByText(/redirecting to sign in/i)).toBeInTheDocument();

    expect(await screen.findByRole("button", { name: /sign in to chat/i })).toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: /chat message/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("form", { name: "Send a chat message" })).not.toBeInTheDocument();

    const tipButton = screen.getByRole("button", { name: /record a tip/i });
    await act(async () => {
      await user.click(tipButton);
    });
    expect(await screen.findByText(/sign in from the header to record a tip/i)).toBeInTheDocument();
    expect(createTipMock).not.toHaveBeenCalled();
  });

  test("hides previous channel actions while loading the next channel", async () => {
    mockUseAuth.mockReturnValue(signedInAuthState());

    const firstChannelPlayback = {
      ...basePlaybackResponse,
      follow: { followers: 10, following: false },
      subscription: { subscribers: 3, subscribed: false }
    };

    const secondChannelPlayback = {
      ...basePlaybackResponse,
      channel: {
        ...basePlaybackResponse.channel,
        id: "chan-84",
        ownerId: "owner-84",
        title: "Cosmic Coding"
      },
      owner: { id: "owner-84", displayName: "Coder" },
      follow: { followers: 18, following: false },
      subscription: { subscribers: 6, subscribed: false },
      chat: { roomId: "room-84" }
    };

    let resolveSecondPlayback: ((value: any) => void) | undefined;
    const secondPlaybackPromise = new Promise<any>((resolve) => {
      resolveSecondPlayback = resolve;
    });

    fetchChannelPlaybackMock.mockImplementation((channelId: string) => {
      if (channelId === "chan-42") {
        return Promise.resolve(firstChannelPlayback as any);
      }
      if (channelId === "chan-84") {
        return secondPlaybackPromise;
      }
      return Promise.reject(new Error(`Unexpected channel ${channelId}`));
    });

    fetchChannelVodsMock.mockImplementation((channelId: string) => {
      return Promise.resolve({ channelId, items: [] } as any);
    });

    const { rerender } = render(<ChannelPage params={{ id: "chan-42" }} />);

    expect(await screen.findByRole("button", { name: /follow.+10 followers/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /subscribe/i })).toBeInTheDocument();

    await act(async () => {
      window.history.replaceState({}, "", "/channels/chan-84");
      setMockPathname("/channels/chan-84");
      rerender(<ChannelPage params={{ id: "chan-84" }} />);
    });

    await waitFor(() => expect(fetchChannelPlaybackMock).toHaveBeenCalledWith("chan-84"));

    await waitFor(() => {
      expect(screen.queryByRole("button", { name: /follow/i })).not.toBeInTheDocument();
      expect(screen.queryByRole("button", { name: /subscribe/i })).not.toBeInTheDocument();
      expect(screen.queryByTestId("player")).not.toBeInTheDocument();
    });

    expect(screen.getByText(/loading channel/i)).toBeInTheDocument();

    await act(async () => {
      resolveSecondPlayback?.(secondChannelPlayback as any);
    });

    expect(await screen.findByRole("button", { name: /follow.+18 followers/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /subscribe/i })).toBeInTheDocument();
    expect(await screen.findByTestId("player")).toBeInTheDocument();
  });

  test("shows VOD loading state before resolving to an empty gallery", async () => {
    const user = userEvent.setup();
    mockUseAuth.mockReturnValue(signedInAuthState());

    let resolveVods: ((value: any) => void) | undefined;
    fetchChannelVodsMock.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveVods = resolve;
        })
    );

    render(<ChannelPage params={{ id: "chan-42" }} />);

    const videosTab = await screen.findByRole("tab", { name: "Videos" });
    await act(async () => {
      await user.click(videosTab);
    });

    expect(await screen.findByText(/loading past broadcasts/i)).toBeInTheDocument();

    await act(async () => {
      resolveVods?.({ channelId: "chan-42", items: [] } as any);
    });

    expect(await screen.findByText(/no past broadcasts yet/i)).toBeInTheDocument();
    expect(screen.queryByText(/loading past broadcasts/i)).not.toBeInTheDocument();
  });

  test("surfaces replay access when the channel is offline", async () => {
    const user = userEvent.setup();
    mockUseAuth.mockReturnValue(signedInAuthState());

    fetchChannelPlaybackMock.mockResolvedValueOnce({
      ...basePlaybackResponse,
      live: false,
      channel: {
        ...basePlaybackResponse.channel,
        liveState: "offline",
        currentSessionId: undefined,
      },
      playback: undefined,
    } as any);
    fetchChannelVodsMock.mockResolvedValueOnce({
      channelId: "chan-42",
      items: [
        {
          id: "vod-1",
          title: "Deep Space Beats - Late Night Replay",
          durationSeconds: 3720,
          publishedAt: new Date("2023-10-22T02:00:00Z").toISOString(),
          playbackUrl: "https://cdn.example.com/vods/1.m3u8",
        },
      ],
    } as any);

    render(<ChannelPage params={{ id: "chan-42" }} />);

    await waitFor(() => expect(fetchChannelPlaybackMock).toHaveBeenCalledWith("chan-42"));
    await waitFor(() => expect(fetchChannelVodsMock).toHaveBeenCalledWith("chan-42"));

    expect(
      await screen.findByRole("heading", { name: /latest replay available/i }),
    ).toBeInTheDocument();
    expect(screen.getAllByText(/late night replay/i).length).toBeGreaterThan(0);

    await act(async () => {
      await user.click(screen.getByRole("button", { name: /open videos tab/i }));
    });

    expect(mockRouter.push).toHaveBeenCalledWith("/channels/chan-42?tab=videos", { scroll: false });
    expect(screen.getByRole("tab", { name: "Videos" })).toHaveAttribute("aria-selected", "true");
  });

  test("surfaces one offline action area when no replays are available", async () => {
    const user = userEvent.setup();
    mockUseAuth.mockReturnValue(signedInAuthState());

    fetchChannelPlaybackMock.mockResolvedValueOnce({
      ...basePlaybackResponse,
      live: false,
      channel: {
        ...basePlaybackResponse.channel,
        liveState: "offline",
        currentSessionId: undefined,
      },
      playback: undefined,
    } as any);
    fetchChannelPlaybackMock.mockResolvedValueOnce(basePlaybackResponse as any);
    fetchChannelVodsMock.mockResolvedValueOnce({ channelId: "chan-42", items: [] } as any);

    render(<ChannelPage params={{ id: "chan-42" }} />);

    expect(await screen.findByRole("heading", { name: "Channel offline" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Retry player playback" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /open videos tab/i })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: /browse live channels/i })).toHaveAttribute("href", "/browse");

    await act(async () => {
      await user.click(screen.getByRole("button", { name: /check live status/i }));
    });

    await waitFor(() => expect(fetchChannelPlaybackMock).toHaveBeenCalledTimes(2));
  });

  test("surfaces schedule as the primary offline action when no replay is ready", async () => {
    const user = userEvent.setup();
    mockUseAuth.mockReturnValue(signedInAuthState());

    fetchChannelPlaybackMock.mockResolvedValueOnce({
      ...basePlaybackResponse,
      live: false,
      channel: {
        ...basePlaybackResponse.channel,
        liveState: "offline",
        currentSessionId: undefined,
        schedule: [
          {
            id: "schedule-1",
            title: "Friday Night Runs",
            startsAt: "2026-06-05T20:00:00.000Z",
            durationMinutes: 90,
            description: "Community speedrun showcase",
            createdAt: "2026-03-21T00:00:00.000Z",
            updatedAt: "2026-03-21T00:10:00.000Z",
          },
        ],
      },
      playback: undefined,
    } as any);
    fetchChannelVodsMock.mockResolvedValueOnce({ channelId: "chan-42", items: [] } as any);

    render(<ChannelPage params={{ id: "chan-42" }} />);

    expect(
      await screen.findByRole("heading", { name: "Next stream scheduled" }),
    ).toBeInTheDocument();

    await act(async () => {
      await user.click(screen.getByRole("button", { name: /view schedule/i }));
    });

    expect(mockRouter.push).toHaveBeenCalledWith("/channels/chan-42?tab=schedule", { scroll: false });
    expect(screen.getByRole("tab", { name: "Schedule" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("heading", { name: "Friday Night Runs" })).toBeInTheDocument();
  });

  test("surfaces compact owner tools from the public channel page", async () => {
    mockUseAuth.mockReturnValue(
      signedInAuthState(
        buildAuthUser({ id: "owner-42", displayName: "DJ Nova", email: "nova@example.com" })
      )
    );

    render(<ChannelPage params={{ id: "chan-42" }} />);

    await waitFor(() => expect(fetchChannelPlaybackMock).toHaveBeenCalledWith("chan-42"));

    expect(await screen.findByRole("heading", { name: "Manage this channel" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Public preview" })).toHaveAttribute("href", "/channels/chan-42");
    expect(screen.getByRole("link", { name: "Go live" })).toHaveAttribute("href", "/creator/live/chan-42");
    expect(screen.getByRole("link", { name: "Uploads" })).toHaveAttribute("href", "/creator/uploads/chan-42");
    expect(screen.getByRole("link", { name: "Schedule" })).toHaveAttribute("href", "/creator/live/chan-42#channel-schedule");
    expect(screen.getByRole("link", { name: "Share link" })).toHaveAttribute("href", "/creator/live/chan-42#channel-share");
  });

  test("keeps owner tools hidden for creators who do not own the channel", async () => {
    mockUseAuth.mockReturnValue(
      signedInAuthState(
        buildAuthUser({ id: "creator-99", displayName: "Other Creator", email: "other@example.com", roles: ["creator"] })
      )
    );

    render(<ChannelPage params={{ id: "chan-42" }} />);

    await waitFor(() => expect(fetchChannelPlaybackMock).toHaveBeenCalledWith("chan-42"));

    expect(screen.queryByRole("heading", { name: "Manage this channel" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Go live" })).not.toBeInTheDocument();
  });

  test("surfaces VOD loading errors", async () => {
    const user = userEvent.setup();
    mockUseAuth.mockReturnValue(signedInAuthState());

    fetchChannelVodsMock.mockRejectedValueOnce(new Error("VODs temporarily offline"));

    render(<ChannelPage params={{ id: "chan-42" }} />);

    const videosTab = await screen.findByRole("tab", { name: "Videos" });
    await act(async () => {
      await user.click(videosTab);
    });

    await waitFor(() => expect(fetchChannelVodsMock).toHaveBeenCalledWith("chan-42"));

    expect(await screen.findByText(/couldn\'t load past broadcasts right now/i)).toBeInTheDocument();
    expect(screen.getByText(/VODs temporarily offline/i)).toBeInTheDocument();

    await act(async () => {
      await user.click(screen.getByRole("button", { name: /try again/i }));
    });

    await waitFor(() => expect(fetchChannelVodsMock).toHaveBeenCalledTimes(2));
    expect(await screen.findByText(/no past broadcasts yet/i)).toBeInTheDocument();
    expect(screen.queryByText(/couldn\'t load past broadcasts right now/i)).not.toBeInTheDocument();
    await waitFor(() =>
      expect(screen.queryByText(/loading past broadcasts/i)).not.toBeInTheDocument()
    );
  });



  test("supports roving-focus keyboard navigation across tabs", async () => {
    const user = userEvent.setup();
    mockUseAuth.mockReturnValue(signedInAuthState());

    render(<ChannelPage params={{ id: "chan-42" }} />);

    const aboutTab = await screen.findByRole("tab", { name: "About" });
    const scheduleTab = screen.getByRole("tab", { name: "Schedule" });
    const videosTab = screen.getByRole("tab", { name: "Videos" });

    expect(aboutTab).toHaveAttribute("tabindex", "0");
    expect(scheduleTab).toHaveAttribute("tabindex", "-1");
    expect(videosTab).toHaveAttribute("tabindex", "-1");

    aboutTab.focus();
    await act(async () => {
      await user.keyboard("{ArrowRight}");
    });

    expect(scheduleTab).toHaveFocus();
    expect(scheduleTab).toHaveAttribute("aria-selected", "true");
    expect(scheduleTab).toHaveAttribute("tabindex", "0");
    expect(screen.getByRole("tabpanel", { name: "Schedule" })).toBeVisible();
    expect(document.getElementById("channel-tab-about")).toHaveAttribute("hidden");

    await act(async () => {
      await user.keyboard("{End}");
    });
    expect(videosTab).toHaveFocus();
    expect(videosTab).toHaveAttribute("aria-selected", "true");
    expect(videosTab).toHaveAttribute("tabindex", "0");
    expect(screen.getByRole("tabpanel", { name: "Videos" })).toBeVisible();

    await act(async () => {
      await user.keyboard("{Home}");
    });
    expect(aboutTab).toHaveFocus();
    expect(aboutTab).toHaveAttribute("aria-selected", "true");
    expect(aboutTab).toHaveAttribute("tabindex", "0");
    expect(screen.getByRole("tabpanel", { name: "About" })).toBeVisible();

    await act(async () => {
      await user.keyboard("{ArrowLeft}");
    });
    expect(videosTab).toHaveFocus();
    expect(videosTab).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tabpanel", { name: "Videos" })).toBeVisible();
  });

  test("loads with a deep-linked tab from query params", async () => {
    window.history.replaceState({}, "", "/channels/chan-42?tab=videos");
    mockUseAuth.mockReturnValue(signedInAuthState());

    render(<ChannelPage params={{ id: "chan-42" }} />);

    const videosTab = await screen.findByRole("tab", { name: "Videos" });
    expect(videosTab).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tabpanel", { name: "Videos" })).toBeVisible();
  });

  test("updates URL query state when switching tabs", async () => {
    const user = userEvent.setup();
    mockUseAuth.mockReturnValue(signedInAuthState());

    render(<ChannelPage params={{ id: "chan-42" }} />);

    await screen.findByRole("tab", { name: "About" });

    await act(async () => {
      await user.click(screen.getByRole("tab", { name: "Videos" }));
    });

    expect(mockRouter.push).toHaveBeenCalledWith("/channels/chan-42?tab=videos", { scroll: false });
    expect(window.location.search).toBe("?tab=videos");
  });

  test("restores prior tab on browser navigation", async () => {
    const user = userEvent.setup();
    mockUseAuth.mockReturnValue(signedInAuthState());

    render(<ChannelPage params={{ id: "chan-42" }} />);

    const aboutTab = await screen.findByRole("tab", { name: "About" });
    expect(aboutTab).toHaveAttribute("aria-selected", "true");

    await act(async () => {
      await user.click(screen.getByRole("tab", { name: "Videos" }));
    });
    expect(screen.getByRole("tab", { name: "Videos" })).toHaveAttribute("aria-selected", "true");

    await act(async () => {
      window.history.back();
      window.dispatchEvent(new PopStateEvent("popstate"));
    });

    await waitFor(() => {
      expect(screen.getByRole("tab", { name: "About" })).toHaveAttribute("aria-selected", "true");
    });
    expect(screen.getByRole("tabpanel", { name: "About" })).toBeVisible();
  });

  test("fetches VODs only after opening Videos and avoids refetch on tab toggles", async () => {
    const user = userEvent.setup();
    mockUseAuth.mockReturnValue(signedInAuthState());

    render(<ChannelPage params={{ id: "chan-42" }} />);

    await waitFor(() => expect(fetchChannelPlaybackMock).toHaveBeenCalledWith("chan-42"));
    expect(fetchChannelVodsMock).not.toHaveBeenCalled();

    await act(async () => {
      await user.click(screen.getByRole("tab", { name: "Videos" }));
    });

    await waitFor(() => expect(fetchChannelVodsMock).toHaveBeenCalledTimes(1));
    expect(fetchChannelVodsMock).toHaveBeenCalledWith("chan-42");

    await act(async () => {
      await user.click(screen.getByRole("tab", { name: "About" }));
    });
    await waitFor(() => {
      expect(screen.getByRole("tab", { name: "About" })).toHaveAttribute("aria-selected", "true");
    });

    await act(async () => {
      await user.click(screen.getByRole("tab", { name: "Videos" }));
    });

    expect(fetchChannelVodsMock).toHaveBeenCalledTimes(1);
  });

  test("resets Videos-tab fetch gating when channel id changes", async () => {
    const user = userEvent.setup();
    mockUseAuth.mockReturnValue(signedInAuthState());

    const { rerender } = render(<ChannelPage params={{ id: "chan-42" }} />);

    await waitFor(() => expect(fetchChannelPlaybackMock).toHaveBeenCalledWith("chan-42"));

    await act(async () => {
      await user.click(screen.getByRole("tab", { name: "Videos" }));
    });
    await waitFor(() => expect(fetchChannelVodsMock).toHaveBeenCalledTimes(1));
    expect(fetchChannelVodsMock).toHaveBeenNthCalledWith(1, "chan-42");

    await act(async () => {
      window.history.replaceState({}, "", "/channels/chan-84");
      setMockPathname("/channels/chan-84");
      rerender(<ChannelPage params={{ id: "chan-84" }} />);
    });

    await waitFor(() => expect(fetchChannelPlaybackMock).toHaveBeenCalledWith("chan-84"));
    expect(fetchChannelVodsMock).toHaveBeenCalledTimes(1);
    await waitFor(() => {
      expect(screen.getByRole("tab", { name: "About" })).toHaveAttribute("aria-selected", "true");
    });

    await act(async () => {
      await user.click(screen.getByRole("tab", { name: "Videos" }));
    });

    await waitFor(() => expect(fetchChannelVodsMock).toHaveBeenCalledTimes(2));
    expect(fetchChannelVodsMock).toHaveBeenNthCalledWith(2, "chan-84");
  });

  test("keeps the active tab during background playback refreshes", async () => {
    jest.useFakeTimers();
    const user = userEvent.setup({ advanceTimers: jest.advanceTimersByTime });
    mockUseAuth.mockReturnValue(signedInAuthState());

    fetchChannelPlaybackMock.mockResolvedValueOnce(basePlaybackResponse as any);
    fetchChannelPlaybackMock.mockResolvedValueOnce({
      ...basePlaybackResponse,
      viewerCount: 99,
    } as any);

    try {
      render(<ChannelPage params={{ id: "chan-42" }} />);

      const videosTab = await screen.findByRole("tab", { name: "Videos" });
      await act(async () => {
        await user.click(videosTab);
      });

      expect(screen.getByRole("tab", { name: "Videos" })).toHaveAttribute("aria-selected", "true");

      await act(async () => {
        jest.advanceTimersByTime(30000);
      });

      await waitFor(() => expect(fetchChannelPlaybackMock).toHaveBeenCalledTimes(2));
      expect(screen.getByRole("tab", { name: "Videos" })).toHaveAttribute("aria-selected", "true");
      expect(screen.getByRole("tabpanel", { name: "Videos" })).toBeVisible();
    } finally {
      jest.useRealTimers();
    }
  });
});
