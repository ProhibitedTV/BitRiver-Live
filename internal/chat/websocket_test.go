package chat_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bitriver-live/internal/chat"
)

func TestConcurrentSocketClose(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := chat.Accept(w, r)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		for {
			if _, err := conn.ReadMessage(r.Context()); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	socket, err := chat.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), http.Header{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	done := make(chan struct{}, 3)
	for _, operation := range []func(){
		func() { _, _ = socket.ReadMessage(ctx) },
		func() { _ = socket.WriteText([]byte("hello")) },
		func() { _ = socket.Ping(nil) },
	} {
		go func() {
			<-start
			operation()
			done <- struct{}{}
		}()
	}
	close(start)
	if err := socket.Close(); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatal("socket did not unblock")
		}
	}
	if !errors.Is(socket.WriteText(nil), io.ErrClosedPipe) || !errors.Is(socket.Ping(nil), io.ErrClosedPipe) {
		t.Fatal("closed socket accepted a frame")
	}
	if err := socket.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDialWS(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := chat.Accept(w, r)
		if err != nil {
			t.Fatalf("Accept: %v", err)
		}
		defer func() {
			_ = conn.Close()
		}()

		if err := conn.WriteText([]byte("hello")); err != nil {
			t.Fatalf("WriteText: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	conn, err := chat.Dial(context.Background(), wsURL, http.Header{}, nil)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() {
		_ = conn.Close()
	})

	message, err := conn.ReadMessage(context.Background())
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	if string(message) != "hello" {
		t.Fatalf("unexpected message %q", message)
	}
}

func TestDialWSS(t *testing.T) {
	t.Parallel()

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := chat.Accept(w, r)
		if err != nil {
			t.Fatalf("Accept: %v", err)
		}
		defer func() {
			_ = conn.Close()
		}()

		if err := conn.WriteText([]byte("secure")); err != nil {
			t.Fatalf("WriteText: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())

	tlsConfig := &tls.Config{RootCAs: pool}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)

	wssURL := "wss" + strings.TrimPrefix(server.URL, "https")
	conn, err := chat.Dial(ctx, wssURL, http.Header{}, tlsConfig)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() {
		_ = conn.Close()
	})

	message, err := conn.ReadMessage(context.Background())
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	if string(message) != "secure" {
		t.Fatalf("unexpected message %q", message)
	}
}
