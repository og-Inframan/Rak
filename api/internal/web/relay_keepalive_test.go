package web

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// returnedWriter fails the test for any write or flush once the handler it
// was given to has returned, as net/http panics then.
type returnedWriter struct {
	*httptest.ResponseRecorder
	t        *testing.T
	mu       sync.Mutex
	returned atomic.Bool
}

func (w *returnedWriter) Write(b []byte) (int, error) {
	if w.returned.Load() {
		w.t.Errorf("written after the handler returned: %q", b)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ResponseRecorder.Write(b)
}

func (w *returnedWriter) Flush() {
	if w.returned.Load() {
		w.t.Error("flushed after the handler returned")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ResponseRecorder.Flush()
}

var _ http.Flusher = (*returnedWriter)(nil)

func TestAKeepAliveWritesNothingOnceItsHandlerHasReturned(t *testing.T) {
	for i := 0; i < 200; i++ {
		w := &returnedWriter{ResponseRecorder: httptest.NewRecorder(), t: t}
		out := openStream(w)
		stop := out.keepAlive(50 * time.Microsecond)
		time.Sleep(time.Duration(i%7) * 100 * time.Microsecond)
		stop()
		w.returned.Store(true)
		// A tick that was due as stop ran, or a send after it, writes nothing.
		time.Sleep(200 * time.Microsecond)
		out.send("text", map[string]string{"delta": "late"})
	}
}

func TestStoppingAKeepAliveTwiceIsHarmless(t *testing.T) {
	out := openStream(httptest.NewRecorder())
	stop := out.keepAlive(time.Millisecond)
	stop()
	stop()
}
