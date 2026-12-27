"use client";

import { useRef, useState } from "react";
import type { CryptoAddress, DonationMethod } from "../lib/viewer-api-types";
import { bitcoinRequest } from "../lib/bitcoin";
import { methodLabel } from "../lib/viewer-api-donations";
import { DonationQRCode } from "./DonationQRCode";
import { InvoiceCheckout } from "./InvoiceCheckout";

type Props = {
  creator: string;
  channelId: string;
  methods?: DonationMethod[];
  destinations: CryptoAddress[];
};

export function BitcoinDonation({ creator, channelId, methods = [], destinations }: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [open, setOpen] = useState(false);
  const [locked, setLocked] = useState(false);
  const [method, setMethod] = useState<DonationMethod | "direct">(methods[0] ?? "direct");
  const choices = [...methods, ...(destinations.length ? ["direct" as const] : [])];
  const label = (value: typeof method) => value === "direct" ? "On-chain · untracked" : methodLabel(value);

  if (!choices.length) return null;
  return (
    <>
      <button type="button" className="pill-action bitcoin-trigger" aria-haspopup="dialog"
        data-testid="donate-bitcoin" onClick={() => { setOpen(true); dialog.current?.showModal(); }}>
        <span aria-hidden="true">₿</span> Donate Bitcoin
      </button>
      <dialog ref={dialog} className="bitcoin-dialog" aria-labelledby="bitcoin-title"
        onClose={() => {
          setOpen(false);
          setLocked(false);
          setMethod(choices[0]);
        }}>
        <div className="bitcoin-dialog__content">
          <div className="bitcoin-dialog__heading">
            <div>
              <span className="bitcoin-dialog__network">Bitcoin mainnet · {label(method)}</span>
              <h2 id="bitcoin-title">Donate to {creator}</h2>
            </div>
            <button type="button" className="ghost-button" aria-label="Close Bitcoin donation"
              onClick={() => dialog.current?.close()}>×</button>
          </div>
          {choices.length > 1 && !locked && (
            <label className="input-stack">
              Payment method
              <select value={method} onChange={(event) => setMethod(event.target.value as typeof method)}>
                {choices.map((choice) => <option key={choice} value={choice}>{label(choice)}</option>)}
              </select>
            </label>
          )}
          {open && (method === "direct" ? <DirectPayment destinations={destinations} /> :
            <InvoiceCheckout key={method} channelId={channelId} method={method} lockMethod={setLocked} />)}
        </div>
      </dialog>
    </>
  );
}

function DirectPayment({ destinations }: { destinations: CryptoAddress[] }) {
  const [selected, setSelected] = useState(destinations[0]?.address ?? "");
  const [sats, setSats] = useState("");
  const [copyStatus, setCopyStatus] = useState("");
  const destination = destinations.find((item) => item.address === selected);
  const request = destination && bitcoinRequest(destination.address, sats);

  async function copyAddress() {
    try {
      await navigator.clipboard.writeText(selected);
      setCopyStatus("Address copied. Enter the amount in your wallet.");
    } catch {
      setCopyStatus("Select the full address above and copy it manually.");
    }
  }

  if (!destination) return null;
  return (
    <>
      {destinations.length > 1 && (
        <label className="input-stack">
          Receiving address
          <select value={selected} onChange={(event) => {
            setSelected(event.target.value);
            setCopyStatus("");
          }}>
            {destinations.map(({ address, note }, index) => (
              <option value={address} key={address}>
                {note || `Address ${index + 1}`} · {address.slice(0, 6)}…{address.slice(-6)}
              </option>
            ))}
          </select>
        </label>
      )}
      <div className="bitcoin-dialog__request">
        {request ? (
          <DonationQRCode value={request.uri} size={208} label="Bitcoin payment QR code" />
        ) : <p className="error" role="alert">Enter a valid amount in whole sats greater than zero, or leave it blank.</p>}
      </div>
      <div className="input-stack">
        <label htmlFor="bitcoin-sats">Amount in sats (optional)</label>
        <input id="bitcoin-sats" inputMode="numeric" autoComplete="off" value={sats}
          placeholder="Choose in your wallet" aria-invalid={!request}
          aria-describedby="bitcoin-equivalent" onChange={(event) => {
            setSats(event.target.value);
            setCopyStatus("");
          }} />
        <span className="muted" id="bitcoin-equivalent" aria-live="polite">
          {request?.btc ? `${request.btc} BTC` : "1 BTC = 100,000,000 sats"}
        </span>
      </div>
      <code data-testid="bitcoin-destination">{selected}</code>
      <div className="bitcoin-dialog__actions">
        {request && <a className="primary-button" href={request.uri} data-testid="bitcoin-wallet">Open wallet</a>}
        <button type="button" className="secondary-button" onClick={copyAddress}>Copy address</button>
      </div>
      {copyStatus && <p role="status">{copyStatus}</p>}
      <p className="muted">Scan the code or open your wallet. Check the address, amount and network fee before confirming. BitRiver never receives or verifies this payment.</p>
    </>
  );
}
