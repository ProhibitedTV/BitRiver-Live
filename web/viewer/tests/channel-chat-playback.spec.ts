import { expect } from "@playwright/test";
import { test } from "./fixtures/hls-attachment";

import {
  authenticatedViewer,
  chatHistory,
  channelId,
  nextChatMessage,
  playbackResponse,
  unauthenticatedViewer,
  vodCollection
} from "./fixtures/channel";

test.describe("channel playback and chat integration", () => {
  test("renders HLS playback and chat history, then records new messages", async ({ page }) => {
    const sentMessages: string[] = [];

    await page.route("**/api/viewer/me", async (route) => {
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(authenticatedViewer) });
    });

    await page.route(`**/api/channels/${channelId}/playback`, async (route) => {
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(playbackResponse) });
    });

    await page.route(`**/api/channels/${channelId}/vods`, async (route) => {
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(vodCollection) });
    });

    await page.route(`**/api/channels/${channelId}/chat**`, async (route) => {
      if (route.request().method() === "GET") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(chatHistory) });
        return;
      }

      const { content } = route.request().postDataJSON() as { userId: string; content: string };
      sentMessages.push(content);
      const reply = nextChatMessage(content, chatHistory.length + sentMessages.length);
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(reply) });
    });

    await page.goto(`/channels/${channelId}`);

    const video = page.locator("video");
    await expect(video).toBeVisible();
    await expect
      .poll(async () => {
        const source = await video.evaluate((element) => element.currentSrc);
        return source.startsWith("blob:") || source === playbackResponse.playback?.playbackUrl;
      })
      .toBe(true);
    await expect(video).toHaveAttribute("poster", playbackResponse.playback?.originUrl ?? "");

    const chatLog = page.getByRole("log");
    await expect(chatLog).toContainText("Welcome aboard the orbital maintenance stream!");
    await expect(page.getByText("2 messages")).toBeVisible();

    const composer = page.getByRole("textbox", { name: "Chat message" });
    await composer.fill("Copy that, checking tether.");
    await page
      .getByRole("form", { name: "Send a chat message" })
      .getByRole("button", { name: "Send", exact: true })
      .click();

    await expect.poll(() => sentMessages[0]).toBe("Copy that, checking tether.");
    await expect(chatLog).toContainText("Copy that, checking tether.");
    await expect(page.getByText("3 messages")).toBeVisible();
  });

  test("a channel refresh updates the title without replacing the active HLS source", async ({ page }) => {
    await page.clock.install();
    let title = playbackResponse.channel.title;
    await page.route("**/api/viewer/me", (route) => route.fulfill({ status: 401, json: unauthenticatedViewer }));
    await page.route(`**/api/channels/${channelId}/chat**`, (route) => route.fulfill({ json: chatHistory }));
    await page.route(`**/api/channels/${channelId}/playback`, (route) =>
      route.fulfill({ json: { ...playbackResponse, channel: { ...playbackResponse.channel, title } } })
    );
    await page.goto(`/channels/${channelId}`);
    const video = page.locator("video");
    await expect(video).toHaveAttribute("src", /^blob:/);
    const source = await video.getAttribute("src");

    title = "Updated broadcast title";
    await page.clock.fastForward(31_000);
    await expect(page.getByRole("heading", { name: title, exact: true })).toBeVisible();
    expect(await video.getAttribute("src")).toBe(source);
  });

  test("offers retry when playback API fails then recovers", async ({ page }) => {
    let playbackAttempts = 0;
    let allowPlaybackRecovery = false;

    await page.route("**/api/viewer/me", async (route) => {
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(authenticatedViewer) });
    });

    await page.route(`**/api/channels/${channelId}/playback`, async (route) => {
      playbackAttempts += 1;
      if (!allowPlaybackRecovery) {
        await route.fulfill({ status: 502, body: "upstream offline" });
        return;
      }
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(playbackResponse) });
    });

    await page.route(`**/api/channels/${channelId}/vods`, async (route) => {
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(vodCollection) });
    });

    await page.route(`**/api/channels/${channelId}/chat**`, async (route) => {
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(chatHistory) });
    });

    await page.goto(`/channels/${channelId}`);

    const alert = page.getByTestId("channel-load-error");
    await expect(alert).toBeVisible();
    await expect(alert).toContainText("We couldn't load this channel.");
    allowPlaybackRecovery = true;
    await alert.getByRole("button", { name: "Try again" }).click();

    await expect(page.getByRole("heading", { level: 1, name: playbackResponse.channel.title })).toBeVisible();
    await expect(page.locator("video")).toBeVisible();
    await expect.poll(() => playbackAttempts).toBeGreaterThan(1);
  });

  test("prompts chat authentication when chat API rejects access", async ({ page }) => {
    await page.route("**/api/viewer/me", async (route) => {
      await route.fulfill({ status: 401, contentType: "application/json", body: JSON.stringify(unauthenticatedViewer) });
    });

    await page.route(`**/api/channels/${channelId}/playback`, async (route) => {
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(playbackResponse) });
    });

    await page.route(`**/api/channels/${channelId}/vods`, async (route) => {
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(vodCollection) });
    });

    await page.route(`**/api/channels/${channelId}/chat**`, async (route) => {
      await route.fulfill({ status: 401, contentType: "application/json", body: JSON.stringify({ error: "authentication required" }) });
    });

    await page.goto(`/channels/${channelId}`);

    await expect(page.getByText("Sign in to view and participate in chat.")).toBeVisible();
    await expect(page.getByRole("button", { name: "Sign in to chat" })).toBeVisible();
    await expect(page.getByRole("textbox", { name: /chat message/i })).toHaveCount(0);
    await expect(page.getByRole("form", { name: "Send a chat message" })).toHaveCount(0);
  });

  test("offers player recovery when channel loads without a playable source", async ({ page }) => {
    let playbackAttempts = 0;
    let allowPlaybackRecovery = false;
    const unavailablePlayback = {
      ...playbackResponse,
      playback: playbackResponse.playback
        ? {
            ...playbackResponse.playback,
            playbackUrl: undefined,
            originUrl: undefined,
            renditions: []
          }
        : undefined
    };

    await page.route("**/api/viewer/me", async (route) => {
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(authenticatedViewer) });
    });

    await page.route(`**/api/channels/${channelId}/playback`, async (route) => {
      playbackAttempts += 1;
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(allowPlaybackRecovery ? playbackResponse : unavailablePlayback)
      });
    });

    await page.route(`**/api/channels/${channelId}/vods`, async (route) => {
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(vodCollection) });
    });

    await page.route(`**/api/channels/${channelId}/chat**`, async (route) => {
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(chatHistory) });
    });

    await page.goto(`/channels/${channelId}`);

    await expect(page.getByRole("heading", { name: "Stream unavailable" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Browse live channels" })).toHaveAttribute("href", "/browse");
    const attemptsBeforeRetry = playbackAttempts;
    allowPlaybackRecovery = true;
    await page.getByRole("button", { name: "Retry playback" }).click();

    await expect.poll(() => playbackAttempts).toBeGreaterThan(attemptsBeforeRetry);
    await expect(page.getByRole("heading", { name: "Available renditions" })).toBeVisible();
  });
});
