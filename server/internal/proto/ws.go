package proto

// A frame sent by the client on `/api/v1/ws`. One JSON object per text frame.
//
//wire:union tag=op
//sumtype:decl
type ClientMsg interface {
	Message
	isClientMsg()
}

// Start receiving a topic.
//
// For `session:<id>`, the server first replays every event with
// `seq > after_seq` (all of them when `after_seq` is absent), then sends
// `subscribed`, then live events. For `sessions`, the server sends one
// `session_upserted` per existing session, then `subscribed`, then updates.
//
//wire:variant ClientMsg subscribe
type ClientSubscribe struct {
	Topic    string  `json:"topic"`
	AfterSeq *uint64 `json:"after_seq" ts:"optional"`
}

//wire:variant ClientMsg unsubscribe
type ClientUnsubscribe struct {
	Topic string `json:"topic"`
}

//wire:variant ClientMsg ping
type ClientPing struct{}

// A frame sent by the server on `/api/v1/ws`.
//
//wire:union tag=op
//sumtype:decl
type ServerMsg interface {
	Message
	isServerMsg()
}

// Replay for `topic` is complete; everything after this frame is live.
//
//wire:variant ServerMsg subscribed
type ServerSubscribed struct {
	Topic string `json:"topic"`

	// Newest sequence number at the time of the subscription. 0 for `sessions`.
	HeadSeq uint64 `json:"head_seq"`
}

// An event of a session, on `session:<id>`. Delivered in `seq` order, never twice.
//
//wire:variant ServerMsg event
type ServerEvent struct {
	Topic string `json:"topic"`
	Event Event  `json:"event"`
}

// A session was created or changed, on `sessions`. Sent on every status
// change and every attached repo, and at most about once a second while
// other events are arriving.
//
//wire:variant ServerMsg session_upserted
type ServerSessionUpserted struct {
	Session Session `json:"session"`
}

// A read of a repo's pull requests found them different from the one
// before, on `sessions` (GitHub work spec, section 4). `repo_id` is the
// registry repo: a page that shows its pull requests loads them again.
//
//wire:variant ServerMsg work_changed
type ServerWorkChanged struct {
	RepoID string `json:"repo_id"`
}

// A new version of Calin was found, or an update started, moved on or
// failed, on `sessions`. Nothing is replayed: a page reads `GET /update`
// after `subscribed`.
//
//wire:variant ServerMsg update_changed
type ServerUpdateChanged struct {
	Update UpdateStatus `json:"update"`
}

//wire:variant ServerMsg pong
type ServerPong struct{}

// The last client frame could not be handled. The connection stays open.
//
//wire:variant ServerMsg error
type ServerError struct {
	Message string `json:"message"`

	// The topic of the refused `subscribe` or `unsubscribe`, when there is one.
	Topic *string `json:"topic" ts:"optional"`
}
