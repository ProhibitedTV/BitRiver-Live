import { mockAnonymousUser, mockAuthenticatedUser, renderWithProviders, viewerApiMocks } from "../test/test-utils";
import userEvent from "@testing-library/user-event";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import ProfilePage from "../app/profile/page";

jest.mock("../hooks/useAuth");

const fetchProfileMock = viewerApiMocks.fetchProfile;
const updateProfileMock = viewerApiMocks.updateProfile;

const flushMicrotasks = async () => {
  await Promise.resolve();
  await Promise.resolve();
};

const submitProfileForm = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.click(screen.getByRole("button", { name: /save profile/i }));
  await flushMicrotasks();
};

const profileFixture = {
  userId: "viewer-1",
  displayName: "Viewer One",
  bio: "Streaming sci-fi strategy games.",
  avatarUrl: "https://cdn.example.com/avatar.png",
  bannerUrl: "https://cdn.example.com/banner.jpg",
  featuredChannelId: undefined,
  topFriends: [],
  donationAddresses: [],
  channels: [],
  liveChannels: [],
  createdAt: new Date("2023-10-21T11:00:00Z").toISOString(),
  updatedAt: new Date("2023-10-21T12:00:00Z").toISOString(),
};

describe("ProfilePage", () => {
  beforeEach(() => {
    jest.clearAllMocks();
    fetchProfileMock.mockResolvedValue(profileFixture as any);
    updateProfileMock.mockImplementation(async () => {
      await Promise.resolve();
      return profileFixture as any;
    });
  });

  test("prompts unauthenticated viewers to sign in", () => {
    mockAnonymousUser();

    renderWithProviders(<ProfilePage />);

    expect(screen.getByRole("heading", { level: 2, name: /sign in to manage your profile/i })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /sign in/i })).toBeInTheDocument();
  });

  test("loads the current profile and pre-fills the form", async () => {
    mockAuthenticatedUser({ id: "viewer-1", displayName: "Viewer One", email: "viewer@example.com" });

    renderWithProviders(<ProfilePage />);

    await waitFor(() => expect(fetchProfileMock).toHaveBeenCalledWith("viewer-1"));

    expect(screen.getByDisplayValue("Viewer One")).toBeInTheDocument();
    expect(screen.getByDisplayValue("viewer@example.com")).toBeInTheDocument();
    expect(screen.getByDisplayValue(profileFixture.avatarUrl)).toBeInTheDocument();
    expect(screen.getByDisplayValue(profileFixture.bannerUrl)).toBeInTheDocument();
    expect(screen.getByDisplayValue(/sci-fi strategy games/i)).toBeInTheDocument();
    expect(screen.getByRole("img", { name: /profile avatar/i })).toHaveAttribute("src", profileFixture.avatarUrl);
  });

  test("validates, publishes and removes Bitcoin without changing other addresses", async () => {
    mockAuthenticatedUser({ id: "viewer-1", email: "viewer@example.com" });
    const other = { currency: "ETH", address: "0xabc123", note: "Keep" };
    const saved = { ...profileFixture, socialLinks: [], donationAddresses: [other] };
    fetchProfileMock.mockResolvedValue(saved);
    updateProfileMock.mockImplementation(async (_, payload) => ({
      ...saved, donationAddresses: payload.donationAddresses ?? saved.donationAddresses
    }));
    renderWithProviders(<ProfilePage />);
    const input = await screen.findByLabelText("Bitcoin receiving address");
    const user = userEvent.setup();
    for (const value of ["bitcoin:bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3t4?amount=1", "mipcBbFg9gMiCh81Kj8tqqdgoZub1ZJRfn", "bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3tz"]) {
      fireEvent.change(input, { target: { value } });
      await submitProfileForm(user);
      expect(await screen.findByRole("alert")).toHaveTextContent("mainnet receiving address");
      expect(updateProfileMock).not.toHaveBeenCalled();
    }
    const address = "bc1p0xlxvlhemja6c4dqv22uapctqupfhlxm9h8z3k2e72q4k9hcz7vqzk5jj0";
    fireEvent.change(input, { target: { value: ` ${address} ` } });
    await submitProfileForm(user);
    expect(updateProfileMock).toHaveBeenLastCalledWith("viewer-1", expect.objectContaining({
      donationAddresses: [other, {currency: "BTC", address}]
    }));
    await user.clear(input);
    await user.click(screen.getByRole("button", { name: /reset changes/i }));
    expect(input).toHaveValue(address);
    await user.clear(input);
    await submitProfileForm(user);
    expect(updateProfileMock).toHaveBeenLastCalledWith("viewer-1", expect.objectContaining({donationAddresses: [other]}));
  });

  test("saves profile changes and shows a confirmation", async () => {
    mockAuthenticatedUser({ id: "viewer-1", displayName: "Viewer One", email: "viewer@example.com" });
    const user = userEvent.setup();

    renderWithProviders(<ProfilePage />);

    await screen.findByDisplayValue(profileFixture.avatarUrl);

    await user.clear(screen.getByLabelText("Display name"));
    await user.type(screen.getByLabelText("Display name"), "New Viewer Name");
    await user.clear(screen.getByLabelText("Email"));
    await user.type(screen.getByLabelText("Email"), "viewer+alerts@example.com");
    await user.clear(screen.getByLabelText("Bio"));
    await user.type(screen.getByLabelText("Bio"), "New bio for my streams");
    await user.clear(screen.getByLabelText("Avatar URL"));
    await user.type(screen.getByLabelText("Avatar URL"), "https://new.example.com/me.png");
    await submitProfileForm(user);

    await waitFor(() => expect(updateProfileMock).toHaveBeenCalledTimes(1));
    expect(updateProfileMock).toHaveBeenCalledWith("viewer-1", {
      displayName: "New Viewer Name",
      email: "viewer+alerts@example.com",
      bio: "New bio for my streams",
      avatarUrl: "https://new.example.com/me.png",
      bannerUrl: profileFixture.bannerUrl,
      socialLinks: [],
    });

    expect(await screen.findByText(/profile saved/i)).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: /save profile/i })).toBeEnabled();
    });
  });

  test("surfaces errors when the profile fails to load", async () => {
    fetchProfileMock.mockRejectedValueOnce(new Error("Server offline"));
    mockAuthenticatedUser({ id: "viewer-1", displayName: "Viewer One", email: "viewer@example.com" });

    renderWithProviders(<ProfilePage />);

    expect(await screen.findByRole("heading", { level: 2, name: /unable to load profile/i })).toBeInTheDocument();
    expect(screen.getByText(/server offline/i)).toBeInTheDocument();
  });
});
