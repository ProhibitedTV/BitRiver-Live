import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

const MOBILE_WIDTHS = [320, 360, 390, 430] as const;
const generatedAt = new Date("2026-01-01T00:00:00Z").toISOString();

function directoryEntry(id: string, title: string, tagSuffix = id) {
  return {
    channel: {
      id,
      ownerId: `owner-${id}`,
      title,
      category: "Longform Mobile QA",
      tags: [`mobile-${tagSuffix}`, "very-long-tag-that-should-wrap-safely"],
      liveState: "live",
      currentSessionId: `session-${id}`,
      createdAt: generatedAt,
      updatedAt: generatedAt,
    },
    owner: {
      id: `owner-${id}`,
      displayName: `Creator ${tagSuffix.toUpperCase()} With A Long Name`,
    },
    profile: {
      bio: "Testing a compact mobile layout with enough descriptive copy to expose narrow-card overflow regressions.",
      avatarUrl: undefined,
      bannerUrl: undefined,
    },
    live: true,
    followerCount: 1234,
    viewerCount: 321,
  };
}

const mobileChannels = [
  directoryEntry("mobile-live", "A Very Long Live Channel Title That Still Needs To Fit"),
  directoryEntry("mobile-chat", "Tiny Viewport Chat And Playback Regression Room", "chat"),
  directoryEntry("mobile-creator", "Creator Setup Broadcast With Unusually Long Metadata", "creator"),
];

const mobileDirectoryResponse = {
  channels: mobileChannels,
  generatedAt,
};

const mobileCategoriesResponse = {
  categories: [
    {
      name: "Extremely Long Category Name",
      channelCount: 3,
      viewerCount: 963,
      tags: ["mobile", "layout"],
    },
    {
      name: "Chat",
      channelCount: 2,
      viewerCount: 444,
      tags: ["live"],
    },
  ],
  generatedAt,
};

function playbackResponse(channelId = "mobile-live") {
  const entry = mobileChannels.find((candidate) => candidate.channel.id === channelId) ?? mobileChannels[0];
  return {
    channel: {
      ...entry.channel,
      id: channelId,
      ownerId: "creator-owner",
      schedule: [
        {
          id: "schedule-mobile",
          title: "Small-screen regression stream with a long schedule title",
          startsAt: new Date("2026-01-02T17:30:00Z").toISOString(),
          durationMinutes: 90,
          description: "Schedule descriptions should wrap without widening the channel details panel.",
          createdAt: generatedAt,
          updatedAt: generatedAt,
        },
      ],
    },
    owner: { id: "creator-owner", displayName: "Mobile Creator With A Long Name" },
    profile: {
      bio: "A mobile-first channel page fixture with enough text to stress wrapping in hero, chat, and tab panels.",
      avatarUrl: undefined,
      bannerUrl: undefined,
    },
    live: true,
    follow: { followers: 4567, following: false },
    donationAddresses: [],
    subscription: { subscribers: 89, subscribed: false },
    playback: {
      sessionId: "session-mobile-live",
      startedAt: generatedAt,
      playbackUrl: "https://cdn.example.com/mobile/live/master.m3u8",
      protocol: "hls",
    },
    chat: { roomId: "room-mobile" },
    viewerCount: 321,
  };
}

async function mockViewerApis(page: Page, { signedIn = true }: { signedIn?: boolean } = {}) {
  await page.route("**/api/viewer/me", async (route) => {
    if (!signedIn) {
      await route.fulfill({
        status: 401,
        contentType: "application/json",
        body: JSON.stringify({ allowSelfSignup: true }),
      });
      return;
    }

    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({
        user: {
          id: "creator-owner",
          displayName: "Mobile Creator",
          email: "mobile@example.com",
          roles: ["creator"],
        },
        allowSelfSignup: true,
      }),
    });
  });

  await page.route("**/api/directory**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.endsWith("/categories")) {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(mobileCategoriesResponse),
      });
      return;
    }

    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify(mobileDirectoryResponse),
    });
  });

  await page.route("**/api/channels", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify([
        {
          ...playbackResponse("mobile-live").channel,
          streamKey: "sk_mobile_layout_1234567890abcdef",
          ingestEndpoints: [
            "rtmp://ingest.example.com/live/mobile-layout-primary-with-a-long-hostname",
            "rtmp://backup.example.com/live/mobile-layout-secondary",
          ],
        },
      ]),
    });
  });

  await page.route("**/api/channels/*/playback", async (route) => {
    const segments = new URL(route.request().url()).pathname.split("/");
    const channelId = segments[segments.indexOf("channels") + 1] ?? "mobile-live";
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify(playbackResponse(channelId)),
    });
  });

  await page.route("**/api/channels/*/sessions", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify([
        {
          id: "session-mobile-live",
          channelId: "mobile-live",
          startedAt: generatedAt,
          renditions: [],
          peakConcurrent: 42,
          playbackUrl: "https://cdn.example.com/mobile/live/master.m3u8",
        },
      ]),
    });
  });

  await page.route("**/api/channels/*/vods", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ channelId: "mobile-live", items: [] }),
    });
  });

  await page.route("**/api/channels/*/chat**", async (route) => {
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify([
        {
          id: "chat-owner",
          channelId: "mobile-live",
          userId: "owner",
          user: { id: "owner", displayName: "Host", role: "owner", badges: [{ id: "owner" }, { id: "broadcaster" }] },
          content: "Welcome",
          createdAt: generatedAt,
        },
        {
          id: "chat-1",
          channelId: "mobile-live",
          userId: "viewer-with-an-unbroken-name-longer-than-the-room",
          content: "ThisIsAReallyLongUnbrokenChatMessageThatShouldNotCreateHorizontalDocumentOverflowOnTinyScreens",
          createdAt: generatedAt,
        },
      ]),
    });
  });
}

async function expectNoHorizontalOverflow(page: Page) {
  await expect
    .poll(async () =>
      page.evaluate(() => {
        const width = window.innerWidth;
        const documentWidth = document.documentElement.scrollWidth;
        const bodyWidth = document.body.scrollWidth;
        return Math.max(documentWidth, bodyWidth) - width;
      }),
    )
    .toBeLessThanOrEqual(1);
}

test.describe("mobile viewer layout", () => {
  test("keeps a single Browse result readable on desktop and phones", async ({ page }) => {
    await mockViewerApis(page, { signedIn: false });
    await page.route("**/api/directory", (route) =>
      route.fulfill({ json: { channels: [mobileChannels[0]], generatedAt } }),
    );
    await page.setViewportSize({ width: 1600, height: 1000 });
    await page.goto("/browse");
    const card = page.locator(".directory-card:not(.directory-card--skeleton)");
    await expect(card).toHaveCount(1);
    await expect(card.getByRole("heading", { level: 3 })).toBeInViewport();
    expect(await card.evaluate((element) => element.clientWidth)).toBeLessThan(500);
    await page.setViewportSize({ width: 320, height: 844 });
    await expectNoHorizontalOverflow(page);
    await expect(card.getByRole("heading", { level: 3 })).toBeVisible();
  });

  test("switches the mobile menu surface and text together", async ({ page }) => {
    await mockViewerApis(page, { signedIn: false });
    await page.setViewportSize({ width: 390, height: 844 });
    await page.emulateMedia({ colorScheme: "dark" });
    await page.goto("/browse");
    const menu = page.getByRole("button", { name: "Open navigation menu" });
    await expect(menu).toBeVisible();
    await page.emulateMedia({ colorScheme: "light" });
    await expect(page.locator("body")).toHaveAttribute("data-theme", "light");
    for (const button of [menu, page.getByRole("button", { name: "Open site menu" })]) {
      const properties = await button.evaluate((element) => getComputedStyle(element).transitionProperty.split(", "));
      expect(properties).not.toContain("all");
      expect(properties).not.toContain("background");
      expect(properties).not.toContain("background-color");
    }
    await menu.focus();
    await page.keyboard.press("Enter");
    await expect(page.locator("#viewer-nav-menu")).toBeVisible();
  });

  test("keeps guest discovery chrome and auth overlay inside small viewports", async ({ page }) => {
    await mockViewerApis(page, { signedIn: false });

    for (const width of MOBILE_WIDTHS) {
      await page.setViewportSize({ width, height: 844 });
      await page.goto("/browse");

      await expect(page.getByRole("button", { name: "Open navigation menu" })).toBeVisible();
      await expectNoHorizontalOverflow(page);
      await expect(page.getByRole("button", { name: "Show following" })).toHaveCount(0);

      await page.getByRole("button", { name: "Open navigation menu" }).click();
      await page.locator("#viewer-nav-menu").getByRole("button", { name: "Create account" }).click();
      await expect(page.getByRole("dialog", { name: "Create your BitRiver account" })).toBeVisible();
      await expectNoHorizontalOverflow(page);
      await page.getByRole("button", { name: "Close", exact: true }).click();
    }
  });

  test("keeps populated following drawer inside small viewports", async ({ page }) => {
    await mockViewerApis(page);

    for (const width of MOBILE_WIDTHS) {
      await page.setViewportSize({ width, height: 844 });
      await page.goto("/browse");

      const followingToggle = page.getByRole("button", { name: "Show following" });
      await followingToggle.click();
      await expect(page.getByRole("button", { name: "Close following sidebar" })).toBeVisible();
      await expect(page.locator(".viewer-sidebar").getByRole("link", { name: /creator mobile-live/i })).toBeVisible();
      await expectNoHorizontalOverflow(page);
      await page.keyboard.press("Escape");
    }
  });

  test("keeps browse search, filters, and channel cards inside small viewports", async ({ page }) => {
    await mockViewerApis(page);

    for (const width of MOBILE_WIDTHS) {
      await page.setViewportSize({ width, height: 844 });
      await page.goto("/browse");

      await expect(page.getByRole("heading", { level: 1, name: /browse live channels/i })).toBeVisible();
      await expect(page.getByRole("button", { name: "Search" })).toBeVisible();
      await expect(page.getByRole("tab", { name: /trending/i })).toBeVisible();
      await expect(page.getByRole("heading", { level: 3, name: /a very long live channel/i }).first()).toBeVisible();
      await expectNoHorizontalOverflow(page);
    }
  });

  test("fits the player below navigation and desktop Send above the fold", async ({ page }) => {
    await mockViewerApis(page);
    await page.goto("/channels/mobile-live");
    const send = page.getByRole("button", { name: "Send", exact: true });
    await expect(send).toBeVisible();
    const account = page.getByRole("button", { name: "Open account menu" });
    for (const width of [320, 390, 800, 820, 900, 1024, 1080, 1081, 1280]) {
      await page.setViewportSize({ width, height: 720 });
      const header = await page.locator(".navbar").boundingBox();
      const player = await page.locator(".channel-player").boundingBox();
      const gap = player!.y - (header!.y + header!.height);
      expect(gap, `player clearance at ${width}px`).toBeGreaterThanOrEqual(0);
      expect(gap, `space above player at ${width}px`).toBeLessThan(48);
      await expect(account).toBeInViewport({ ratio: 1 });
      if (width > 800) await expect(page.locator("#navbar-search")).toBeInViewport({ ratio: 1 });
      if (width >= 900) await expect(send).toBeInViewport({ ratio: 1 });
      await expectNoHorizontalOverflow(page);
    }
  });

  for (const colorScheme of ["light", "dark"] as const) {
    test(`keeps watch links and chat readable in ${colorScheme} mode`, async ({ page }) => {
      await mockViewerApis(page);
      await page.setViewportSize({ width: 390, height: 844 });
      await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
      await page.goto("/channels/mobile-live");
      await expect.poll(() => page.evaluate(() => document.body.dataset.theme ?? "dark")).toBe(colorScheme);
      await expect(page.getByRole("navigation", { name: "Watch page sections" })).toBeVisible();
      const heading = page.getByRole("heading", { name: "Live chat" });
      await expect(heading).toBeVisible();
      const composer = page.getByRole("textbox", { name: "Chat message" });
      await composer.fill("Hello from a phone");
      // Axe cannot determine text contrast over a gradient. Require opaque
      // surfaces beneath the controls it checks, including the sticky header.
      const surfaces = page.locator(".channel-watch-nav, .chat-panel, .chat-panel__header, .chat-panel__form");
      await expect(surfaces).toHaveCount(4);
      for (const surface of await surfaces.all()) {
        await expect(surface).toHaveCSS("background-image", "none");
        await expect(surface).toHaveCSS("background-color", /^rgb\(/);
      }
      const results = await new AxeBuilder({ page })
        .include(".channel-watch-nav")
        .include(".chat-panel")
        .withRules(["color-contrast"])
        .analyze();
      expect(results.violations.flatMap(({ nodes }) => nodes.map(({ target }) => target))).toEqual([]);
      await expect(page.getByText("Live chat", { exact: true })).toHaveCount(1);
      await page.getByRole("button", { name: "Open chat options" }).click();
      await expect(page.locator("#chat-options-menu")).toBeInViewport();
      await expect(composer).toHaveValue("Hello from a phone");
      await expectNoHorizontalOverflow(page);
    });
  }

  test("keeps channel watch, chat, and tabs usable inside small viewports", async ({ page }) => {
    await mockViewerApis(page);

    for (const width of MOBILE_WIDTHS) {
      await page.setViewportSize({ width, height: 844 });
      await page.goto("/channels/mobile-live");

      await expect(page.getByRole("navigation", { name: "Watch page sections" })).toBeVisible();
      await expect(page.getByRole("heading", { name: "Live chat" })).toBeVisible();
      await expect(page.getByRole("log")).toContainText("ThisIsAReallyLongUnbrokenChatMessage");
      const chatters = page.getByRole("list", { name: "Recent chatters" }).getByRole("listitem");
      await expect(chatters).toHaveCount(2);
      for (const chip of await chatters.all()) {
        expect(await chip.evaluate((item) => item.scrollWidth - item.clientWidth)).toBeLessThanOrEqual(1);
      }
      await expect(page.getByRole("tab", { name: "About" })).toBeVisible();
      await expect(page.getByRole("button", { name: "Show following" })).toHaveCount(0);
      await expectNoHorizontalOverflow(page);
    }
  });

  test("keeps creator live setup forms and long copy targets inside small viewports", async ({ page }) => {
    await mockViewerApis(page);

    for (const width of MOBILE_WIDTHS) {
      await page.setViewportSize({ width, height: 844 });
      await page.goto("/creator/live/mobile-live");

      await expect(page.getByRole("heading", { level: 3, name: "1) Channel" })).toBeVisible();
      await expect(page.getByLabel("Preferred ingest URL")).toBeVisible();
      await expect(page.getByLabel("Stream key")).toBeVisible();
      await expect(page.getByLabel("Viewer link")).toBeVisible();
      await expect(page.getByRole("button", { name: "Copy OBS settings" })).toBeVisible();
      await expectNoHorizontalOverflow(page);
    }
  });
});
