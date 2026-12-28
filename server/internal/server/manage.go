package server

import (
	"context"

	"calin/internal/proto"
)

const sessionPath = apiRoot + "/sessions/{id}"

var manageRoutes = []route{
	{"GET", apiRoot + "/sessions", signedIn, (*request).listSessions},
	{"POST", apiRoot + "/sessions", paired, (*request).createSession},
	{"GET", sessionPath, signedIn, (*request).getSession},
	{"GET", sessionPath + "/conversation", paired, (*request).conversation},
	{"POST", sessionPath + "/messages", paired, (*request).sendMessage},
	{"POST", sessionPath + "/inputs/{input_id}/withdraw", paired, (*request).withdrawMessage},
	{"POST", sessionPath + "/interrupt", signedIn, (*request).interruptSession},
	{"POST", sessionPath + "/stop", signedIn, (*request).stopSession},
	{"POST", sessionPath + "/resume", paired, (*request).resumeSession},
	{"POST", sessionPath + "/archive", paired, (*request).archiveSession},
	{"POST", sessionPath + "/unarchive", paired, (*request).unarchiveSession},
	{"PUT", sessionPath + "/model", paired, (*request).setModel},
	{"PUT", sessionPath + "/todo", paired, (*request).setTodo},
	{"PUT", sessionPath + "/effort", paired, (*request).setEffort},
	{"PUT", sessionPath + "/auto-resume", paired, (*request).setAutoResume},
	{"PUT", sessionPath + "/advisor", paired, (*request).setAdvisor},
	{"PUT", sessionPath + "/title", paired, (*request).renameSession},
	{"POST", sessionPath + "/pin", signedIn, (*request).pinSession},
	{"POST", sessionPath + "/unpin", signedIn, (*request).unpinSession},
	{"POST", sessionPath + "/permissions/{request_id}", paired, (*request).resolvePermission},
	{"POST", sessionPath + "/questions/{question_id}", paired, (*request).answerQuestion},
	{"GET", sessionPath + "/graph", signedIn, (*request).sessionGraph},
	{"GET", sessionPath + "/team", signedIn, (*request).sessionTeam},
	{"GET", sessionPath + "/timeline", signedIn, (*request).sessionTimeline},
}

func (r *request) change() context.Context { return context.WithoutCancel(r.Context()) }
func (r *request) id() string              { return r.PathValue("id") }

func result(code int, value proto.Message, err error) response {
	if err != nil {
		return coreFailure(err)
	}
	if value == nil {
		return response{code: code}
	}
	return jsonResponse(code, value)
}

func ok(value proto.Message, err error) response { return result(200, value, err) }
func accepted(err error) response                { return result(202, nil, err) }
func noContent(err error) response               { return result(204, nil, err) }

func listResult[T any, P interface {
	*T
	proto.Message
}](items []T, err error) response {
	if err != nil {
		return coreFailure(err)
	}
	return jsonList(pointers[T, P](items))
}

func pointers[T any, P interface{ *T }](items []T) []P {
	list := make([]P, len(items))
	for i := range items {
		list[i] = &items[i]
	}
	return list
}
