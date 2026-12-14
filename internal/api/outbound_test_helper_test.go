package api

import (
	"context"
	"sync"
)

// postRecorder is the shared IOA write fake for API tests. Messages are IOA-only
// now, so the recorded PostMessageRequest is the proof of what a handler sent.
type postRecorder struct {
	mu    sync.Mutex
	posts []PostMessageRequest
	err   error
}

func (r *postRecorder) fn(_ context.Context, req PostMessageRequest) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return "", r.err
	}
	r.posts = append(r.posts, req)
	return "ioa-" + req.EventID, nil
}

func (r *postRecorder) all() []PostMessageRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]PostMessageRequest(nil), r.posts...)
}

func (r *postRecorder) last() PostMessageRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.posts) == 0 {
		return PostMessageRequest{}
	}
	return r.posts[len(r.posts)-1]
}

// installPostRecorder wires a recorder into one server and returns it.
func installPostRecorder(s *Server) *postRecorder {
	r := &postRecorder{}
	s.PostMessage = r.fn
	return r
}
