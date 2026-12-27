"use client";

import { useEffect, useRef, useState, type FormEvent } from "react";
import type { DonationMethod } from "../lib/viewer-api-types";
import { ViewerApiError } from "../lib/viewer-api-core";
import { satsToBTC } from "../lib/bitcoin";
import { checkInvoice, invoiceUri, issueInvoice, methodLabel, type Invoice, type InvoiceStatus } from "../lib/viewer-api-donations";
import { DonationQRCode } from "./DonationQRCode";

const messages = {
  pending: "Waiting for payment…",
  processing: "Payment detected. Waiting for settlement. Do not pay again.",
  confirmed: "Payment confirmed. Thank you for your donation!",
  expired: "Invoice expired or invalid. Check your wallet before trying again.",
  review: "Payment needs review. Check your wallet and contact the creator before sending more.",
};

type Props = {
  channelId: string;
  method: DonationMethod;
  lockMethod: (locked: boolean) => void;
};

export function InvoiceCheckout({ channelId, method, lockMethod }: Props) {
  const [sats, setSats] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [invoice, setInvoice] = useState<Invoice>();
  const active = useRef<AbortController | null>(null);
  const btc = satsToBTC(sats);

  useEffect(() => () => active.current?.abort(), []);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!btc || active.current) return;
    const controller = new AbortController();
    active.current = controller;
    setBusy(true);
    lockMethod(true);
    setError("");
    try {
      const next = await issueInvoice(channelId, method, Number(sats), controller.signal);
      if (controller.signal.aborted) return;
      if (next.method !== method || next.sats !== Number(sats) || !next.receipt ||
          !Number.isSafeInteger(next.expiresAt) || next.expiresAt * 1000 <= Date.now() || !invoiceUri(next)) {
        throw new Error("Invalid invoice");
      }
      setInvoice(next);
    } catch (err) {
      if (controller.signal.aborted) return;
      active.current = null;
      lockMethod(false);
      setBusy(false);
      setError(err instanceof ViewerApiError && err.status === 429
        ? "Too many requests. Wait a minute before trying again."
        : "Couldn’t create an invoice. Try again in a moment.");
    }
  }

  if (invoice) return <InvoicePayment channelId={channelId} invoice={invoice} />;
  return (
    <form className="bitcoin-invoice" onSubmit={submit}>
      <label className="input-stack">
        Amount in sats
        <input inputMode="numeric" value={sats} disabled={busy} required autoComplete="off"
          placeholder="Enter whole sats" aria-invalid={Boolean(sats && !btc)} aria-describedby="invoice-amount"
          onChange={(event) => setSats(event.target.value)} />
      </label>
      <span id="invoice-amount" className="muted">
        {btc ? `${btc} BTC` : sats ? "Enter a positive amount in whole sats." : "1 BTC = 100,000,000 sats"}
      </span>
      <p>Pay from your wallet. The creator will see your donation once it settles.</p>
      <button type="submit" className="primary-button" disabled={!btc || busy} data-testid="invoice-create">
        {busy ? "Creating invoice…" : "Create invoice"}
      </button>
      {error && <p className="error" role="alert">{error}</p>}
    </form>
  );
}

function InvoicePayment({ channelId, invoice }: { channelId: string; invoice: Invoice }) {
  const [status, setStatus] = useState<InvoiceStatus>("pending");
  const [offline, setOffline] = useState(false);
  const [timedOut, setTimedOut] = useState(false);
  const [copy, setCopy] = useState("");
  const lightning = invoice.method === "lightning";
  const uri = invoiceUri(invoice);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let timer: ReturnType<typeof setTimeout>;
    const expiry = setTimeout(() => setTimedOut(true), Math.max(0, invoice.expiresAt * 1000 - Date.now()));
    let detected = false;
    async function refresh() {
      try {
        const result = await checkInvoice(channelId, invoice.receipt, signal);
        if (signal.aborted) return;
        if (result.status === "processing") detected = true;
        if (detected && result.status === "pending") {
          setStatus("review");
          setOffline(false);
          return;
        }
        setStatus(result.status);
        setOffline(false);
        if (result.status !== "pending" && result.status !== "processing") return;
      } catch (err) {
        if (signal.aborted) return;
        if (err instanceof ViewerApiError && [400, 404, 410].includes(err.status)) {
          setStatus("review");
          setOffline(false);
          return;
        }
        setOffline(true);
      }
      timer = setTimeout(refresh, 5000);
    }
    void refresh();
    return () => {
      controller.abort();
      clearTimeout(timer);
      clearTimeout(expiry);
    };
  }, [channelId, invoice]);

  async function copyInvoice() {
    try {
      await navigator.clipboard.writeText(invoice.destination);
      setCopy(lightning ? "Invoice copied." : `Address copied. Enter exactly ${invoice.sats} sats in your wallet.`);
    } catch {
      setCopy("Select the full payment details above and copy them manually.");
    }
  }

  const elapsed = timedOut && status === "pending";
  return (
    <>
      <strong>{invoice.sats.toLocaleString()} sats · {methodLabel(invoice.method)}</strong>
      <p role="status" data-testid="invoice-status">
        {elapsed ? "Payment window closed. Checking for settlement…" : messages[status]}
      </p>
      {offline && <p role="alert">Can’t check payment yet. Retrying automatically. Check your wallet before paying again.</p>}
      {status === "pending" && !elapsed && uri && (
        <>
          <div className="bitcoin-dialog__request">
            <DonationQRCode value={uri} size={224} label="Invoice QR code" />
          </div>
          <p className="muted">Expires at {new Date(invoice.expiresAt * 1000).toLocaleTimeString()}. Verify the amount and fees in your wallet.</p>
          <code className="bitcoin-invoice__destination" data-testid="invoice-destination" tabIndex={0}>{invoice.destination}</code>
          <div className="bitcoin-dialog__actions">
            <a className="primary-button" href={uri} data-testid="invoice-wallet">Open wallet</a>
            <button type="button" className="secondary-button" onClick={copyInvoice}>{lightning ? "Copy invoice" : "Copy address"}</button>
          </div>
          {copy && <p role="status">{copy}</p>}
        </>
      )}
    </>
  );
}
