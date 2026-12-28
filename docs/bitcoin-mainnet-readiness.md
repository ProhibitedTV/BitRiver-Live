# BTCPay and Lightning preflight

**Release recommendation — keep live checkout off until the intended host
and recipient have been verified.** A green build or an unpaid setup invoice
alone cannot establish that the right wallet received funds. Use the
[connection and recovery guide](bitcoin-invoices.md) alongside this review.

## Before you have a host

Start with the [offline payment check](bitcoin-invoices.md#check-before-starting-a-server).
A new streaming installation should report `OFF`. You can exercise the
[local streaming path](quickstart.md#first-successful-run) independently.
Leave deployment checks open until you know the actual host, network,
release and recipient. Repeat them for each installation. Hardware models
and test-machine results alone cannot establish production capacity.

## What the application checks

| Boundary | Control | Remaining dependency |
| --- | --- | --- |
| Creator to store | Channel owner, operator-approved HTTPS origin, session and browser binding, expiring approval, recipient review and fresh authenticator code | The owner must compare the store ID in BTCPay. An operator binding takes priority. |
| API to BTCPay | No redirect following. Exact create and view permissions scoped to a single store. Recheck on first use, including after restart, and at most one minute of successful caching | Trust in the selected server, DNS, TLS, server administration and the Greenfield response. A change of scope may take up to a minute to be observed. |
| Local storage | AES-GCM for dashboard links, file type and Unix permission checks, no keys in playback or checkout responses | The host can read both the wrapping key and its records. Operator configuration contains a plaintext key. Keep the parent directory private. |
| Wallet handoff | Mainnet address or Lightning envelope, amount due, method and invoice expiry checked before display | The sending wallet validates the Lightning signature and route. Compare the amount, destination and fees there. |
| Confirmation | A viewer receipt authenticates the store, recipient, order, invoice ID, amount, method and deadline. The service checks settled BTC totals against distinct settled payment IDs | BTCPay is the source of truth. The creator feed reads recent matching provider invoices independently of viewer receipts. Reconcile against the store and receiving wallet. |
| Capacity | Per-client creation and polling limits, per-binding creation limit and bounded concurrent provider requests | Limits are local to each API process. Shared addresses share a budget. Check real proxy attribution and capacity before public traffic. |

## Before exposing checkout

Record the release revision, operator, date, test environment and outcome of
each check. Keep credentials, payment requests, personal data, session
material and full URLs with queries out of the record.

- [ ] **Release and network.** Verify the intended API and viewer image
  digests, HTTPS certificate chain, accurate clocks and a single API instance
  for dashboard linking. Confirm the expected BTCPay origin, network, node,
  receiving capacity, backups and on-chain confirmation policy with the
  recipient. Restrict provider access to trusted destinations.
- [ ] **Secrets.** Verify host ownership and permissions from inside the API
  mount. Keep the link key and encrypted records in separately controlled
  backups. Test a matched restore in isolation. Confirm the dedicated store
  grants only the two invoice permissions. Review expiry, rotation, revocation
  and access records with the key owner. See [BTCPay authorization](https://docs.btcpayserver.org/Developers/api/authentication/)
  and [OWASP secret lifecycle guidance](https://cheatsheetseries.owasp.org/cheatsheets/Secrets_Management_Cheat_Sheet.html).
- [ ] **Ingress and logging.** Verify the edge overwrites client address
  headers and only configured proxies are trusted. Preserve the browser
  approval POST. Ensure proxy, application, tracing and support tooling omit
  query strings, bodies, authorization and cookies. Disable shared caching of
  checkout and owner activity. Monitor aggregate 429 and 5xx responses,
  provider availability and confirmation delays.
- [ ] **Rehearsal.** Use a separate test store and test funds. Check that an
  unpaid probe is absent from receipts. Match the payer, BTCPay invoice,
  creator alert and viewer result on a settled Lightning transfer. Refresh
  and reopen the connection after restart. Check that a revoked key stops
  new invoices and that the operator can restore service. Test on-chain
  settlement separately if offering that method.
- [ ] **Decision.** Confirm the intended owner and store again after any
  restore. Review unresolved exceptions and agree who can pause checkout.
  Only after explicit authorization for a live payment, start with a small,
  monitored transfer and reconcile the store and receiving wallet before
  expanding access. Hold rollout on any mismatch.

## If payment status is uncertain

Ask the donor to stop and check the original wallet record. Compare the
invoice, amount, method and settled payments directly in the original
store. Account for partial, overpaid, late, manually changed or delayed
payments there. Do not request a second transfer based on a missing alert.
Resolve refunds separately with the recipient.

For a routing or credential concern, pause the affected binding, revoke
its grant in BTCPay and review existing invoices and recent changes.
Removing a local link does not cancel invoices or revoke the external key.
If the host or wrapping key was exposed, rotate all affected store grants
from a trusted environment and re-enroll after recovery. Check old backups
for superseded links before restoring. Roll back the API and viewer together,
leave checkout off and repeat the checks before resuming.
