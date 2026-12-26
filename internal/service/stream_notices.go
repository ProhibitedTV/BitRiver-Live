package service

import (
	"context"
	"log/slog"
	"time"

	"bitriver-live/internal/domain"
)

// StreamNotice is the complete public payload before the chat adapter adds
// its event ID. Session IDs are only used for local transition ordering.
type StreamNotice struct {
	ChannelID  string
	Kind       string
	Message    string
	OccurredAt time.Time
}

type streamTransition struct {
	StreamNotice
	sessionID string
	startedAt time.Time
}

// RoomStreams decorates the canonical service. Both administrator actions
// and ingest callbacks use this same boundary.
type RoomStreams struct {
	StreamsUseCase
	pending chan streamTransition
	publish func(StreamNotice) error
	log     *slog.Logger
}

func NewRoomStreams(streams StreamsUseCase, publish func(StreamNotice) error, log *slog.Logger) *RoomStreams {
	if log == nil {
		log = slog.Default()
	}
	return &RoomStreams{StreamsUseCase: streams, pending: make(chan streamTransition, 128), publish: publish, log: log}
}

func (s *RoomStreams) StartStream(channelID string, renditions []string) (domain.StreamSession, error) {
	session, err := s.StreamsUseCase.StartStream(channelID, renditions)
	if err == nil && session.EndedAt == nil {
		s.enqueue(session, "stream_live", "The stream is live.", session.StartedAt)
	}
	return session, err
}

func (s *RoomStreams) StopStream(channelID string, peak int) (domain.StreamSession, error) {
	session, err := s.StreamsUseCase.StopStream(channelID, peak)
	if err == nil && session.EndedAt != nil {
		s.enqueue(session, "stream_offline", "The stream has ended.", *session.EndedAt)
	}
	return session, err
}

func (s *RoomStreams) enqueue(session domain.StreamSession, kind, message string, at time.Time) {
	change := streamTransition{
		StreamNotice: StreamNotice{ChannelID: session.ChannelID, Kind: kind, Message: message, OccurredAt: at.UTC()},
		sessionID:    session.ID, startedAt: session.StartedAt,
	}
	select {
	case s.pending <- change:
	default:
		s.log.Warn("stream notice queue full", "channel_id", session.ChannelID, "kind", kind)
	}
}

// Run has one consumer per runtime. A stalled gateway can occupy only this
// worker. It cannot block the request or create an unbounded retry backlog.
func (s *RoomStreams) Run(ctx context.Context) {
	latest := make(map[string]streamTransition)
	for {
		select {
		case <-ctx.Done():
			return
		case change := <-s.pending:
			if prev, ok := latest[change.ChannelID]; ok && !change.follows(prev) {
				continue
			}
			latest[change.ChannelID] = change
			if err := s.publish(change.StreamNotice); err != nil {
				s.log.Warn("stream notice unavailable", "channel_id", change.ChannelID, "kind", change.Kind, "err", err)
			}
		}
	}
}

func (change streamTransition) follows(prev streamTransition) bool {
	if change.OccurredAt.Before(prev.OccurredAt) {
		return false
	}
	if change.sessionID == prev.sessionID {
		return prev.Kind == "stream_live" && change.Kind == "stream_offline"
	}
	return change.startedAt.After(prev.startedAt)
}
