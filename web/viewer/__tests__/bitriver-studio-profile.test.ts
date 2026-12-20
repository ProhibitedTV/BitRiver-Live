import { buildStudioOSIngestProfile } from "../lib/bitriver-studio-profile";

const channel = "0123456789abcdef0123456789abcdef";
const viewer = "https://watch.example.test/viewer/channels/" + channel;

describe("BitRiver Studio OS export", () => {
  const originalBasePath = process.env.NEXT_PUBLIC_VIEWER_BASE_PATH;

  beforeEach(() => {
    process.env.NEXT_PUBLIC_VIEWER_BASE_PATH = "/viewer";
  });

  afterEach(() => {
    if (originalBasePath === undefined) delete process.env.NEXT_PUBLIC_VIEWER_BASE_PATH;
    else process.env.NEXT_PUBLIC_VIEWER_BASE_PATH = originalBasePath;
  });

  it.each(["", "/nested/viewer"])("supports RTMPS on viewer base %s", (base) => {
    process.env.NEXT_PUBLIC_VIEWER_BASE_PATH = base;
    const url = "http://localhost:8080" + base + "/channels/" + channel;
    const endpoint = "rtmps://stream.example.test:443/live";
    expect(buildStudioOSIngestProfile(channel, endpoint, url)).toMatchObject({ rtmpServer: endpoint, viewerUrl: url });
  });

  it("exports interoperable, key-free RTMP metadata", () => {
    const result = buildStudioOSIngestProfile(channel, "rtmp://ingest.example.test:1935/live", viewer);
    expect(result).toEqual({
      schemaVersion: "bitriver.studio.ingest/v1",
      provider: "bitriver-live",
      channelId: channel,
      rtmpServer: "rtmp://ingest.example.test:1935/live",
      viewerUrl: viewer
    });
    expect(JSON.stringify(result)).not.toMatch(/streamKey|password|token/);
  });

  it.each([
    "rtmp://ingest.example.test:1935/live/PRIVATEKEY",
    "rtmp://u:p@ingest.example.test:1935/live",
    "rtmp://ingest.example.test/live?key=private",
    "https://ingest.example.test/live",
    "rtmp://ingest.example.test/live|another-target",
    "rtmp://ingest.example.test",
    "rtmp://ingest.example.test/secret/../live",
    "rtmp://ingest.example.test/secret/%2e%2e/live",
    "rtmp://ingest.example.test/live?",
    "rtmp://ingest.example.test/live#",
    "rtmp://ingest.example.test:0/live",
    "rtmp://ingest.example.test:65536/live",
    "rtmp://ingest.example.test\\other/live",
    "rtmp://@ingest.example.test/live",
    "rtmp://" + "a".repeat(9000) + "/live",
    undefined
  ])("rejects non-canonical or credential-bearing ingest %s", (endpoint) => {
    expect(buildStudioOSIngestProfile(channel, endpoint, viewer)).toBeNull();
  });

  it.each([
    viewer + "/private",
    viewer.replace(channel, "0".repeat(32)),
    viewer.replace("/channels/", "/private/../channels/"),
    viewer.replace("watch", "a".repeat(2048)),
    viewer + "#",
    "https://watch.example.test/admin",
  ])("requires the public page for the selected channel (case %#)", (page) => {
    expect(buildStudioOSIngestProfile(channel, "rtmp://ingest.example.test/live", page)).toBeNull();
  });

  it("rejects unsafe channel and viewer URLs", () => {
    expect(buildStudioOSIngestProfile("../channel", "rtmp://ingest.example.test/live", viewer)).toBeNull();
    expect(buildStudioOSIngestProfile(channel, "rtmp://ingest.example.test/live", "https://alice:secret@watch.example.test/")).toBeNull();
    expect(buildStudioOSIngestProfile(channel, "rtmp://ingest.example.test/live", "https://watch.example.test/viewer?session=secret")).toBeNull();
  });
});
