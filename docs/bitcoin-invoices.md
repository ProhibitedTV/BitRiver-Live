# Lightning and confirmed Bitcoin donations

Creators receive payments through their own [BTCPay Server store](https://docs.btcpayserver.org/Developers/api/).
BitRiver creates invoices and checks settlement over HTTPS. Your wallet or
Lightning node handles funds. Dashboard linking uses a single browser approval
callback. Settlement is polled without payment webhooks. Keep the store API
key private. Never provide a wallet seed or spending key to BitRiver.

Before live use, complete the [mainnet preflight](bitcoin-mainnet-readiness.md).

## Check before starting a server

Streaming works without a public domain, wallet or BTCPay store on a
private test installation. To keep invoice payments off on a new host,
leave both `deploy/data/btcpay-stores.json` and
`deploy/data/btcpay-connect.json` absent. Direct Bitcoin addresses on
creator profiles are separate.

From a current source checkout, run the optional check before starting
Docker or generating an environment file. The published RC23 package
predates this feature.

```sh
go run ./cmd/bitriver doctor --payments
```

| Local result | Meaning | Next step |
| --- | --- | --- |
| `OFF` | Neither invoice settings file was found. | Continue with [streaming setup](quickstart.md). Review retained links before re-enabling a previous installation. |
| `SETUP` | Dashboard linking is configured, with no eligible store bindings. | If this is intentional, check the approved servers. The API initializes missing storage at first startup. |
| `CONFIGURED` | The files contain one or more eligible bindings. | Confirm the host, recipients and provider separately before exposing checkout. |
| `INVALID` | A path, setting, permission or saved link needs attention. | Correct the reported issue. Other bindings could still be active. Preserve existing keys and records. |

The default check uses the stock Compose mount at `deploy/data`. A fresh
checkout can lack that folder. For a custom mount, pass the existing API
data directory explicitly. For example, from a checkout with that folder
already present, run `go run ./cmd/bitriver doctor --payments --data-dir ./deploy/data --json`.
A missing explicit directory is an error. JSON uses lowercase states and
reports counts without hostnames, channel IDs or keys. An invalid check
returns a nonzero exit code.

Use a trusted installation and the account responsible for the files.
The check reads local credentials to validate configured stores and opens
encrypted links only when creator setup is configured. It never writes
files, starts services, calls BTCPay or creates invoices. Removing a server
from the allowlist or configuring an operator binding can leave saved links
inactive. The check flags a key without its link folder for restore review.

**A local result cannot verify a running process.** Changes to settings
take effect on API startup. Verify the actual mount, permissions inside the
container, channel ownership, key grants and settlement separately. Use
[the host checklist](bitcoin-mainnet-readiness.md) once you have a target.

## Connect from Creator

After the operator enables your server, open **Creator → Lightning payments**.
Choose the channel you own, then the BTCPay server if several are available.
If you just created your first channel and have no authenticator, select
**Sign out for setup**, sign back in and complete BitRiver enrollment.
Return to Creator before requesting store access.

1. Choose **Connect BTCPay**. In the new BTCPay tab, sign in, select one
   store and authorize only **Create an invoice** and **View invoices** for
   that store. Use a dedicated store because invoice access covers its
   other invoices too. You never need to paste an API key or wallet secret.
2. Return to the original Creator tab in the same browser within ten minutes.
   BitRiver checks the key with the approved server, creates an unpaid
   **1,000 sat** Lightning invoice and reads it back. Leave it unpaid. The
   probe is excluded from donation history. This checks invoicing only.
3. Match the exact server and store ID against your BTCPay dashboard.
   Enter a fresh six-digit **BitRiver** authenticator code and choose
   **Activate Lightning**. If you just signed in, wait for a new code.
   Recovery codes cannot authorize a recipient change.
4. Select **View receipts** for the Live feed. **Open channel** opens a
   separate tab for checkout. For an unpaid check, stop before approving
   any wallet payment. For an actual donation, compare the amount and
   recipient in the wallet and check the settled invoice in BTCPay against
   the confirmation in both tabs. A fee may apply. Real payments move funds.

Only the owner can manage this connection. A store managed by the operator
cannot be replaced in Creator. To change your own store, choose **Disconnect
store**, use a fresh code and confirm. This removes the local binding.
**Revoke the key in BTCPay** as well, including after abandoning an approval
or a failed check. Monitor open invoices in the old store until they expire
or settle. Reconnect to renew an expired or revoked grant.

## Enable dashboard connections once per host

Use the existing private API data mount. On the host, create
`deploy/data/btcpay-connect.json` with the public HTTPS origin of the
BitRiver **API** and a short list of BTCPay servers you administer or trust.

```json
{
  "apiOrigin": "https://live.example.org",
  "servers": ["https://pay.example.org"]
}
```

- Use exact HTTPS origins without paths, trailing slashes or credentials.
  Keep the API and BTCPay on separate origins. Expose the API and viewer
  on the same site so the secure browser cookie survives the return trip.
  Route `POST /api/btcpay/authorize` to the API unchanged. Preserve the
  query, form, Origin and Fetch Metadata headers. Do not log request bodies,
  cookies, query strings, or authorization headers. No wildcard CORS rule
  or public payment webhook is needed.
- Enable mainnet Lightning in the store with no invoice surcharge or
  tolerance. Use a BTCPay version supporting [interactive authorization](https://docs.btcpayserver.org/Developers/api/authentication/),
  `GET /api/v1/api-keys/current` and payment evidence on invoice reads.
  Restrict API egress to trusted providers where practical. Redirects are
  refused. Creators select from the configured list only.
- Let the API UID write to the data directory. Restart with
  `docker compose --env-file .env -f deploy/docker-compose.yml restart bitriver-live`.
  Dashboard connections are optional and intended for one API instance.
  Pending approvals are discarded on restart, replacement or after ten
  minutes, even if nobody revisits the dashboard. Revoke unused keys in
  BTCPay. An unavailable or invalid setup
  disables dashboard linking. Valid operator-managed bindings remain usable.
- The API creates `deploy/data/btcpay-links.key` and encrypted records in
  `deploy/data/btcpay-links/`. Protect the directory and key with host
  permissions. Keep the key backup separate from the records. Encryption
  does not protect against a host compromise or someone reading both.
  Restore matching files together. A missing key or unreadable binding
  disables dashboard connections. Revoke exposed keys directly in BTCPay.
- To pause self-service, remove the connection settings and restart.
  Removing an origin suspends its links. Restoring it can reactivate those
  links. Revoke old grants before restoring a backup or changing recipients.

## Check access before upgrading

- Use regular files. Symlinks for the settings, link key, link directory
  or records are rejected. On Unix, give the API user exclusive access to
  `btcpay-stores.json`, `btcpay-links.key` and individual link files (0600).
  Use 0700 for `btcpay-links/`. The public allowlist `btcpay-connect.json`
  can be 0644 but must not be group or world writable. Confirm these modes
  as seen by the API container. On native Windows, restrict access with
  host ACLs. Protect the parent data directory on every host.
- Both types of connection require `GET /api/v1/api-keys/current`. BitRiver
  checks the two invoice permissions against the exact store before first
  use and again on use after one minute. Failed checks stop requests. The
  API briefly caches a failure for five seconds. A provider 401 or 403
  invalidates the previous success. Playback may still list the configured
  method while the provider is unavailable.
- Install the API and viewer together. Earlier status receipts cannot be
  used after this upgrade. Let existing invoices finish or reconcile them
  in BTCPay. Avoid resending funds when a status check stops working.

## Operator-managed Lightning or on-chain invoices

Use this alternative when an operator handles the binding or needs tracked
on-chain payments. These entries take priority over dashboard connections.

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
A missing operator file leaves dashboard connections available. An invalid operator file disables all invoicing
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
  settled invoice and distinct, identified settled payments. It displays fully covered
  overpayments at the amount paid. Archived, manually marked, partial, late
  or invalid payments do not produce a confirmation. Review exceptions in
  BTCPay. Static profile addresses and **Record a tip** cannot generate alerts.
- Playback advertises only `donationMethods`. Under
  `/api/channels/{id}/monetization/donations`, guests can POST JSON
  `{"method":"lightning","sats":500}` to create an invoice and POST
  `{"receipt":"…"}` to the `/status` suffix to read its status. Keep the
  returned receipt private. It binds the original invoice and recipient to
  the amount and method for 24 hours. This does not extend the payment
  window. Expired status access requires review in BTCPay. GET on the
  collection is owner-only. Signed-in cookie requests retain CSRF checks.
- Each API instance limits a client IP across channels to 10 creation
  requests and 120 status requests per fixed minute. Client limits return
  HTTP 429 and `Retry-After`. The table holds 8,192 client addresses and
  temporarily refuses new clients when full. Configure trusted proxies
  carefully to avoid pooling every viewer under one address. The channel
  limit of 60 creation attempts per minute and 16 concurrent provider
  calls per binding still applies.

## Disable or rotate an operator binding

Remove the channel entry, or remove the file for the last channel, and
restart the API. To rotate a key, replace the key, restart and revoke the old
key in BTCPay. Old status tokens then stop working. Keep monitoring already
issued invoices in the store. Disabling checkout does not cancel them.
Profile addresses are managed separately. If rolling back, restore the
previous paired API and viewer. There is no database migration.
