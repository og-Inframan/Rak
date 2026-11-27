package web

import (
	"net/http"
	"strconv"

	"github.com/og-inframan/rak/api/internal/store"
)

// messageKinds are the kinds GET …/messages?kind= takes.
var messageKinds = map[store.MessageKind]bool{
	store.KindText: true, store.KindQuestions: true, store.KindPalettes: true, store.KindDesign: true,
	store.KindAnswers: true, store.KindChoice: true, store.KindNotice: true, store.KindReference: true,
}

// messagesAfterOf reads GET …/messages' after and kind: after nil is the
// transcript's newest, as before either was taken; a kind alone is every
// message of it (after 0). ok is false where the request was refused.
func messagesAfterOf(w http.ResponseWriter, r *http.Request) (after *int64, kind store.MessageKind, ok bool) {
	q := r.URL.Query()
	if v := q.Get("kind"); v != "" {
		kind = store.MessageKind(v)
		if !messageKinds[kind] {
			writeError(w, http.StatusBadRequest, "invalid_kind", "kind is one of the messages' kinds: text, questions, palettes, design, answers, choice, notice or reference.")
			return nil, "", false
		}
		var zero int64
		after = &zero
	}
	if v := q.Get("after"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "invalid_after", "after is the ID of the last message read, a whole number.")
			return nil, "", false
		}
		after = &n
	}
	return after, kind, true
}

// messagesAfter answers the project's messages after a message, oldest first.
func (s *Server) messagesAfter(w http.ResponseWriter, r *http.Request, after int64, kind store.MessageKind) {
	msgs, err := s.store.MessagesAfter(r.Context(), projectOf(r).ID, after, kind)
	if err != nil {
		s.failed(w, "messages could not be read", err)
		return
	}
	if msgs == nil {
		msgs = []store.Message{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": msgs, "more": len(msgs) >= store.MaxMessagesAfter})
}
