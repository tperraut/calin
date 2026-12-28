package server

import (
	"bytes"
	"errors"
	"io"
	"net/http"

	"calin/internal/proto"
)

func (r *request) listSessions() response { return listResult(r.app.manager.List(r.Context())) }
func (r *request) createSession() response {
	body, bad := readJSON[proto.CreateSessionRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	d, err := r.app.manager.CreateSession(r.change(), body)
	return result(201, d, err)
}
func (r *request) getSession() response { return ok(r.app.manager.Get(r.Context(), r.id())) }
func (r *request) conversation() response {
	full, bad := boolQuery(r.URL.RawQuery, "full")
	if bad.code != 0 {
		return bad
	}
	return ok(r.app.manager.Store().Conversation(r.Context(), r.id(), full))
}
func (r *request) sendMessage() response {
	body, bad := readJSON[proto.SendMessageRequest](r.Request)
	if bad.code != 0 {
		return bad
	}
	offer, err := r.app.manager.SendMessage(r.change(), r.id(), body.Text, body.Attachments, body.Idle)
	if offer != nil {
		return ok(offer, err)
	}
	return accepted(err)
}
func (r *request) withdrawMessage() response {
	message, err := r.app.manager.WithdrawMessage(r.change(), r.id(), r.PathValue("input_id"))
	return ok(&message, err)
}
func (r *request) interruptSession() response {
	return accepted(r.app.manager.Interrupt(r.change(), r.id()))
}
func (r *request) stopSession() response { return accepted(r.app.manager.Stop(r.change(), r.id())) }
func (r *request) resumeSession() response {
	data, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, defaultBodyLimit))
	if _, large := errors.AsType[*http.MaxBytesError](err); large {
		return plain(413, "Failed to buffer the request body: length limit exceeded")
	}
	if err != nil {
		return plain(400, "Failed to buffer the request body: "+err.Error())
	}
	var body proto.ResumeRequest
	if len(bytes.Trim(data, " \t\n\f\r")) > 0 {
		body, err = proto.Unmarshal[proto.ResumeRequest](data)
		if err != nil {
			return failure(400, "invalid body: "+err.Error())
		}
	}
	return accepted(r.app.manager.ResumeOn(r.change(), r.id(), body))
}
func (r *request) archiveSession() response {
	return noContent(r.app.manager.SetArchived(r.change(), r.id(), true))
}
func (r *request) unarchiveSession() response {
	return noContent(r.app.manager.SetArchived(r.change(), r.id(), false))
}
func (r *request) pinSession() response {
	return noContent(r.app.manager.SetPinned(r.change(), r.id(), true))
}
func (r *request) unpinSession() response {
	return noContent(r.app.manager.SetPinned(r.change(), r.id(), false))
}
func (r *request) sessionTeam() response { return listResult(r.app.manager.Team(r.Context(), r.id())) }
func (r *request) sessionGraph() response {
	q := r.query()
	at := q.integer("at")
	if q.bad.code != 0 {
		return q.bad
	}
	return ok(r.app.manager.Graph(r.Context(), r.id(), at))
}
func (r *request) sessionTimeline() response { return ok(r.app.manager.Timeline(r.Context(), r.id())) }
