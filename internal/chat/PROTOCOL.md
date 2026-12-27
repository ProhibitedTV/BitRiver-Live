# Chat Gateway Protocol

The chat gateway exposes a WebSocket endpoint under `/api/chat/ws`. The
connection **must** be established with a valid BitRiver Live session cookie; the
existing session middleware attaches the authenticated user to the request
context prior to the upgrade.

## Client messages

All messages are JSON encoded. The following commands are available:

| Type             | Required fields                              | Description |
| ---------------- | -------------------------------------------- | ----------- |
| `join`           | `channelId`                                  | Subscribe the connection to a channel room. Must be called before sending chat or moderation commands. |
| `leave`          | `channelId`                                  | Unsubscribe this connection from the room. |
| `message`        | `channelId`, `content`                       | Submit a chat message on behalf of the authenticated user. |
| `timeout`        | `channelId`, `targetId`, `durationMs`        | Issue a timeout in milliseconds against another user. `reason` is optional. Only channel owners, admins, and moderators are allowed to moderate. |
| `remove_timeout` | `channelId`, `targetId`                      | Clear an active timeout. |
| `ban`            | `channelId`, `targetId`                      | Ban a user from joining chat. `reason` is optional. |
| `unban`          | `channelId`, `targetId`                      | Lift a previously issued ban. |
| `report`         | `channelId`, `targetId`, `reason`            | Submit a moderation report. `messageId` and `evidenceUrl` are optional. |

Unknown commands yield an `error` response without closing the connection.
The server enforces moderation permissions; clients must not rely on hidden UI
as authorization.

## Viewer slash commands

The Next.js viewer maps moderator slash commands onto the WebSocket commands
above when the live chat socket is connected:

| Command | Behavior |
| ------- | -------- |
| `/timeout <user> <duration> [reason]` | Sends `timeout`. Durations accept `ms`, `s`, `m`, `h`, and `d`; bare numbers are seconds. |
| `/ban <user> [reason]` | Sends `ban`. |
| `/unban <user>` | Sends `unban`. |
| `/remove_timeout <user>` or `/untimeout <user>` | Sends `remove_timeout`. |
| `/clear` | Clears the local viewer transcript only. It does not delete room history or emit a room event. |

Slash command targets should use stable user IDs when possible. The viewer may
resolve visible display names from the current transcript, but ambiguous or
unknown names are sent as typed and rejected by the backend if invalid.

Send `/me waves` as a regular authenticated `message`. The full text, including
the prefix, counts toward the 500-character limit and passes through the same
filters and persistence queue. The gateway and REST history add `action: true`
for a literal `/me ` prefix with nonempty text, including matching older rows.
Treat it as plain text attributed to the sender. Clients cannot assign this
flag to another user's message. A bare `/me` is rejected.

### Removing a saved message

A channel owner or administrator can use the existing
`DELETE /api/channels/{channelId}/chat/{messageId}` from the admin console.
There is no socket deletion command. Only a successful storage deletion
produces a room event with `type: "message_deleted"`, `occurredAt` and
`deleted: { "channelId": "room", "messageId": "id" }`. Remove that ID from
that room only. Ignore duplicates. The notification contains no message text,
is never queued for persistence and has no history row. Polling clients see the
updated transcript on their next read. If the message is still queued, retry
from the console once it appears in saved history.

## Server envelopes

Responses from the server also use JSON:

- `{"type":"ack","event":<Event>}` confirms a command that generated an
  immediate result. Join acknowledgements omit `event`.
- `{"type":"event","event":<Event>}` broadcasts room events to subscribed
  clients.
- `{"type":"error","error":"..."}` reports validation failures or rejected
  commands.

The `<Event>` object always carries `type` and `occurredAt`. Existing clients
that only understand `message`, `moderation`, `report`, or `automod` can ignore
new event types.

## Event shapes

### Message

`message` events carry the persisted transcript payload plus optional safe
author metadata:

```json
{
  "type": "message",
  "occurredAt": "2026-07-09T17:30:00Z",
  "message": {
    "id": "msg_123",
    "channelId": "channel_123",
    "userId": "user_123",
    "user": {
      "id": "user_123",
      "displayName": "RiverFan",
      "role": "viewer",
      "badges": [{ "id": "broadcaster", "label": "Broadcaster" }]
    },
    "content": "hello room",
    "createdAt": "2026-07-09T17:30:00Z"
  }
}
```

`message.user` is additive. Older clients can continue using `message.userId`.
Roles are normalized to one of `owner`, `admin`, `moderator`, `broadcaster`, or
`viewer` with stable badge IDs for compact rendering.

### Presence

After a successful `join`, the joining connection receives a
`presence_snapshot` event:

```json
{
  "type": "presence_snapshot",
  "occurredAt": "2026-07-09T17:30:00Z",
  "presence": {
    "channelId": "channel_123",
    "users": [
      {
        "id": "user_123",
        "displayName": "RiverFan",
        "role": "viewer",
        "badges": []
      }
    ],
    "viewerCount": 2,
    "chatterCount": 1
  }
}
```

When the first active connection for a user joins a room, other room clients
receive `presence_join`. When that user's final active connection leaves,
remaining room clients receive `presence_leave`:

```json
{
  "type": "presence_join",
  "occurredAt": "2026-07-09T17:30:00Z",
  "presence": {
    "channelId": "channel_123",
    "user": {
      "id": "user_456",
      "displayName": "ModOne",
      "role": "moderator",
      "badges": [{ "id": "moderator", "label": "Moderator" }]
    },
    "viewerCount": 3,
    "chatterCount": 2
  }
}
```

`viewerCount` is the active WebSocket connection count for the chat room.
`chatterCount` is the de-duplicated authenticated user count. A user with
multiple tabs counts once in `users` and `chatterCount`. When an additional
tab opens or closes while the user remains connected, other sockets receive
`presence_counts` with only `channelId`, `viewerCount` and `chatterCount` in
the presence payload. Keep the roster intact and update only the totals.

Presence is live transport state only. It is not persisted as transcript
history and should not be used as an audit record.

The existing channel chat history response retains `userId`. The optional
`user` object matches live message identity fields. History reflects current
display names and roles. It does not store a profile snapshot.

### System Events

Backend services can broadcast room notices with `system` events:

```json
{
  "type": "system",
  "occurredAt": "2026-07-09T17:30:00Z",
  "system": {
    "id": "notice_123",
    "channelId": "channel_123",
    "kind": "stream_live",
    "message": "The stream is live.",
    "createdAt": "2026-07-09T17:30:00Z"
  }
}
```

Stream notices use only the fields above. The server emits `stream_live`
after a successful start and `stream_offline` after a successful stop.
Both `occurredAt` and `createdAt` use the stored start or end time in UTC.
The notice ID is independent of the channel key and session ID. Clients
order by `occurredAt` and deduplicate by the notice ID.

Delivery is best effort to current subscribers. The single-host worker
remembers the latest transition per channel in memory and skips repeated
or older transitions. A full queue or broadcast error is logged and does
not roll back the stream. Notices are never stored in transcript history.
Use the channel's live state after reconnecting. Other system notices can
include actor and target metadata when appropriate.

### Moderation, reports, and automod

Each WebSocket event retains its type and `occurredAt`. The server projects
the payload before delivery. Staff means the current channel owner or an
account with the admin or moderator role. A missing lookup denies detail.
Reconnect after granting a role. Revocations apply to the next privileged
command or event, including on a previously opened socket.

| Event | Ordinary room members | Staff additions | Kept out of room delivery |
| --- | --- | --- | --- |
| `moderation` | Channel ID and action (timeout, remove_timeout, ban or unban) | Actor ID, target ID, optional reason and expiry | No other account fields |
| `report` | No event | Report ID, channel ID, status, target ID, optional message ID, reason and creation time | Reporter ID and evidence URL |
| `automod` | No event | Action ID, channel ID, affected user ID, action and creation time | Rejected text and filter ID, kind and pattern |

The reporting socket gets a private `ack` with report ID, channel ID,
status and creation time. The message author still receives the direct
rejection error. Full records stay in the existing moderation and audit
path. Upgrade clients to accept missing fields and missing staff-only
events. Use the authorized moderation API for case review. No command or
persistence format change is required.

## Lightweight JS client

A minimal browser-friendly client lives in `/web/static/chat-client.js` and
exposes helpers to:

- establish the WebSocket connection with automatic re-connects,
- join/leave channel rooms,
- emit chat messages and moderation commands, and
- register callbacks for inbound events and errors.

The admin dashboard (`app.js`) consumes this helper, and the viewer UI uses the
same server envelopes for live chat alongside the broadcast.
