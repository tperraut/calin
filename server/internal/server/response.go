package server

import "calin/internal/proto"

type response struct {
	code        int
	contentType string
	body        []byte
}

func plain(code int, body string) response { return response{code, plainType, []byte(body)} }

func failure(code int, message string) response {
	return jsonResponse(code, &proto.ApiError{Error: message})
}

func jsonResponse(code int, m proto.Message) response {
	data, err := proto.Marshal(m)
	if err != nil {
		return plain(500, "internal error")
	}
	return response{code, "application/json", data}
}
