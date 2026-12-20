import { Suspense, type ReactNode } from "react";
import {
  DirectoryPageContent,
  emptyHomeData,
  type DirectoryData,
  type HomeData,
} from "./directory-view";
import {
  fetchFeaturedChannels,
  fetchFollowingChannels,
  fetchLiveNowChannels,
  fetchTopCategories,
} from "../lib/viewer-api";
import { loadDirectoryChannels, mapDirectoryError } from "../lib/directory-state";

function isUnauthorizedFollowingResponse(reason: unknown) {
  const status = typeof reason === "object" && reason !== null && "status" in reason
    ? (reason as { status?: number }).status
    : undefined;

  if (status === 401 || status === 403) {
    return true;
  }

  const message = reason instanceof Error ? reason.message : String(reason ?? "");
  const normalizedMessage = message.toLowerCase();

  return (
    /\b401\b/.test(message) ||
    /\b403\b/.test(message) ||
    normalizedMessage.includes("unauthorized") ||
    normalizedMessage.includes("unauthenticated")
  );
}

async function loadHomeData(): Promise<HomeData> {
  const [featured, following, live, categories] = await Promise.allSettled([
    fetchFeaturedChannels(),
    fetchFollowingChannels(),
    fetchLiveNowChannels(),
    fetchTopCategories(),
  ]);

  return {
    featured: featured.status === "fulfilled" ? featured.value.channels : [],
    liveNow: live.status === "fulfilled" ? live.value.channels : [],
    categories: categories.status === "fulfilled" ? categories.value.categories ?? [] : [],
    isAuthenticated: following.status === "fulfilled"
      ? true
      : isUnauthorizedFollowingResponse(following.reason) ? false : undefined,
    error: live.status === "rejected" ? "We couldn't refresh the live list." : undefined,
  };
}

async function loadDirectoryData(query: string): Promise<DirectoryData> {
  try {
    const response = await loadDirectoryChannels(query);
    return { channels: response.channels };
  } catch (error) {
    return {
      channels: [],
      error: mapDirectoryError(error),
    };
  }
}

function DirectoryPageFallback({ query }: { query: string }) {
  return (
    <DirectoryPageContent
      query={query}
      homeData={emptyHomeData}
      directoryData={{ channels: [] }}
      homeLoading
      directoryLoading
    />
  );
}

export function DirectoryPageShell({ query, children }: { query: string; children: ReactNode }) {
  return <Suspense fallback={<DirectoryPageFallback query={query} />}>{children}</Suspense>;
}

export async function DirectoryDataBoundary({ query }: { query: string }) {
  const [homeData, directoryData] = await Promise.all([
    loadHomeData(),
    loadDirectoryData(query),
  ]);

  return <DirectoryPageContent query={query} homeData={homeData} directoryData={directoryData} />;
}
