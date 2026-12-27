package service

import (
	"bitriver-live/internal/domain"
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type lifecycleFixture struct {
	StreamsUseCase
	session domain.StreamSession
	err     error
}

func (f *lifecycleFixture) StartStream(string, []string) (domain.StreamSession, error) {
	return f.session, f.err
}
func (f *lifecycleFixture) StopStream(string, int) (domain.StreamSession, error) {
	return f.session, f.err
}

func TestRoomStreamsOrdering(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		end := start.Add(time.Minute)
		current := domain.StreamSession{ChannelID: "room", ID: "first", StartedAt: start}
		next := &lifecycleFixture{session: current}
		var notices []StreamNotice
		streams := NewRoomStreams(next, func(n StreamNotice) error { notices = append(notices, n); return nil }, nil)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go streams.Run(ctx)
		streams.StartStream("room", nil)
		streams.StartStream("room", nil)
		next.session.EndedAt = &end
		streams.StopStream("room", 0)
		streams.StopStream("room", 0)
		next.session = current
		streams.StartStream("room", nil)
		next.session = domain.StreamSession{ChannelID: "room", ID: "second", StartedAt: end.Add(time.Minute)}
		streams.StartStream("room", nil)
		late := end.Add(2 * time.Minute)
		next.session = current
		next.session.EndedAt = &late
		streams.StopStream("room", 0)
		next.err = errors.New("rejected")
		next.session.ID = "third"
		next.session.StartedAt = late
		next.session.EndedAt = nil
		streams.StartStream("room", nil)
		synctest.Wait()
		if len(notices) != 3 || notices[0].Kind != "stream_live" || notices[1].Kind != "stream_offline" || notices[2].Kind != "stream_live" ||
			!notices[0].OccurredAt.Equal(start) || !notices[1].OccurredAt.Equal(end) {
			t.Fatalf("notices: %+v", notices)
		}
	})
}

func TestRoomStreamsFailureIsolation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		next := &lifecycleFixture{session: domain.StreamSession{ID: "one", ChannelID: "room", StartedAt: time.Now()}}
		unblock := make(chan struct{})
		streams := NewRoomStreams(next, func(StreamNotice) error { <-unblock; return errors.New("offline") }, slog.New(slog.NewTextHandler(&logs, nil)))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go streams.Run(ctx)
		for i := 0; i < cap(streams.pending)+2; i++ {
			if got, err := streams.StartStream("room", nil); err != nil || got.ID != "one" {
				t.Fatalf("broadcast changed: %v, %v", got, err)
			}
		}
		close(unblock)
		synctest.Wait()
		if !strings.Contains(logs.String(), "queue full") || !strings.Contains(logs.String(), "notice unavailable") {
			t.Fatalf("missing outage logs: %s", logs.String())
		}
	})
}
