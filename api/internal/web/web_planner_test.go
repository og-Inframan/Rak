package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/planner"
)

// runtime is a stand-in for the agent runtime's conversation API, as its
// server answers: 201 {"id"} for a conversation, an event stream for a
// message, and 404 conversation_not_found for a conversation it lost.
type runtime struct {
	mu    sync.Mutex
	n     int
	alive map[string]bool
	got   []string // conversation: text
}

func (rt *runtime) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if r.URL.Path == "/v1/conversations" {
		rt.n++
		id := fmt.Sprintf("AAAAAQRUNTIME%013d", rt.n)
		rt.alive[id] = true
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"id": id})
		return
	}
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/conversations/"), "/messages")
	if !rt.alive[id] || r.Header.Get(planner.ConversationHeader) != id {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "conversation_not_found",
			"message": "This conversation is no longer here. Start a new one."}})
		return
	}
	var body struct{ Text string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	rt.got = append(rt.got, id+": "+body.Text)
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	write := func(frame string) { _, _ = io.WriteString(w, frame); w.(http.Flusher).Flush() }
	write(": keep-alive\n\n")
	write(`event: text` + "\n" + `data: {"delta":"Noted."}` + "\n\n")
	write(`event: done` + "\n" + `data: {"usage":{"input_tokens":5},"cost_micros":900,"cost_cents":1}` + "\n\n")
}

func TestThePlannersOwnAPIThroughTheRelay(t *testing.T) {
	pg := testStore(t)
	rt := &runtime{alive: map[string]bool{}}
	plannerSrv := httptest.NewServer(rt)
	defer plannerSrv.Close()
	au := auth.New(auth.Config{PublicURL: "https://rak.example", DevLogin: true}, newBilledStore(pg))
	st := newBilledStore(pg)
	srv := httptest.NewTLSServer(New(Config{Heartbeat: time.Second}, st, planner.NewClient(plannerSrv.URL), au))
	defer srv.Close()
	r := &rig{t: t, store: st, pg: pg, srv: srv}
	c := r.customer("runtime@example.com")
	pr := c.project("p")

	if events := c.chat(pr.ID, "I sell bread"); names(events) != "message,text,done" {
		t.Fatalf("events %s", names(events))
	}
	// The planner is released again: its conversations are gone.
	rt.mu.Lock()
	rt.alive = map[string]bool{}
	rt.mu.Unlock()
	events := c.chat(pr.ID, "And cakes")
	if done, _ := eventNamed(events, "done"); names(events) != "message,text,done" || done.data["message"].(map[string]any)["text"] != "Noted." {
		t.Fatalf("events %s", names(events))
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if len(rt.got) != 2 || !strings.HasPrefix(rt.got[0], "AAAAAQRUNTIME0000000000001: I sell bread") ||
		!strings.HasPrefix(rt.got[1], "AAAAAQRUNTIME0000000000002: "+SeedHeader) ||
		!strings.Contains(rt.got[1], "Customer: I sell bread\n\nPlanner: Noted.\n\nAnd cakes") {
		t.Fatalf("the runtime was sent %q", rt.got)
	}
}
