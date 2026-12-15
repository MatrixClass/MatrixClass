package transport

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"time"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
)

type theatreListener struct {
	net.Conn
	accepted bool
	done     chan struct{}
}

func (listener *theatreListener) Addr() net.Addr { return listener.LocalAddr() }

func (listener *theatreListener) Accept() (net.Conn, error) {
	if listener.accepted {
		<-listener.done
		return nil, net.ErrClosed
	}
	listener.accepted = true
	return listener.Conn, nil
}

func ServeTheatreStream(stream io.ReadWriteCloser, serve http.HandlerFunc) {
	conn, ok := stream.(net.Conn)
	if !ok {
		stream.Close()
		return
	}
	listener := &theatreListener{Conn: conn, done: make(chan struct{})}
	server := http.Server{
		ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 8192,
		ConnState: func(_ net.Conn, state http.ConnState) {
			if state == http.StateClosed {
				close(listener.done)
			}
		},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if (req.Method != http.MethodGet && req.Method != http.MethodHead) || req.URL.Path != "/matrixclass/theatre" || req.Body != http.NoBody {
				http.Error(w, "invalid media request", http.StatusBadRequest)
				return
			}
			serve(w, req)
		}),
	}
	server.SetKeepAlivesEnabled(false)
	_ = server.Serve(listener)
}

func StartTheatreRelay(session core.Session) (string, func(), error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	var token [16]byte
	rand.Read(token[:])
	path := "/" + hex.EncodeToString(token[:]) + "/video"
	client := &http.Transport{
		DisableKeepAlives: true, DisableCompression: true, ResponseHeaderTimeout: 8 * time.Second,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			stream, err := session.OpenStream(protocol.StreamMedia)
			if err != nil {
				return nil, err
			}
			conn, ok := stream.(net.Conn)
			if !ok || ctx.Err() != nil {
				stream.Close()
				return nil, errors.New("theatre session unavailable")
			}
			return conn, nil
		},
	}
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 15 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != path || (req.Method != http.MethodGet && req.Method != http.MethodHead) {
			http.NotFound(w, req)
			return
		}
		upstream, _ := http.NewRequestWithContext(req.Context(), req.Method, "http://classroom/matrixclass/theatre", nil)
		if span := req.Header.Get("Range"); span != "" {
			upstream.Header.Set("Range", span)
		}
		resp, err := client.RoundTrip(upstream)
		if err != nil {
			http.Error(w, "media unavailable", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for _, key := range []string{"Content-Type", "Content-Length", "Accept-Ranges", "Content-Range", "Last-Modified"} {
			if value := resp.Header.Get(key); value != "" {
				w.Header().Set(key, value)
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(resp.StatusCode)
		if req.Method == http.MethodGet {
			_, _ = io.Copy(w, resp.Body)
		}
	})}
	go server.Serve(listener)
	return "http://" + listener.Addr().String() + path, func() { _ = server.Close() }, nil
}
