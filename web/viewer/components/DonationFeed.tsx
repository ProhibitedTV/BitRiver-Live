"use client";

import { useEffect, useState } from "react";
import { methodLabel, recentDonations, type Receipt } from "../lib/viewer-api-donations";

export function DonationFeed({ channelId }: { channelId: string }) {
  const [receipts, setReceipts] = useState<Receipt[]>();
  const [notice, setNotice] = useState<{ id: string; text: string }>();
  const [offline, setOffline] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const seen = new Set<string>();
    let initialized = false;
    let timer: ReturnType<typeof setTimeout>;
    async function refresh() {
      try {
        const response = await recentDonations(channelId, signal);
        if (signal.aborted) return;
        const rows = Array.from(new Map(response.receipts.map((row) => [row.id, row])).values());
        const incoming = rows.filter((row) => !seen.has(row.id));
        rows.forEach((row) => seen.add(row.id));
        if (initialized && incoming.length) {
          const total = incoming.reduce((sum, row) => sum + row.sats, 0).toLocaleString();
          const source = incoming.length === 1 ? `via ${methodLabel(incoming[0].method)}` : `from ${incoming.length} donations`;
          setNotice({ id: incoming[0].id, text: `${total} sats received ${source}.` });
        }
        initialized = true;
        setReceipts(rows);
        setOffline(false);
      } catch {
        if (signal.aborted) return;
        setOffline(true);
      }
      timer = setTimeout(refresh, 8000);
    }
    void refresh();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [channelId]);

  return (
    <section className="creator-donations" aria-labelledby="creator-donations-title" data-testid="creator-donations">
      <h2 id="creator-donations-title">Bitcoin donations</h2>
      <p className="muted">Settled invoices only · {offline ? "Updates paused. Retrying…" : "Updates automatically"}</p>
      <div role="status" aria-atomic="true" data-testid="donation-notice">
        {notice && <strong key={notice.id}>{notice.text}</strong>}
      </div>
      {!receipts?.length && !offline && (
        <p>{receipts ? "No confirmed donations yet." : "Checking for payments…"}</p>
      )}
      {Boolean(receipts?.length) && (
        <ul aria-label="Recent donations" tabIndex={0}>
          {receipts?.map((row) => (
            <li key={row.id}>
              <strong>{row.sats.toLocaleString()} sats</strong>
              <span>{methodLabel(row.method)}</span>
              <time dateTime={new Date(row.receivedAt * 1000).toISOString()}>
                {new Date(row.receivedAt * 1000).toLocaleString()}
              </time>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
