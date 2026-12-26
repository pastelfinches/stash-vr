package heresphere

import (
	"bytes"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	forwardQueueSize = 16
	forwardTimeout   = 2 * time.Second
)

type forwardedEvent struct {
	sceneId  string
	clientIP string
	body     []byte
}

// forwarder posts playback events to a relay from a single goroutine, so they
// arrive in the order they were queued. A slow or dead relay never blocks the
// caller: when the queue is full the oldest event is dropped.
type forwarder struct {
	baseUrl string
	queue   chan forwardedEvent
	client  *http.Client
	failing bool // owned by run
}

// newForwarder returns nil when baseUrl is empty, which disables forwarding.
func newForwarder(baseUrl string) *forwarder {
	if baseUrl == "" {
		return nil
	}
	f := &forwarder{
		baseUrl: strings.TrimRight(baseUrl, "/"),
		queue:   make(chan forwardedEvent, forwardQueueSize),
		client:  &http.Client{Timeout: forwardTimeout},
	}
	go f.run()
	return f
}

func (f *forwarder) enqueue(ev forwardedEvent) {
	for {
		select {
		case f.queue <- ev:
			return
		default:
		}
		select {
		case <-f.queue:
			log.Debug().Msg("Event relay queue full, dropped the oldest event")
		default:
		}
	}
}

func (f *forwarder) run() {
	for ev := range f.queue {
		err := f.post(ev)
		// Warn once per outage, not once per event.
		if err != nil && !f.failing {
			log.Warn().Err(err).Msg("Failed to forward playback event to relay")
		} else if err != nil {
			log.Debug().Err(err).Msg("Failed to forward playback event to relay")
		}
		f.failing = err != nil
	}
}

func (f *forwarder) post(ev forwardedEvent) error {
	req, err := http.NewRequest(http.MethodPost, f.baseUrl+"/v1/heresphere/event/"+url.PathEscape(ev.sceneId), bytes.NewReader(ev.body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if ev.clientIP != "" {
		req.Header.Set("X-Forwarded-For", ev.clientIP)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return &relayStatusError{resp.Status}
	}
	return nil
}

type relayStatusError struct{ status string }

func (e *relayStatusError) Error() string { return "relay answered " + e.status }

// clientAddress is the address of the player: the first X-Forwarded-For entry
// when a proxy set one, else the peer address.
func clientAddress(req *http.Request) string {
	if xff := req.Header.Get("X-Forwarded-For"); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		return strings.TrimSpace(first)
	}
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		return req.RemoteAddr
	}
	return host
}
