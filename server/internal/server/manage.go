package server

var manageRoutes = []route{
	{"GET", apiRoot + "/sessions", signedIn, (*request).listSessions},
}

func (r *request) listSessions() response {
	sessions, err := r.app.manager.List(r.Context())
	if err != nil {
		return coreFailure(err)
	}
	return jsonList(pointers(sessions))
}

func pointers[T any](items []T) []*T {
	list := make([]*T, len(items))
	for i := range items {
		list[i] = &items[i]
	}
	return list
}
