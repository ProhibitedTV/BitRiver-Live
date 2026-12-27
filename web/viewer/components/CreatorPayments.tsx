"use client";

import Link from "next/link";
import { useEffect, useState, type FormEvent } from "react";
import { ViewerApiError } from "../lib/viewer-api-core";
import type { ManagedChannel } from "../lib/viewer-api-types";
import { beginStoreApproval, changeStore, storeInfo, type StoreInfo } from "../lib/viewer-api-donations";
import { Button, buttonClassName } from "./ui/Button";

type Channel = Pick<ManagedChannel, "id" | "title">;

export function CreatorPayments({ channels, signOut }: { channels: Channel[]; signOut: () => Promise<void> }) {
  const [selected, setSelected] = useState("");
  const channel = channels.find(({ id }) => id === selected) ?? channels[0];
  if (!channel) return null;

  return (
    <article className="creator-overview-card creator-payments" data-testid="creator-payments">
      <span className="page-eyebrow">Donations</span>
      <h2>Lightning payments</h2>
      {channels.length > 1 ? (
        <label className="input-stack">
          Payment channel
          <select value={channel.id} onChange={(event) => setSelected(event.target.value)}>
            {channels.map(({ id, title }) => <option key={id} value={id}>{title}</option>)}
          </select>
        </label>
      ) : <strong>{channel.title}</strong>}
      <StoreSettings key={channel.id} channelId={channel.id} signOut={signOut} />
    </article>
  );
}

function StoreSettings({ channelId, signOut }: { channelId: string; signOut: () => Promise<void> }) {
  const [info, setInfo] = useState<StoreInfo>();
  const [selected, setSelected] = useState("");
  const [approval, setApproval] = useState("");
  const [remove, setRemove] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [reload, setReload] = useState(0);
  const phase = info?.phase;
  const waiting = phase === "waiting" || phase === "checking";
  const server = info?.servers?.includes(selected) ? selected : info?.servers?.[0];

  useEffect(() => {
    if (busy || (phase && !waiting)) return;
    const controller = new AbortController();
    const { signal } = controller;
    let timer: ReturnType<typeof setTimeout>;
    async function read() {
      try {
        const next = await storeInfo(channelId, signal);
        if (signal.aborted) return;
        setInfo(next);
        setError("");
        if (next.phase !== "waiting" && next.phase !== "checking") return;
        timer = setTimeout(read, 2500);
      } catch {
        if (!signal.aborted) setError("Can’t check the connection right now. Refresh to try again.");
      }
    }
    void read();
    return () => { controller.abort(); clearTimeout(timer); };
  }, [channelId, busy, phase, waiting, reload]);

  function refresh() {
    setInfo(undefined);
    setRemove(false);
    setError("");
    setReload((value) => value + 1);
  }

  async function begin() {
    if (!server || busy) return;
    const tab = window.open("about:blank", "_blank");
    if (tab) tab.opener = null;
    setBusy(true);
    setError("");
    try {
      const url = await beginStoreApproval(channelId, server);
      setApproval(url);
      setInfo({ phase: "waiting", server });
      if (tab) tab.location.replace(url);
    } catch {
      tab?.close();
      setError("Couldn’t start BTCPay approval. Check the server or try again later.");
    } finally {
      setBusy(false);
    }
  }

  async function update(action: "activate" | "cancel" | "disconnect", code?: string) {
    if (!info?.reference || busy) return;
    setBusy(true);
    setError("");
    try {
      setInfo(await changeStore(channelId, action, info.reference, code));
      setApproval("");
      setRemove(false);
    } catch (err) {
      const status = err instanceof ViewerApiError ? err.status : 0;
      if (status === 403) setError("Wait for a fresh BitRiver authenticator code and try again.");
      else if (status === 429) setError("Too many attempts. Wait a few minutes before trying again.");
      else setError("Couldn’t confirm the change. Refresh to see the current connection.");
    } finally {
      setBusy(false);
    }
  }

  const connected = phase === "connected";
  return (
    <>
      {!info && !error && <p role="status">Checking connection…</p>}
      {phase === "enrollment" && (
        <>
          <strong>Set up your BitRiver authenticator</strong>
          <p>Sign out, then sign back in to finish authenticator setup. Return to Creator to connect your store.</p>
          <Button variant="secondary" onClick={() => void signOut()} data-testid="store-enroll">Sign out for setup</Button>
        </>
      )}
      {phase === "disabled" && (
        <p>Ask your operator to enable your BTCPay server. You can still add an untracked Bitcoin address in <Link href="/profile">Profile</Link>.</p>
      )}
      {phase === "managed" && <p>Your operator manages this channel’s invoices. Contact them to change the store.</p>}
      {phase === "available" && server && (
        <>
          <p>Choose one store in BTCPay. Allow invoice creation and viewing only. BitRiver will check an unpaid 1,000 sat invoice.</p>
          {info?.servers && info.servers.length > 1 ? (
            <label className="input-stack">BTCPay server
              <select value={server} onChange={(event) => setSelected(event.target.value)}>
                {info.servers.map((origin) => <option key={origin}>{origin}</option>)}
              </select>
            </label>
          ) : <code>{server}</code>}
          <Button onClick={begin} disabled={busy} data-testid="store-connect">Connect BTCPay</Button>
        </>
      )}
      {waiting && (
        <div className="creator-payments__panel" role="status">
          {phase === "waiting" ? (
            <>
              <p>Approve one store in the BTCPay tab, then return here within 10 minutes.</p>
              {approval && <a href={approval} target="_blank" rel="noopener noreferrer">Open BTCPay approval</a>}
            </>
          ) : <p>Checking permissions and Lightning invoicing…</p>}
        </div>
      )}
      {phase === "failed" && (
        <p role="alert">Store check failed. Check that Lightning is enabled and grant only create and view invoice access for one store. Revoke the unused key in BTCPay before retrying.</p>
      )}
      {(phase === "ready" || connected) && (
        <div className="creator-payments__panel" role="status" data-testid="store-recipient">
          <strong>{connected ? "Lightning enabled" : "Invoice check passed"}</strong>
          <span>{info?.server}</span>
          <span>Store ID <code>{info?.storeId}</code></span>
        </div>
      )}
      {phase === "ready" && <p>Match the store ID with BTCPay before activating. No payment has been sent.</p>}
      {connected && !remove && (
        <>
          <p>To check settlement, open Live and watch for a paid invoice. Opening checkout alone sends no funds.</p>
          <div className="creator-overview-card__actions">
            <Link className={buttonClassName()} href={`/creator/live/${channelId}`}>View receipts</Link>
            <Link className={buttonClassName("secondary")} href={`/channels/${channelId}`} target="_blank" rel="noopener noreferrer">Open channel</Link>
            <Button variant="secondary" onClick={() => setRemove(true)}>Disconnect store</Button>
          </div>
        </>
      )}
      {remove && connected && (
        <p>New invoices will stop. Existing invoices can still settle in BTCPay. Revoke the API key there after disconnecting.</p>
      )}
      {(phase === "ready" || (connected && remove)) && (
        <ConfirmStore busy={busy} remove={remove} onConfirm={(code) => update(remove ? "disconnect" : "activate", code)} />
      )}
      {(waiting || phase === "failed" || phase === "ready" || remove) && (
        <Button variant="secondary" disabled={busy || !info?.reference}
          onClick={() => remove ? setRemove(false) : void update("cancel")}>
          {phase === "failed" ? "Start over" : "Cancel"}
        </Button>
      )}
      {error && <><p role="alert">{error}</p><Button variant="secondary" onClick={refresh}>Refresh connection</Button></>}
    </>
  );
}

function ConfirmStore({ busy, remove, onConfirm }: { busy: boolean; remove: boolean; onConfirm: (code: string) => void }) {
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = event.currentTarget;
    const code = String(new FormData(form).get("code") ?? "");
    form.reset();
    onConfirm(code);
  }
  return (
    <form className="creator-payments__confirmation" onSubmit={submit}>
      <label className="input-stack">
        BitRiver authenticator code
        <input required type="text" inputMode="numeric" pattern="[0-9]{6}" maxLength={6} name="code"
          autoComplete="one-time-code" placeholder="6 digits" disabled={busy} />
      </label>
      <Button type="submit" disabled={busy} data-testid="store-confirm">
        {remove ? "Confirm disconnect" : "Activate Lightning"}
      </Button>
    </form>
  );
}
