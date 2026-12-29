package proto

// The terminal socket: `GET /api/v1/sessions/{id}/terminals/ws`, and
// `GET /api/v1/terminals/ws` for a shell in the home repo that belongs to no
// session (workspace spec, section 9).
//
// Query parameters: `session_repo_id` (optional; session sockets only: the
// directory the shell starts in, the session's working directory when
// absent), `cols`, `rows`.
//
// One socket is one shell. Binary frames carry raw terminal bytes in both
// directions. Text frames are JSON: [`TermClientMsg`] from the client,
// [`TermServerMsg`] from the server. Closing the socket kills the shell.
//

//wire:union tag=op
//sumtype:decl
type TermClientMsg interface {
	Message
	isTermClientMsg()
}

//wire:variant TermClientMsg resize
type TermClientResize struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

//wire:union tag=op
//sumtype:decl
type TermServerMsg interface {
	Message
	isTermServerMsg()
}

// The shell exited. The server closes the socket after this frame.
//
//wire:variant TermServerMsg exit
type TermServerExit struct {
	Code *int32 `json:"code"`
}

// The shell could not be started. The server closes the socket after this frame.
//
//wire:variant TermServerMsg error
type TermServerError struct {
	Message string `json:"message"`
}
