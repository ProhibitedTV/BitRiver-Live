import { viewerRequest } from "./viewer-api-core";
import type { DonationMethod } from "./viewer-api-types";
import { bitcoinRequest } from "./bitcoin";

export type Invoice = {
  receipt: string;
  method: DonationMethod;
  sats: number;
  destination: string;
  expiresAt: number;
};

export type Receipt = {
  id: string;
  method: DonationMethod;
  sats: number;
  receivedAt: number;
};

export type InvoiceStatus = "pending" | "processing" | "expired" | "review" | "confirmed";

const endpoint = (id: string) => `/api/channels/${encodeURIComponent(id)}/monetization/donations`;

export function issueInvoice(channelId: string, method: DonationMethod, sats: number, signal: AbortSignal) {
  return viewerRequest<Invoice>(endpoint(channelId), {
    method: "POST", body: JSON.stringify({ method, sats }), signal,
  });
}

export function checkInvoice(channelId: string, receipt: string, signal: AbortSignal) {
  return viewerRequest<{ status: InvoiceStatus }>(`${endpoint(channelId)}/status`, {
    method: "POST", body: JSON.stringify({ receipt }), signal,
  });
}

export function recentDonations(channelId: string, signal: AbortSignal) {
  return viewerRequest<{ receipts: Receipt[] }>(endpoint(channelId), { signal });
}

export function invoiceUri(invoice: Invoice) {
  if (invoice.method === "onchain") return bitcoinRequest(invoice.destination, String(invoice.sats))?.uri;
  // Construct the scheme locally. The server checks BOLT 11 amount and checksum.
  if (invoice.method === "lightning" && /^lnbc[0-9]+[munp]?1[02-9ac-hj-np-z]{117,}$/i.test(invoice.destination)
    && invoice.destination.length <= 2000) {
    return `lightning:${invoice.destination}`;
  }
}

export function methodLabel(method: DonationMethod) {
  return method === "lightning" ? "Lightning" : "Bitcoin on-chain";
}

export type StoreInfo = {
  phase: "enrollment" | "disabled" | "managed" | "available" | "waiting" | "checking" | "ready" | "failed" | "connected";
  server?: string;
  servers?: string[];
  storeId?: string;
  reference?: string;
};

export function storeInfo(channelId: string, signal?: AbortSignal) {
  return viewerRequest<StoreInfo>(`${endpoint(channelId)}/store`, { signal });
}

export async function beginStoreApproval(channelId: string, server: string) {
  const { url } = await viewerRequest<{ url: string }>(`${endpoint(channelId)}/store`, {
    method: "POST", body: JSON.stringify({ action: "begin", server }),
  });
  const link = new URL(url);
  if (link.protocol !== "https:" || link.origin !== server || link.username || link.password ||
    link.pathname !== "/api-keys/authorize") throw new Error("Invalid approval URL");
  return url;
}

export function changeStore(channelId: string, action: "activate" | "cancel" | "disconnect", reference: string, code?: string) {
  return viewerRequest<StoreInfo>(`${endpoint(channelId)}/store`, {
    method: "POST", body: JSON.stringify({ action, reference, code }),
  });
}
