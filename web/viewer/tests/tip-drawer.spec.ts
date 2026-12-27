import { expect, test, type Locator, type Page } from "@playwright/test";
import jsQR from "jsqr";

const playbackResponse = {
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

const chatTranscript = {
  roomId: "room-1",
  participants: 2,
  messages: []
};

async function expectQR(page: Page, code: Locator, uri: string) {
  const image = await code.screenshot();
  const pixels = await page.evaluate(async (png) => {
    const img = new Image();
    img.src = "data:image/png;base64," + png;
    await img.decode();
    const canvas = document.createElement("canvas");
    canvas.width = img.width;
    canvas.height = img.height;
    const ctx = canvas.getContext("2d")!;
    ctx.drawImage(img, 0, 0);
    return { data: Array.from(ctx.getImageData(0, 0, img.width, img.height).data), width: img.width, height: img.height };
  }, image.toString("base64"));
  expect(jsQR(new Uint8ClampedArray(pixels.data), pixels.width, pixels.height)?.data).toBe(uri);
}

test.describe("Tip drawer", () => {
  test("guests can pay a Lightning invoice and see settlement without a profile address", async ({ page, context }, testInfo) => {
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    // Expired BOLT 11 example. No wallet is opened.
    const bolt = "lnbc2500u1pvjluezsp5zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zygspp5qqqsyqcyq5rqwzqfqqqsyqcyq5rqwzqfqqqsyqcyq5rqwzqfqypqdq5xysxxatsyp3k7enxv4jsxqzpu9qrsgquk0rl77nj30yxdy8j9vdx85fkpmdla2087ne0xh8nhedh8w27kyke0lp53ut353s06fv3qfegext0eh0ymjpf39tuven09sam30g4vgpfna3rh";
    const uri = `lightning:${bolt}`;
    await page.route("**/api/viewer/me", (route) => route.fulfill({ json: { loginUrl: "/login" } }));
    await page.route("**/api/channels/chan-42/playback", (route) => route.fulfill({ json: {
      ...playbackResponse, donationAddresses: [], donationMethods: ["lightning", "onchain"],
    } }));
    await page.route("**/api/channels/chan-42/vods", (route) => route.fulfill({ json: { items: [] } }));
    await page.route("**/api/channels/chan-42/chat**", (route) => route.fulfill({ json: [] }));
    let creations = 0;
    let settled = false;
    await page.route("**/monetization/donations", (route) => {
      expect(route.request().postDataJSON()).toEqual({ method: "lightning", sats: 250000 });
      creations++;
      return route.fulfill({ status: 201, json: {
        destination: bolt, receipt: "guest-receipt", method: "lightning", sats: 250000,
        expiresAt: Math.floor(Date.now() / 1000) + 300,
      } });
    });
    await page.route("**/monetization/donations/status", (route) => {
      expect(route.request().postDataJSON()).toEqual({ receipt: "guest-receipt" });
      return route.fulfill({ json: { status: settled ? "confirmed" : "pending" } });
    });
    await page.setViewportSize({ width: 390, height: 800 });
    await page.goto("/channels/chan-42");
    await page.getByTestId("donate-bitcoin").click();
    const dialog = page.getByRole("dialog", { name: "Donate to DJ Nova" });
    await expect(dialog.getByLabel("Payment method")).toHaveValue("lightning");
    await dialog.getByLabel("Amount in sats").fill("250000");
    await dialog.getByTestId("invoice-create").click();
    await expect(dialog.getByTestId("invoice-wallet")).toHaveAttribute("href", uri);
    await page.screenshot({ path: testInfo.outputPath("lightning-mobile.png") });
    await expectQR(page, dialog.getByRole("img", { name: "Invoice QR code" }), uri);
    await dialog.getByRole("button", { name: "Copy invoice" }).click();
    await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(bolt);
    settled = true;
    await expect(dialog.getByTestId("invoice-status")).toContainText("Payment confirmed", { timeout: 12000 });
    await expect(dialog.getByTestId("invoice-wallet")).toHaveCount(0);
    expect(creations).toBe(1);
  });

  test("guests can scan or open an exact Bitcoin request without recording a tip", async ({ page, context }, testInfo) => {
    const address = "bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3t4";
    const second = "bc1p0xlxvlhemja6c4dqv22uapctqupfhlxm9h8z3k2e72q4k9hcz7vqzk5jj0";
    let posts = 0;
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    await page.route("**/api/viewer/me", (route) => route.fulfill({ json: { loginUrl: "/login" } }));
    await page.route("**/api/channels/chan-42/playback", (route) => route.fulfill({ json: {
      ...playbackResponse,
      donationAddresses: [
        { currency: "btc", address, note: "First" },
        { currency: "BTC", address: second },
        { currency: "BTC", address: address + "?amount=1" },
      ],
    } }));
    await page.route("**/api/channels/chan-42/vods", (route) => route.fulfill({ json: { items: [] } }));
    await page.route("**/api/channels/chan-42/chat**", (route) => route.fulfill({ json: [] }));
    await page.route("**/monetization/tips", (route) => { posts++; return route.abort(); });
    await page.goto("/channels/chan-42");
    const trigger = page.getByTestId("donate-bitcoin");
    await trigger.click();
    const dialog = page.getByRole("dialog", { name: "Donate to DJ Nova" });
    const link = dialog.getByTestId("bitcoin-wallet");
    const input = dialog.getByLabel("Amount in sats (optional)");
    await expect(link).toHaveAttribute("href", `bitcoin:${address}`);
    await expect(dialog.getByRole("option")).toHaveCount(2);
    await dialog.getByRole("combobox").selectOption(second);
    await expect(dialog.getByTestId("bitcoin-destination")).toHaveText(second);
    await input.fill("1.5");
    await expect(dialog.getByRole("alert")).toBeVisible();
    await expect(link).toHaveCount(0);
    await expect(dialog.getByRole("img")).toHaveCount(0);
    await input.fill("12345");
    const uri = `bitcoin:${second}?amount=0.00012345`;
    await expect(link).toHaveAttribute("href", uri);
    await page.screenshot({ path: testInfo.outputPath("bitcoin-desktop.png") });
    await page.setViewportSize({ width: 375, height: 812 });
    await expect(dialog).toBeInViewport();
    expect(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await page.screenshot({ path: testInfo.outputPath("bitcoin-mobile.png") });
    await expectQR(page, dialog.getByRole("img", { name: "Bitcoin payment QR code" }), uri);
    await dialog.getByRole("button", { name: "Copy address" }).click();
    await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(second);
    await page.keyboard.press("Escape");
    await expect(trigger).toBeFocused();
    await trigger.click();
    await expect(input).toHaveValue("");
    await expect(link).toHaveAttribute("href", `bitcoin:${address}`);
    await dialog.getByRole("button", { name: "Close Bitcoin donation" }).click();
    await expect(dialog).toBeHidden();
    expect(posts).toBe(0);
  });

  test("keeps focus trapped while open", async ({ page }) => {
    await page.route("**/api/viewer/me", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({
          user: {
            id: "viewer-1",
            displayName: "Viewer",
            email: "viewer@example.com",
            roles: ["member"]
          },
          loginUrl: "https://auth.example.com/login",
          logoutUrl: "https://auth.example.com/logout"
        })
      });
    });

    await page.route("**/api/channels/chan-42/playback", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(playbackResponse)
      });
    });

    await page.route("**/api/channels/chan-42/vods", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ channelId: "chan-42", items: [] })
      });
    });

    await page.route("**/api/channels/chan-42/chat", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify(chatTranscript)
      });
    });

    await page.goto("/channels/chan-42");

    await page.getByRole("button", { name: /record a tip/i }).click();
    const tipDialog = page.getByRole("dialog", { name: /record a tip/i });
    await expect(tipDialog).toBeVisible();

    await expect.poll(() => page.evaluate(() => document.activeElement?.id)).toBe("tip-amount");

    for (let i = 0; i < 10; i += 1) {
      await page.keyboard.press("Tab");
      await expect.poll(async () =>
        tipDialog.evaluate((node) => node.contains(document.activeElement))
      ).toBe(true);
    }

    await tipDialog.getByLabel("Amount").focus();

    for (let i = 0; i < 10; i += 1) {
      await page.keyboard.press("Shift+Tab");
      await expect.poll(async () =>
        tipDialog.evaluate((node) => node.contains(document.activeElement))
      ).toBe(true);
    }
  });
});
