import { guestAuthState, mockAnonymousUser, mockUseAuth, resetRouterMocks, viewerApiMocks } from "../test/test-utils";
import userEvent from "@testing-library/user-event";
import { render, screen, waitFor, within } from "@testing-library/react";
import DirectoryPage from "../app/page";
import { DirectoryDataBoundary, DirectoryPageShell } from "../app/directory-page-shell";
import { directoryInputMatrix } from "../test/directory-input-matrix";
import { normalizeDirectoryQuery } from "../lib/directory-state";

const fetchDirectoryMock = viewerApiMocks.fetchDirectory;
const searchDirectoryMock = viewerApiMocks.searchDirectory;
const fetchFeaturedChannelsMock = viewerApiMocks.fetchFeaturedChannels;
const fetchFollowingChannelsMock = viewerApiMocks.fetchFollowingChannels;
const fetchLiveNowChannelsMock = viewerApiMocks.fetchLiveNowChannels;
const fetchRecommendedChannelsMock = viewerApiMocks.fetchRecommendedChannels;
const fetchTopCategoriesMock = viewerApiMocks.fetchTopCategories;
const fetchTrendingChannelsMock = viewerApiMocks.fetchTrendingChannels;

const baseDirectoryResponse = {
  channels: [
    {
      channel: {
        id: "chan-1",
        ownerId: "owner-1",
        title: "Deep Space Beats",
        category: "Music",
        tags: ["lofi", "ambient"],
        liveState: "offline",
        currentSessionId: "session-1",
        createdAt: new Date("2023-10-20T10:00:00Z").toISOString(),
        updatedAt: new Date("2023-10-21T11:00:00Z").toISOString()
      },
      owner: {
        id: "owner-1",
        displayName: "DJ Nova"
      },
      profile: {
        bio: "Streaming vinyl sets from a solar-powered cabin.",
        avatarUrl: undefined,
        bannerUrl: undefined
      },
      live: false,
      followerCount: 12
    }
  ],
  generatedAt: new Date("2023-10-21T11:00:00Z").toISOString()
};

const searchDirectoryResponse = {
  channels: [
    {
      channel: {
        id: "chan-2",
        ownerId: "owner-2",
        title: "Retro Speedruns",
        category: "Gaming",
        tags: ["speedrun", "retro"],
        liveState: "live",
        currentSessionId: "session-2",
        createdAt: new Date("2023-10-18T18:00:00Z").toISOString(),
        updatedAt: new Date("2023-10-21T12:30:00Z").toISOString()
      },
      owner: {
        id: "owner-2",
        displayName: "PixelPro"
      },
      profile: {
        bio: "Tool-assisted runs from the golden age of consoles.",
        avatarUrl: undefined,
        bannerUrl: undefined
      },
      live: true,
      followerCount: 8
    }
  ],
  generatedAt: new Date("2023-10-21T12:30:00Z").toISOString()
};

describe("DirectoryPage", () => {
  const renderResolvedDirectoryPage = async (query?: string) => {
    const normalizedQuery = normalizeDirectoryQuery(query ?? "");
    const boundary = await DirectoryDataBoundary({ query: normalizedQuery });
    return render(<DirectoryPageShell query={normalizedQuery}>{boundary}</DirectoryPageShell>);
  };

  beforeEach(() => {
    jest.clearAllMocks();
    resetRouterMocks();
    window.history.replaceState({}, "", "/");
    mockAnonymousUser();
    const sliceResponse = {
      channels: [],
      generatedAt: new Date("2023-10-21T11:00:00Z").toISOString(),
    } as any;
    const categoryResponse = {
      categories: [],
      generatedAt: new Date("2023-10-21T11:00:00Z").toISOString(),
    } as any;
    fetchFeaturedChannelsMock.mockResolvedValue(sliceResponse);
    fetchFollowingChannelsMock.mockResolvedValue(sliceResponse);
    fetchLiveNowChannelsMock.mockResolvedValue(sliceResponse);
    fetchRecommendedChannelsMock.mockResolvedValue(sliceResponse);
    fetchTrendingChannelsMock.mockResolvedValue(sliceResponse);
    fetchTopCategoriesMock.mockResolvedValue(categoryResponse);
  });

  test("loads directory entries and renders channel cards", async () => {
    fetchDirectoryMock.mockResolvedValueOnce(baseDirectoryResponse as any);

    await renderResolvedDirectoryPage();

    await waitFor(() => expect(fetchDirectoryMock).toHaveBeenCalledTimes(1));
    expect(await screen.findByRole("heading", { level: 1, name: /browse channels/i })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /browse channels/i })).toHaveAttribute("href", "#directory");
    expect(screen.getByRole("link", { name: /go live/i })).toHaveAttribute("href", "/creator/getting-started");
    expect(screen.queryByRole("navigation", { name: /popular topics and quick actions/i })).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 2, name: /channel directory/i })).toBeInTheDocument();

    const heading = await screen.findByRole("heading", { level: 3, name: "Deep Space Beats" });
    const card = heading.closest("article");
    expect(card).toBeTruthy();
    const withinCard = within(card!);
    expect(withinCard.getByText(/dj nova/i)).toBeInTheDocument();
    expect(withinCard.getByText(/followers:\s*12/i)).toBeInTheDocument();
    expect(withinCard.getAllByText(/^12 followers$/i)).toHaveLength(2);
    expect(withinCard.queryByText(/12 viewers/i)).not.toBeInTheDocument();
  });

  test("shows the first live channel without a featured pick, once per row", async () => {
    fetchDirectoryMock.mockResolvedValueOnce(searchDirectoryResponse as any);
    fetchLiveNowChannelsMock.mockResolvedValueOnce(searchDirectoryResponse as any);
    fetchFeaturedChannelsMock.mockResolvedValueOnce(baseDirectoryResponse as any);
    await renderResolvedDirectoryPage();

    expect(screen.getByRole("link", { name: "Watch live" })).toHaveAttribute("href", "/channels/chan-2");
    expect(screen.getByRole("heading", { level: 2, name: "Retro Speedruns" })).toBeInTheDocument();
    expect(screen.getByRole("status", { name: /network status/i })).toHaveTextContent(/live\s*1/i);
    expect(screen.queryByText(/awaiting first broadcast/i)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /autoplay/i })).not.toBeInTheDocument();
  });

  test("keeps a working channel visible on a partial failure", async () => {
    fetchDirectoryMock.mockResolvedValueOnce(searchDirectoryResponse as any);
    fetchLiveNowChannelsMock.mockRejectedValueOnce(new Error("unavailable"));
    await renderResolvedDirectoryPage();
    expect(screen.getByRole("link", { name: "Watch live" })).toHaveAttribute("href", "/channels/chan-2");
    expect(screen.getByRole("alert")).toHaveTextContent(/refresh the live list/i);
  });

  test("preserves the query on retry and never calls a failed request a new install", async () => {
    searchDirectoryMock.mockRejectedValueOnce(new Error("Gateway timeout"));
    fetchLiveNowChannelsMock.mockRejectedValueOnce(new Error("unavailable"));
    await renderResolvedDirectoryPage("jazz & blues");
    expect(screen.getByRole("link", { name: "Try again" })).toHaveAttribute("href", "/?q=jazz%20%26%20blues");
    expect(screen.queryByText(/first stream/i)).not.toBeInTheDocument();
  });

  test("offers to clear an empty search", async () => {
    searchDirectoryMock.mockResolvedValueOnce({ ...baseDirectoryResponse, channels: [] } as any);
    await renderResolvedDirectoryPage("no match");
    expect(screen.getByRole("link", { name: "Clear search" })).toHaveAttribute("href", "/");
    expect(screen.queryByText(/first stream/i)).not.toBeInTheDocument();
  });

  test("gives a fresh install a single setup path", async () => {
    fetchDirectoryMock.mockResolvedValueOnce({
      channels: [],
      generatedAt: new Date("2023-10-21T11:00:00Z").toISOString(),
    } as any);

    await renderResolvedDirectoryPage();

    expect(await screen.findByRole("heading", { level: 1, name: /start the first stream/i })).toBeInTheDocument();
    const networkStatus = screen.getByRole("status", { name: /bitriver network status/i });
    expect(networkStatus).toHaveTextContent(/ready/i);
    expect(networkStatus).toHaveTextContent(/live\s*0/i);
    expect(networkStatus).toHaveTextContent(/channels\s*0/i);
    expect(screen.getByRole("link", { name: "Start streaming" })).toHaveAttribute("href", "/creator/getting-started");
    expect(screen.queryByRole("link", { name: "Go live" })).not.toBeInTheDocument();
    expect(screen.getByText(/private stream key/i)).toBeInTheDocument();
  });

  test("performs a search and swaps the directory results", async () => {
    fetchDirectoryMock.mockResolvedValueOnce(baseDirectoryResponse as any);
    searchDirectoryMock.mockResolvedValueOnce(searchDirectoryResponse as any);
    const user = userEvent.setup();

    const { rerender } = await renderResolvedDirectoryPage();

    await screen.findByRole("heading", { level: 3, name: "Deep Space Beats" });

    await user.clear(screen.getByRole("searchbox", { name: /search channels/i }));
    await user.type(screen.getByRole("searchbox", { name: /search channels/i }), "retro");
    await user.click(screen.getByRole("button", { name: /search/i }));

    const searchBoundary = await DirectoryDataBoundary({ query: "retro" });
    rerender(<DirectoryPageShell query="retro">{searchBoundary}</DirectoryPageShell>);

    await waitFor(() => {
      expect(searchDirectoryMock).toHaveBeenCalledWith("retro");
    });

    expect(await screen.findByText("Retro Speedruns")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { level: 3, name: "Deep Space Beats" })).not.toBeInTheDocument();
  });

  test("clearing search returns to the default directory route", async () => {
    searchDirectoryMock.mockResolvedValueOnce(searchDirectoryResponse as any);
    const user = userEvent.setup();
    window.history.replaceState({}, "", "/?q=retro");

    await renderResolvedDirectoryPage("retro");

    const clearButton = await screen.findByRole("button", { name: /clear/i });
    await user.click(clearButton);

    expect(window.location.pathname).toBe("/");
    expect(window.location.search).toBe("");
  });


  test.each(directoryInputMatrix)("applies shared directory loading behavior for $label", async ({ query, normalized, mode, errorMessage }) => {
    if (mode === "search") {
      searchDirectoryMock.mockResolvedValueOnce(searchDirectoryResponse as any);
    } else if (mode === "error") {
      searchDirectoryMock.mockRejectedValueOnce(new Error(errorMessage));
    } else {
      fetchDirectoryMock.mockResolvedValueOnce(baseDirectoryResponse as any);
    }

    await renderResolvedDirectoryPage(query);

    if (mode === "search") {
      await waitFor(() => expect(searchDirectoryMock).toHaveBeenCalledWith(normalized));
      expect(await screen.findByText("Retro Speedruns")).toBeInTheDocument();
      expect(fetchDirectoryMock).not.toHaveBeenCalled();
      return;
    }

    if (mode === "error") {
      await waitFor(() => expect(searchDirectoryMock).toHaveBeenCalledWith(normalized));
      expect(await screen.findByRole("alert")).toHaveTextContent(errorMessage);
      return;
    }

    await waitFor(() => expect(fetchDirectoryMock).toHaveBeenCalledTimes(1));
    expect(await screen.findByText("Deep Space Beats")).toBeInTheDocument();
    expect(searchDirectoryMock).not.toHaveBeenCalled();
  });

  test("gracefully handles directory loading errors", async () => {
    fetchDirectoryMock.mockRejectedValueOnce(new Error("Gateway timeout"));

    await renderResolvedDirectoryPage();

    await waitFor(() => expect(fetchDirectoryMock).toHaveBeenCalled());
    expect(screen.getByRole("alert")).toHaveTextContent("Directory unavailable");
  });

  test("keeps the streamlined homepage focused on discovery when follows are empty", async () => {
    fetchDirectoryMock.mockResolvedValueOnce(baseDirectoryResponse as any);

    await renderResolvedDirectoryPage();

    expect(await screen.findByRole("heading", { level: 2, name: /channel directory/i })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { level: 2, name: /live channels we think you'll like/i })).not.toBeInTheDocument();
    expect(screen.queryByText(/create an account, follow channels, and launch your own stream/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/sign in to see channels you follow/i)).not.toBeInTheDocument();
  });

  test("keeps discovery available when following data is unauthenticated", async () => {
    fetchDirectoryMock.mockResolvedValueOnce(baseDirectoryResponse as any);
    fetchFollowingChannelsMock.mockRejectedValueOnce(new Error("unauthorized"));

    await renderResolvedDirectoryPage();

    expect(await screen.findByRole("heading", { level: 1, name: /browse channels/i })).toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: /create account/i })[0]).toHaveAttribute("href", "/?auth=signup");
    expect(screen.queryByText(/sign in to see channels you follow/i)).not.toBeInTheDocument();
  });

  test("guest create account actions open the signup flow instead of silently navigating", async () => {
    fetchDirectoryMock.mockResolvedValueOnce(baseDirectoryResponse as any);
    fetchFollowingChannelsMock.mockRejectedValueOnce(new Error("unauthorized"));
    const signUp = jest.fn().mockResolvedValue(undefined);
    mockUseAuth.mockReturnValue({
      ...guestAuthState(),
      signUp,
    });
    const user = userEvent.setup();

    await renderResolvedDirectoryPage();

    const createAccount = (await screen.findAllByRole("link", { name: /create account/i }))[0];
    await user.click(createAccount);

    await waitFor(() => expect(signUp).toHaveBeenCalledWith(undefined));
  });

  test("keeps DirectoryPage lightweight and normalizes query before passing to shell", async () => {
    const page = await DirectoryPage({ searchParams: Promise.resolve({ q: "   retro   " }) });

    expect(page.type).toBe(DirectoryPageShell);
    expect(page.props.query).toBe("retro");
  });

  test("shows suspense fallback content while boundary content is pending", async () => {
    const never = new Promise<never>(() => undefined);

    function PendingBoundary() {
      throw never;
    }

    render(
      <DirectoryPageShell query="retro">
        <PendingBoundary />
      </DirectoryPageShell>
    );

    expect(screen.getAllByText(/loading channels/i).length).toBeGreaterThan(0);
  });
});
