import { ViewerApiError } from "../lib/viewer-api-core";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { DonationFeed } from "../components/DonationFeed";
import { InvoiceCheckout } from "../components/InvoiceCheckout";
import { checkInvoice, issueInvoice, recentDonations } from "../lib/viewer-api-donations";

jest.mock("../lib/viewer-api-donations", () => ({
  ...jest.requireActual("../lib/viewer-api-donations"),
  issueInvoice: jest.fn(),
  checkInvoice: jest.fn(),
  recentDonations: jest.fn(),
}));

beforeEach(() => {
  jest.resetAllMocks();
  jest.useFakeTimers();
});

afterEach(() => {
  jest.useRealTimers();
});

async function tick(ms = 0) {
  await act(async () => { await jest.advanceTimersByTimeAsync(ms); });
}

const address = "bc1qw508d6qejxtdg4y5r3zarvary0c5xw7kv8f3t4";
async function checkout(sats = 500) {
  jest.mocked(issueInvoice).mockResolvedValue({
    receipt: "signed", sats, destination: address, expiresAt: Math.floor(Date.now() / 1000) + 60, method: "onchain",
  });
  const view = render(<InvoiceCheckout channelId="chan" method="onchain" lockMethod={jest.fn()} />);
  const amount = screen.getByLabelText("Amount in sats");
  const button = screen.getByTestId("invoice-create");
  fireEvent.change(amount, { target: { value: "1.5" } });
  expect(button).toBeDisabled();
  fireEvent.change(amount, { target: { value: "500" } });
  fireEvent.click(button);
  fireEvent.click(button);
  await tick();
  expect(issueInvoice).toHaveBeenCalledTimes(1);
  return view;
}

test("an exact on-chain invoice survives a temporary outage and hides payment actions while processing", async () => {
  const status = jest.mocked(checkInvoice);
  status.mockRejectedValueOnce(new Error("offline"))
    .mockResolvedValueOnce({ status: "processing" }).mockResolvedValueOnce({ status: "confirmed" });
  await checkout();
  expect(screen.getByTestId("invoice-wallet")).toHaveAttribute("href", `bitcoin:${address}?amount=0.000005`);
  expect(screen.getByRole("alert")).toHaveTextContent("Retrying");
  await tick(5000);
  expect(screen.queryByTestId("invoice-wallet")).toBeNull();
  expect(screen.getByTestId("invoice-status")).toHaveTextContent("Waiting for settlement");
  await tick(5000);
  expect(screen.getByTestId("invoice-status")).toHaveTextContent("Payment confirmed");
  await tick(30000);
  expect(status).toHaveBeenCalledTimes(3);
});

test("a mismatched invoice is never handed to a wallet", async () => {
  await checkout(501);
  expect(screen.getByRole("alert")).toHaveTextContent("Couldn’t create");
  expect(checkInvoice).not.toHaveBeenCalled();
  expect(screen.queryByTestId("invoice-wallet")).toBeNull();
});

test("local expiry removes the payment action even while status is delayed", async () => {
  jest.mocked(checkInvoice).mockResolvedValue({ status: "pending" });
  const view = await checkout();
  await tick(61000);
  expect(screen.queryByTestId("invoice-wallet")).toBeNull();
  expect(screen.getByTestId("invoice-status")).toHaveTextContent("Payment window closed");
  view.unmount();
  expect(jest.mocked(checkInvoice).mock.calls[0][2].aborted).toBe(true);
});

test.each(["expired", "review"] as const)("stops payment when the provider reports %s", async (status) => {
  jest.mocked(checkInvoice).mockResolvedValue({ status });
  await checkout();
  expect(screen.queryByTestId("invoice-wallet")).toBeNull();
  expect(screen.getByTestId("invoice-status")).toHaveTextContent(status);
  await tick(10000);
  expect(checkInvoice).toHaveBeenCalledTimes(1);
});

test("owner feed quietly hydrates, retains history offline and announces new invoice IDs only once", async () => {
  const old = { id: "old", method: "lightning" as const, sats: 50, receivedAt: 100 };
  const next = { ...old, id: "new", receivedAt: 101 };
  const history = jest.mocked(recentDonations);
  history.mockResolvedValueOnce({ receipts: [old] }).mockRejectedValueOnce(new Error("offline"))
    .mockResolvedValueOnce({ receipts: [next, old, next] }).mockResolvedValue({ receipts: [next, old] });
  const view = render(<DonationFeed channelId="chan" />);
  await tick();
  expect(screen.getByRole("status")).toBeEmptyDOMElement();
  await tick(8000);
  expect(screen.getByText(/Updates paused/)).toBeInTheDocument();
  expect(screen.getAllByRole("listitem")).toHaveLength(1);
  await tick(8000);
  expect(screen.getAllByRole("listitem")).toHaveLength(2);
  const notice = screen.getByText("50 sats received via Lightning.");
  await tick(8000);
  expect(screen.getByText(/sats received/)).toBe(notice);
  view.unmount();
  await tick(8000);
  expect(history).toHaveBeenCalledTimes(4);
});

test.each([400, 404, 410])("stops polling and hides checkout for a retired receipt (%i)", async (status) => {
  jest.mocked(checkInvoice).mockRejectedValue(new ViewerApiError(status));
  await checkout();
  await tick(10000);
  expect(screen.getByTestId("invoice-status")).toHaveTextContent("review");
  expect(screen.queryByTestId("invoice-wallet")).toBeNull();
  expect(checkInvoice).toHaveBeenCalledTimes(1);
});

test("a delayed pending result never reopens checkout after detection", async () => {
  jest.mocked(checkInvoice).mockResolvedValueOnce({ status: "processing" }).mockResolvedValue({ status: "pending" });
  await checkout();
  await tick(10000);
  expect(screen.getByTestId("invoice-status")).toHaveTextContent("review");
  expect(screen.queryByTestId("invoice-wallet")).toBeNull();
  expect(checkInvoice).toHaveBeenCalledTimes(2);
});

test("an issuance limit asks the viewer to wait without starting a payment", async () => {
  jest.mocked(issueInvoice).mockRejectedValueOnce(new ViewerApiError(429));
  await checkout();
  expect(screen.getByRole("alert")).toHaveTextContent("Wait a minute");
  expect(checkInvoice).not.toHaveBeenCalled();
  expect(screen.queryByTestId("invoice-wallet")).toBeNull();
});
