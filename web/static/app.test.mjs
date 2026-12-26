import assert from "node:assert/strict";
import test from "node:test";

class FakeClassList {
    constructor() {
        this.items = new Set();
    }

    toggle(name, force) {
        if (force === undefined) {
            if (this.items.has(name)) {
                this.items.delete(name);
                return false;
            }
            this.items.add(name);
            return true;
        }
        if (force) {
            this.items.add(name);
        } else {
            this.items.delete(name);
        }
        return force;
    }
}

class FakeElement {
    constructor(id = "") {
        this.id = id;
        this.children = [];
        this.dataset = {};
        this.attributes = {};
        this.classList = new FakeClassList();
        this.className = "";
        this.textContent = "";
    }

    appendChild(child) {
        this.children.push(child);
        return child;
    }

    append(...nodes) {
        nodes.forEach((node) => this.appendChild(node));
    }

    removeChild(child) {
        const index = this.children.indexOf(child);
        if (index >= 0) {
            this.children.splice(index, 1);
        }
        return child;
    }

    get firstChild() {
        return this.children[0] ?? null;
    }

    setAttribute(name, value) {
        this.attributes[name] = String(value);
    }

    removeAttribute(name) {
        delete this.attributes[name];
    }

    querySelectorAll() {
        return [];
    }

    addEventListener(name, listener) {
        this[name + "Listener"] = listener;
    }
}

function setupDom() {
    const elements = new Map();
    const documentElement = new FakeElement("document");
    const body = new FakeElement("body");
    const getElementById = (id) => {
        if (!elements.has(id)) {
            elements.set(id, new FakeElement(id));
        }
        return elements.get(id);
    };

    globalThis.document = {
        createElement: () => new FakeElement(),
        getElementById,
        querySelectorAll: () => [],
        addEventListener() {},
        documentElement,
        body,
    };
    globalThis.window = {
        matchMedia: () => null,
        location: { pathname: "/", search: "", hash: "", replace() {} },
        confirm: () => true,
    };
    globalThis.localStorage = {
        getItem: () => null,
        setItem: () => {},
    };

    return { elements };
}

test("renderModeration handles partial data payloads", async () => {
    globalThis.__BR_SKIP_INIT__ = true;
    const { elements } = setupDom();

    const moduleUrl = new URL("./app.js", import.meta.url);
    const { renderModeration, __setModerationStateForTest, __setChannelsForTest } = await import(moduleUrl);

    __setChannelsForTest([{ id: "channel-1", title: "Channel 1" }, { id: "channel-2", title: "Channel 2" }]);
    __setModerationStateForTest({
        queue: [
            {
                id: "flag-1",
                channelId: "channel-1",
                channelTitle: "Channel 1",
                flaggedAt: new Date().toISOString(),
            },
        ],
        actions: [],
        appeals: [
            { id: "appeal-1", reason: "please review", status: "open", createdAt: new Date().toISOString() },
        ],
        automod: [
            {
                id: "auto-1",
                channelId: "channel-1",
                channelTitle: "Channel 1",
                message: "Blocked content",
                createdAt: new Date().toISOString(),
            },
        ],
        filters: {
            "channel-1": [
                {
                    id: "filter-1",
                    channelId: "channel-1",
                    kind: "keyword",
                    pattern: "spam",
                    enabled: true,
                    createdAt: new Date().toISOString(),
                    updatedAt: new Date().toISOString(),
                },
            ],
        },
    });

    renderModeration();

    assert.ok(elements.get("moderation-queue").children.length > 0);
    assert.ok(elements.get("moderation-history").children.length > 0);
    assert.ok(elements.get("moderation-appeals").children.length > 0);
    assert.ok(elements.get("moderation-automod").children.length > 0);
    assert.ok(elements.get("moderation-filters").children.length > 0);
});


test("deriveStreamStateChangeReason mirrors creator stream-state semantics", async () => {
    globalThis.__BR_SKIP_INIT__ = true;
    setupDom();

    const moduleUrl = new URL("./app.js", import.meta.url);
    const { deriveStreamStateChangeReason } = await import(moduleUrl);

    assert.equal(deriveStreamStateChangeReason("offline", undefined, { id: "s1", endedAt: new Date().toISOString() }), "Ended normally.");
    assert.equal(deriveStreamStateChangeReason("offline", "session-missing", undefined), "Ingest lost before session details were persisted.");
    assert.equal(
        deriveStreamStateChangeReason("offline", "session-current", { id: "session-other", startedAt: new Date().toISOString() }),
        "Ingest lost: channel session signal is out of sync.",
    );
    assert.equal(deriveStreamStateChangeReason("paused", undefined, undefined), "Unexpected stream state: paused");
});

test("deriveStreamStateChangeReason uses neutral fallback instead of TODO text", async () => {
    globalThis.__BR_SKIP_INIT__ = true;
    setupDom();

    const moduleUrl = new URL("./app.js", import.meta.url);
    const { deriveStreamStateChangeReason } = await import(moduleUrl);

    const reason = deriveStreamStateChangeReason("live", "session-1", { id: "session-1", startedAt: new Date().toISOString() });
    assert.equal(reason, "Reason not yet available");
    assert.equal(reason.includes("TODO"), false);
});

test("broadcast guidance follows the owner, live signal and checks", async () => {
    globalThis.__BR_SKIP_INIT__ = true;
    setupDom();
    const { broadcastStep } = await import("./app.js");
    const ready = { status: "ready", checks: [{ name: "srs", status: "ok" }] };
    const channel = { id: "id/1", title: "Studio", ownerId: "creator", liveState: "offline", streamKey: "private-key" };
    assert.equal(broadcastStep(ready, null).href, undefined);
    assert.equal(broadcastStep(ready, []).href, "/viewer/creator/getting-started");
    assert.equal(broadcastStep(ready, [channel], "other").href, "/viewer/creator/getting-started");
    const step = broadcastStep(ready, [channel], "creator");
    assert.equal(step.href, "/viewer/creator/live/id%2F1");
    assert.doesNotMatch(JSON.stringify(step), /private-key/);
    channel.liveState = "starting";
    assert.match(broadcastStep(ready, [channel]).title, /Waiting/);
    channel.liveState = "live";
    assert.equal(broadcastStep(ready, [channel]).href, "/viewer/channels/id%2F1");
});

test("missing health and service failures never recommend broadcasting", async () => {
    globalThis.__BR_SKIP_INIT__ = true;
    setupDom();
    const { broadcastStep } = await import("./app.js");
    for (const report of [null, { status: "ready", checks: [] }, { error: "unavailable", checks: [] }]) {
        assert.equal(broadcastStep(report, []).href, undefined);
    }
    const report = { status: "down", checks: [
        { name: "chat_queue", status: "degraded" },
        { name: "datastore", status: "down", detail: "sensitive", remediation: "Check Postgres" },
    ] };
    const step = broadcastStep(report, []);
    assert.equal(step.title, "Check Database");
    assert.equal(step.detail, "Check Postgres");
    assert.equal(step.href, undefined);
    report.checks.pop();
    assert.equal(broadcastStep(report, []).title, "Check Chat queue");
});

test("keys are hidden by default, cleared on close and excluded from snapshots", async () => {
    globalThis.__BR_SKIP_INIT__ = true;
    setupDom();
    const { streamKeyControls, snapshotField } = await import("./app.js");
    const row = streamKeyControls("private-key");
    const details = row.children[1];
    const value = details.children[1];
    assert.equal(value.textContent, "");
    details.open = true;
    details.toggleListener();
    assert.equal(value.textContent, "private-key");
    details.open = false;
    details.toggleListener();
    assert.equal(value.textContent, "");
    const snapshot = {
        channels: [{ title: "Demo", streamKey: "private-key" }],
        sessions: [{ originUrl: "private-key", ingestEndpoints: ["private-key"] }],
        status: { checks: [{ status: "down", detail: "private-key" }] },
    };
    const data = JSON.stringify(snapshot, snapshotField);
    assert.doesNotMatch(data, /private-key/);
    assert.match(data, /Demo/);
    assert.match(data, /down/);
});
