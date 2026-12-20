import Link from "next/link";
import { CategoryRail } from "../components/CategoryRail";
import { DirectoryGrid } from "../components/DirectoryGrid";
import { DirectorySearchBar } from "../components/DirectorySearchBar";
import { FeaturedChannel } from "../components/FeaturedChannel";
import { LiveNowGrid } from "../components/LiveNowGrid";
import { AuthActionLink } from "../components/auth/AuthActionLink";
import { buildViewerPath } from "../lib/viewer-links";
import type { CategorySummary, DirectoryChannel } from "../lib/viewer-api";

export type HomeData = {
  featured: DirectoryChannel[];
  liveNow: DirectoryChannel[];
  categories: CategorySummary[];
  isAuthenticated?: boolean;
  error?: string;
};

export type DirectoryData = {
  channels: DirectoryChannel[];
  error?: string;
};

export const emptyHomeData: HomeData = {
  featured: [],
  liveNow: [],
  categories: [],
};

export function HomePageView({
  query,
  homeData,
  directoryData,
  homeLoading,
  directoryLoading,
}: {
  query: string;
  homeData: HomeData;
  directoryData: DirectoryData;
  homeLoading: boolean;
  directoryLoading: boolean;
}) {
  const { featured, liveNow, categories, error: homeError } = homeData;
  const { channels, error: directoryError } = directoryData;
  // A new broadcaster may be live before anyone picks a featured channel.
  // Search results are scoped to the query and cannot establish the global count.
  const picks = featured.filter((entry) => entry.live);
  const live = new Map<string, DirectoryChannel>();
  for (const entry of [...picks, ...liveNow, ...(query ? [] : channels)]) {
    if (entry.live) live.set(entry.channel.id, entry);
  }
  const broadcasts = Array.from(live.values());
  const loading = homeLoading || directoryLoading;
  const hasLive = broadcasts.length > 0;
  const unavailable = !loading && !hasLive && (homeError || directoryError);
  const fresh = !loading && !unavailable && !hasLive && !query && !channels.length && !categories.length;
  const retryPath = buildViewerPath(query ? `/?q=${encodeURIComponent(query)}` : "/");

  const status = loading ? "Loading" : hasLive ? "Live now" : unavailable ? "Unavailable" : fresh ? "Ready" : "Off air";
  const title = loading ? "Loading channels"
    : hasLive ? "Watch live channels"
    : unavailable ? "Some channels couldn’t load"
    : fresh ? "Start the first stream"
    : query ? "Search channels" : "Browse channels";

  return (
    <div className="home-page home-page--simple">
      <section className="home-hero home-hero--simple" aria-busy={loading}>
        <div className="home-network-status" role="status" aria-label="BitRiver network status">
          <div className="home-network-status__identity">
            <span className="home-network-status__marker" aria-hidden="true" />
            <span>BitRiver Live</span>
          </div>
          <dl className="home-network-status__metrics">
            <div>
              <dt>Live</dt>
              <dd>{homeLoading || (homeError && !hasLive) ? "—" : broadcasts.length}</dd>
            </div>
            <div>
              <dt>{query ? "Matches" : "Channels"}</dt>
              <dd>{directoryLoading || directoryError ? "—" : channels.length}</dd>
            </div>
          </dl>
          <span className={`home-network-status__signal${hasLive ? " home-network-status__signal--live" : ""}`}>
            <span aria-hidden="true" />
            {status}
          </span>
        </div>
        <div className="home-hero__layout home-hero__layout--simple">
          <div className="home-hero__main home-hero__main--simple">
            <div className="home-hero__copy stack stack--md">
              <h1>{title}</h1>
              {fresh && <p className="home-hero__lede muted">No channels yet. Be the first to go live here with OBS Studio.</p>}
              {unavailable && <p className="home-hero__lede muted">Try refreshing the page in a moment.</p>}
              {!loading && (
                <div className="home-hero__actions">
                  {unavailable ? (
                    <a className="primary-button" href={retryPath}>Try again</a>
                  ) : hasLive ? (
                    <Link className="primary-button" href={broadcasts.length === 1 ? `/channels/${broadcasts[0].channel.id}` : "#live-now"}>
                      Watch live
                    </Link>
                  ) : fresh ? (
                    <Link className="primary-button" href="/creator/getting-started">Start streaming</Link>
                  ) : (
                    <Link className="primary-button" href="#directory">{query ? "View results" : "Browse channels"}</Link>
                  )}
                  {homeData.isAuthenticated === false && (
                    <AuthActionLink mode="signup" className="secondary-button">Create account</AuthActionLink>
                  )}
                  {homeData.isAuthenticated && !fresh && (
                    <Link href="/creator/getting-started" className="secondary-button">Go live</Link>
                  )}
                </div>
              )}
              {!fresh && !loading && (
                <div className="home-hero__search-panel">
                  <span className="home-hero__search-label">Find a channel</span>
                  <DirectorySearchBar defaultValue={query} />
                </div>
              )}
            </div>
            <div className="home-hero__featured">
              {hasLive || loading ? (
                <FeaturedChannel channels={picks.length ? picks : broadcasts.slice(0, 5)} loading={loading} />
              ) : unavailable ? (
                <div className="state-panel" role="alert">
                  <strong>{directoryError ? "Directory unavailable" : "Live list unavailable"}</strong>
                  <p className="muted">{directoryError || homeError}</p>
                </div>
              ) : (
                <div className="home-setup stack stack--md">
                  <span className="home-hero__eyebrow">{fresh ? "Creator setup" : "No one is live right now"}</span>
                  <h2>{fresh ? "Your first broadcast" : "Ready to go live?"}</h2>
                  <ol>
                    <li>Sign in and create a channel in Creator setup.</li>
                    <li>Copy your server address and private stream key into OBS.</li>
                    <li>Select <strong>Start Streaming</strong> in OBS, then open your channel to check playback.</li>
                  </ol>
                </div>
              )}
            </div>
          </div>
        </div>
      </section>

      <div className="home-sections home-sections--simple">
        {homeError && hasLive && (
          <div className="state-panel state-panel--error" role="alert">
            <p>{homeError} Showing available broadcasts. <a href={retryPath}>Try again</a></p>
          </div>
        )}
        {broadcasts.length > 1 && (
          <section className="home-section surface" id="live-now">
            <div className="home-section__header"><h2>Live now</h2></div>
            <LiveNowGrid channels={broadcasts} />
          </section>
        )}
        {categories.length > 0 && <CategoryRail id="top-categories" categories={categories} />}

        {!loading && !fresh && (!directoryError || hasLive) && (
          <section className="home-section surface" id="directory">
            <div className="home-section__header">
              <h2>{query ? "Search results" : "Channel directory"}</h2>
            </div>
            {directoryError ? (
              <div className="state-panel state-panel--error" role="alert">
                <strong>Directory unavailable</strong>
                <p>{directoryError} <a href={retryPath}>Try again</a></p>
              </div>
            ) : channels.length ? (
              <DirectoryGrid channels={channels} />
            ) : query ? (
              <div className="state-panel">
                <strong>No channels match “{query}”</strong>
                <Link href="/">Clear search</Link>
              </div>
            ) : (
              <p className="muted">No directory entries available.</p>
            )}
          </section>
        )}
      </div>
    </div>
  );
}

export function DirectoryPageContent({
  query,
  homeData,
  directoryData,
  homeLoading = false,
  directoryLoading = false,
}: {
  query: string;
  homeData: HomeData;
  directoryData: DirectoryData;
  homeLoading?: boolean;
  directoryLoading?: boolean;
}) {
  return (
    <HomePageView
      query={query}
      homeData={homeData}
      directoryData={directoryData}
      homeLoading={homeLoading}
      directoryLoading={directoryLoading}
    />
  );
}
