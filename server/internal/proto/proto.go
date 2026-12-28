// Package proto holds the wire types shared by the Calin server and the web app: REST bodies,
// WebSocket frames and session events. The TypeScript twins in packages/client/src/gen and the
// JSON codec in codec_gen.go are generated from the declarations here; package gen documents the
// tags and directives they carry.
//
// The JSON is what serde reads and writes for the Rust types of the same names.
package proto

//go:generate go run ./gen

import "strings"

// Topic carrying [ServerSessionUpserted] for every session and [ServerWorkChanged] for every repo.
const TopicSessions = "sessions"

const sessionTopicPrefix = "session:"

// SessionTopic is the topic carrying the events of one session.
func SessionTopic(sessionID string) string {
	return sessionTopicPrefix + sessionID
}

func ParseSessionTopic(topic string) (string, bool) {
	id, ok := strings.CutPrefix(topic, sessionTopicPrefix)
	if !ok || id == "" {
		return "", false
	}
	return id, true
}
