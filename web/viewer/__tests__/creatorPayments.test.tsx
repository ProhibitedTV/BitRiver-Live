import { fireEvent, render, screen } from "@testing-library/react";
import { CreatorPayments } from "../components/CreatorPayments";
import { ViewerApiError, viewerRequest } from "../lib/viewer-api-core";
import { beginStoreApproval } from "../lib/viewer-api-donations";

jest.mock("../lib/viewer-api-core", () => ({
  ...jest.requireActual("../lib/viewer-api-core"), viewerRequest: jest.fn(),
}));

const request = jest.mocked(viewerRequest);
const channels = [{ id: "studio", title: "Studio" }];
const server = "https://store.example";
beforeEach(() => { request.mockReset(); });

test("the API client will open only the expected approval page on the selected server", async () => {
  for (const url of [server + ".other.example/api-keys/authorize", server + "/other", "http://store.example/api-keys/authorize"]) {
    request.mockResolvedValueOnce({ url });
    await expect(beginStoreApproval("studio", server)).rejects.toThrow("Invalid approval URL");
  }
});

test("unavailable setup and failed scope checks offer no activation", async () => {
  request.mockResolvedValueOnce({ phase: "disabled" });
  const { unmount } = render(<CreatorPayments channels={channels} />);
  expect(await screen.findByText(/Ask your operator/)).toBeVisible();
  expect(screen.queryByTestId("store-connect")).toBeNull();
  unmount();
  request.mockResolvedValueOnce({ phase: "failed", reference: "unused" });
  render(<CreatorPayments channels={channels} />);
  expect(await screen.findByRole("alert")).toHaveTextContent("Revoke the unused key");
  expect(screen.queryByTestId("store-confirm")).toBeNull();
});

test("a refused activation clears the code, stays inactive and hides provider details", async () => {
  request.mockResolvedValueOnce({ phase: "ready", server, reference: "approval", storeId: "test" })
    .mockRejectedValueOnce(new ViewerApiError(403, undefined, "upstream details"));
  render(<CreatorPayments channels={channels} />);
  const code = await screen.findByLabelText("BitRiver authenticator code");
  fireEvent.change(code, { target: { value: "123456" } });
  fireEvent.click(screen.getByTestId("store-confirm"));
  expect(await screen.findByRole("alert")).toHaveTextContent("fresh BitRiver authenticator code");
  expect(code).toHaveValue("");
  expect(screen.queryByText(/upstream details|Lightning enabled/)).toBeNull();
});
