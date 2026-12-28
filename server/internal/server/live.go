package server

var liveRoutes = []route{
	{"GET", apiRoot + "/ws", paired, (*request).events},
	{"GET", apiRoot + "/sessions/{id}/terminals/ws", paired, (*request).terminal},
	{"GET", apiRoot + "/terminals/ws", paired, (*request).homeTerminal},
	{"POST", apiRoot + "/mcp/{token}", tool, (*request).callTool},
}
