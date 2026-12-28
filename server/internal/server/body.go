package server

import (
	"io"
	"net/http"
	"time"

	"calin/internal/core/workspace"
)

const bodyStallLimit = 30 * time.Second

type timedBody struct {
	io.ReadCloser
	controller *http.ResponseController
	finishBy   time.Time
}

func watchBody(w http.ResponseWriter, r *http.Request) {
	if r.Body == http.NoBody {
		return
	}
	b := &timedBody{ReadCloser: r.Body, controller: http.NewResponseController(w)}
	r.Body = b
	b.extend()
}

func (b *timedBody) extend() {
	until := time.Now().Add(bodyStallLimit)
	if !b.finishBy.IsZero() && until.After(b.finishBy) {
		until = b.finishBy
	}
	_ = b.controller.SetReadDeadline(until)
}

func (b *timedBody) Read(buf []byte) (int, error) {
	n, err := b.ReadCloser.Read(buf)
	if n > 0 && err == nil {
		b.extend()
	}
	return n, err
}

type handler func(*request) response

func withBodyLimit(limit int64, next handler) handler {
	return func(r *request) response {
		r.Body = http.MaxBytesReader(nil, r.Body, limit)
		return next(r)
	}
}

func upload(next handler) handler {
	limited := withBodyLimit(workspace.MaxAttachmentBytes, next)
	return func(r *request) response {
		if r.ContentLength > workspace.MaxAttachmentBytes {
			return attachmentTooLarge()
		}
		select {
		case r.app.uploads <- struct{}{}:
			defer func() { <-r.app.uploads }()
		case <-r.Context().Done():
			return failure(503, "the server is stopping")
		case <-r.app.closing.Done():
			return failure(503, "the server is stopping")
		}
		if b, ok := r.Body.(*timedBody); ok {
			b.finishBy = time.Now().Add(2 * time.Minute)
			b.extend()
		}
		return limited(r)
	}
}
func attachmentTooLarge() response { return failure(413, "a file can be at most 20 MB") }
