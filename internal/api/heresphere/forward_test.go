package heresphere

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Khan/genqlient/graphql"

	"stash-vr/internal/library"
)

// fakeStash answers the scene lookup and accepts every mutation.
type fakeStash struct {
	mu  sync.Mutex
	ops []string
}

func (f *fakeStash) MakeRequest(_ context.Context, req *graphql.Request, resp *graphql.Response) error {
	f.mu.Lock()
	f.ops = append(f.ops, req.OpName)
	f.mu.Unlock()
	if req.OpName == "FindScenes" {
		return json.Unmarshal([]byte(`{"findScenes":{"scenes":[{"id":"42","files":[{"basename":"x.mp4","duration":100}]}]}}`), resp.Data)
	}
	return nil
}

func (f *fakeStash) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.ops...)
}

type received struct {
	path, xff, body string
}

func fakeRelay(t *testing.T) (*httptest.Server, chan received) {
	got := make(chan received, 100)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- received{r.URL.Path, r.Header.Get("X-Forwarded-For"), string(b)}
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func newTestHandler(relayUrl string) (*httpHandler, *fakeStash) {
	stash := &fakeStash{}
	return &httpHandler{libraryService: library.NewService(stash), forwarder: newForwarder(relayUrl)}, stash
}

func send(h *httpHandler, body string) int {
	req := httptest.NewRequest(http.MethodPost, "/events/42", strings.NewReader(body))
	req.Header.Set("X-Forwarded-For", "203.0.113.7, 10.0.0.1")
	w := httptest.NewRecorder()
	h.eventsHandler(w, req)
	return w.Code
}

func eventBody(ev int, t int) string {
	// "extra" checks that the body is forwarded as received.
	return `{"username":"u","id":"http://vr/heresphere/42","event":` + strconv.Itoa(ev) + `,"time":` + strconv.Itoa(t) + `,"extra":true}`
}

func TestForwardsAllEventsInOrder(t *testing.T) {
	relay, got := fakeRelay(t)
	h, _ := newTestHandler(relay.URL + "/")

	// open (0), play, pause, close, then more to check order holds.
	events := []int{0, 1, 2, 3, 1, 1, 2, 3}
	for i, ev := range events {
		if code := send(h, eventBody(ev, i)); code != http.StatusOK {
			t.Fatalf("event %d: status %d", i, code)
		}
	}
	for i, ev := range events {
		select {
		case r := <-got:
			if r.path != "/v1/heresphere/event/42" || r.xff != "203.0.113.7" || r.body != eventBody(ev, i) {
				t.Fatalf("event %d: got %+v", i, r)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("event %d not forwarded", i)
		}
	}
}

func TestDeadRelayDoesNotBlock(t *testing.T) {
	release := make(chan struct{})
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer relay.Close()
	defer close(release)
	h, _ := newTestHandler(relay.URL)

	start := time.Now()
	for i := range forwardQueueSize * 3 {
		send(h, eventBody(1, i))
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("handler blocked on the relay for %s", d)
	}
}

func TestFullQueueDropsOldest(t *testing.T) {
	f := &forwarder{queue: make(chan forwardedEvent, 2)}
	for _, id := range []string{"1", "2", "3"} {
		f.enqueue(forwardedEvent{sceneId: id})
	}
	if a, b := <-f.queue, <-f.queue; a.sceneId != "2" || b.sceneId != "3" {
		t.Fatalf("queue holds %s, %s", a.sceneId, b.sceneId)
	}
}

func TestNoRelayConfigured(t *testing.T) {
	h, stash := newTestHandler("")
	if h.forwarder != nil {
		t.Fatal("forwarder created without a relay url")
	}
	for _, ev := range []int{0, 1, 2} {
		if code := send(h, eventBody(ev, 0)); code != http.StatusOK {
			t.Fatalf("status %d", code)
		}
	}
	// One lookup (then cached) and the play duration on pause, as before.
	if got := strings.Join(stash.calls(), ","); got != "FindScenes,SceneAddPlayDurationSeconds" {
		t.Fatalf("stash calls: %s", got)
	}
	if h.ps == nil || h.ps.isPlaying {
		t.Fatalf("playback state: %+v", h.ps)
	}
}

func TestBadBody(t *testing.T) {
	h, _ := newTestHandler("")
	if code := send(h, "not json"); code != http.StatusBadRequest {
		t.Fatalf("status %d", code)
	}
}

// Run with -race: several headsets share the handler's playback state.
func TestConcurrentEvents(t *testing.T) {
	h, _ := newTestHandler("")
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			send(h, eventBody(1+i%3, i))
		}()
	}
	wg.Wait()
}
