import { buildViewerUrl } from "./viewer-links";

export const STUDIO_OS_INGEST_PROFILE_VERSION = "bitriver.studio.ingest/v1" as const;

export type StudioOSIngestProfile = {
  schemaVersion: typeof STUDIO_OS_INGEST_PROFILE_VERSION;
  provider: "bitriver-live";
  channelId: string;
  rtmpServer: string;
  viewerUrl: string;
};

export function buildStudioOSIngestProfile(
  channelId: string,
  rtmpServer: string | undefined,
  viewerUrl: string
): StudioOSIngestProfile | null {
  if (!/^[a-fA-F0-9]{32}$/.test(channelId) || !rtmpServer || viewerUrl.length > 2048) return null;

  // Check the original string. URL parsing can erase extra segments such
  // as /key/../live while the downloaded file would retain them.
  if (!/^rtmps?:\/\/[a-z0-9.-]{1,253}(:[0-9]{1,5})?\/live$/i.test(rtmpServer)) return null;
  try {
    const publish = new URL(rtmpServer);
    const page = new URL(viewerUrl);
    if (publish.port === "0" || publish.pathname !== "/live") return null;
    if (publish.hostname.split(".").some((label) => !label || label.length > 63 || label.startsWith("-") || label.endsWith("-"))) {
      return null;
    }
    if (!["http:", "https:"].includes(page.protocol) ||
        viewerUrl !== buildViewerUrl(`/channels/${channelId}`, page.origin)) return null;
    return {
      schemaVersion: STUDIO_OS_INGEST_PROFILE_VERSION,
      provider: "bitriver-live",
      channelId,
      rtmpServer,
      viewerUrl
    };
  } catch {
    return null;
  }
}
