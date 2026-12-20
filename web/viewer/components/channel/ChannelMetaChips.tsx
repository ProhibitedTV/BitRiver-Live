import { formatFollowerLabel } from "../../lib/channel-presenters";

interface ChannelMetaChipsProps {
  followerCount: number;
  category?: string;
}

export function ChannelMetaChips({ followerCount, category }: ChannelMetaChipsProps) {
  return (
    <>
      <span className="meta-chip">{formatFollowerLabel(followerCount)}</span>
      {category && <span className="meta-chip meta-chip--pill">{category}</span>}
    </>
  );
}
