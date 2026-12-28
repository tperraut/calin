package server

var liveRoutes = []route{
	{"GET", apiRoot + "/ws", paired, (*request).events},
}
