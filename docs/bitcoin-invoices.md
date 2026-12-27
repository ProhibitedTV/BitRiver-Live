# Lightning and confirmed Bitcoin donations

Creators receive payments through their own [BTCPay Server store](https://docs.btcpayserver.org/Developers/api/).
BitRiver creates invoices and checks settlement over HTTPS. Your wallet or
Lightning node handles funds. No wallet seed, spending key, webhook or public
callback is needed. Keep the store API key private.

## Connect a channel

1. Confirm the intended channel and recipient with its owner. Get the channel
   ID from the channel URL. Open `/api/channels/{id}/playback` on the BitRiver
   API and copy `channel.id` and `channel.ownerId`. A change of owner disables
   that binding. Review the destination before enabling a new owner.
2. Use a dedicated mainnet store per recipient. Enable Lightning (`BTC-LN`)
   and, if desired, Bitcoin on-chain (`BTC-CHAIN`). Configure the store's
   settlement policy for on-chain payments. Disable extra invoice fees and
   payment tolerance. BitRiver requires the exact requested amount due.
3. Create a [Greenfield API key](https://docs.btcpayserver.org/API/Greenfield/v1/)
   restricted to that store with only `btcpay.store.cancreateinvoice` and
   `btcpay.store.canviewinvoices`. The latter can read other store invoices.
   Check that the server supports invoice queries with `includePaymentMethods`.
4. On the host, privately create `deploy/data/btcpay-stores.json` in the
   existing API data directory. The API reads
   `/var/lib/bitriver-live/btcpay-stores.json` on startup. Replace the example
   values below. Use an HTTPS origin without a path, query or credentials.
   Keep this file and its backups accessible only to the operator and API
   process. For example, use mode `0600` owned by the API container's host
   UID (default 65532, or the host UID on managed installations). Never put
   the key in Profile, the viewer, source control, screenshots or support logs.

```json
[
  {
    "channelId": "CHANNEL_ID",
    "ownerId": "OWNER_ID",
    "serverUrl": "https://pay.example.org",
    "storeId": "STORE_ID",
    "apiKey": "REPLACE_WITH_RESTRICTED_KEY",
    "methods": ["lightning", "onchain"]
  }
]
```

Use one entry per channel. The first method is selected by default.
Omitting `methods` enables only Lightning. With the paired API and viewer
installed, restart the API from the repository root with
`docker compose --env-file .env -f deploy/docker-compose.yml restart bitriver-live`.
A missing file leaves invoicing off. An invalid file disables the entire list
and produces a startup warning. No environment or Compose edits are needed.

## Verify without paying

Open the channel signed out. Choose **Donate Bitcoin**, enter whole sats and
select **Create invoice**. Confirm the invoice appears in the intended store
with the expected method, amount and expiry. The QR and **Open wallet** share
one payment request. Lightning uses a [BOLT 11 invoice](https://github.com/lightning/bolts/blob/master/11-payment-encoding.md).
**Copy invoice** copies the Lightning invoice. On-chain, **Copy address**
copies only the address, so enter the displayed amount separately. Check the
recipient, amount and fee in the wallet before approving any payment.

Leave the test invoice unpaid. It must never appear in the creator's
**Live → Bitcoin donations** list. A real settlement must be checked against
the creator's store to qualify a live deployment. Never manually mark an
invoice paid to test this flow.

## What counts as a confirmation

- While the dialog is open, payment status refreshes about every five seconds.
  Processing means a payment has been detected. Wait for settlement. If
  connectivity drops, the dialog retries automatically. Closing it stops
  viewer checks. Check your wallet before creating a replacement invoice.
- While the owner has **Live** open, the page checks about every eight seconds.
  It loads recent history, then announces new receipts with amount and method.
  This is a live view of up to 50 recent settled store invoices for that
  channel and owner. Background tabs may refresh more slowly. Use the store
  for complete history, reconciliation and payments received while offline.
- The API requires matching store, channel, owner, method, BTC amount,
  settled invoice and settled payment evidence. It displays fully covered
  overpayments at the amount paid. Archived, manually marked, partial, late
  or invalid payments do not produce a confirmation. Review exceptions in
  BTCPay. Static profile addresses and **Record a tip** cannot generate alerts.
- Playback advertises only `donationMethods`. Under
  `/api/channels/{id}/monetization/donations`, guests can POST JSON
  `{"method":"lightning","sats":500}` to create an invoice and POST
  `{"receipt":"…"}` to the `/status` suffix to read its status. Keep the
  returned receipt private. GET on the collection is owner-only. Signed-in
  cookie requests retain BitRiver's CSRF checks. Creation is limited to 60
  attempts per channel per minute per API instance.

## Disable or rotate

Remove the channel entry, or remove the file for the last channel, and
restart the API. To rotate a key, replace the key, restart and revoke the old
key in BTCPay. Old status tokens then stop working. Keep monitoring already
issued invoices in the store. Disabling checkout does not cancel them.
Profile addresses are managed separately. If rolling back, restore the
previous paired API and viewer. There is no database migration.
