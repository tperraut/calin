package server

import (
	"log/slog"
	"net/http"

	"calin/internal/proto"
)

type response struct {
	code        int
	contentType string
	body        []byte
	stream      func(http.ResponseWriter)
}

func plain(code int, body string) response {
	return response{code: code, contentType: plainType, body: []byte(body)}
}

func failure(code int, message string) response {
	return jsonResponse(code, &proto.ApiError{Error: message})
}

func jsonResponse(code int, m proto.Message) response {
	data, err := proto.Marshal(m)
	return encodedResponse(code, data, err)
}

func encodedResponse(code int, data []byte, err error) response {
	if err != nil {
		slog.Error("could not encode the response", "error", err)
		return plain(500, "internal error")
	}
	return response{code: code, contentType: "application/json", body: data}
}

func internalError(message string, err error) response {
	slog.Error(message, "error", err)
	return failure(500, "internal error")
}

type streamWriter struct {
	http.ResponseWriter
	secure func()
}

func (w *streamWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *streamWriter) WriteHeader(code int) {
	w.secure()
	w.ResponseWriter.WriteHeader(code)
}
func (w *streamWriter) Write(p []byte) (int, error) {
	w.secure()
	return w.ResponseWriter.Write(p)
}
func (w *streamWriter) FlushError() error {
	w.secure()
	return http.NewResponseController(w.ResponseWriter).Flush()
}
