package store

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"calin/internal/core"
	"calin/internal/proto"
)

// NewSession is what a session is created with. The store assigns the id and the timestamps.
type NewSession struct {
	Title          string
	Prompt         string
	Runner         string
	PermissionMode proto.PermissionMode
	// Workflow is the one the session runs; nil for the built-in `quick`.
	Workflow *string
	// AutoResume is automatic resume after a usage limit; nil is on.
	AutoResume *bool
	// Advisor is the lead's, where its runner has one; nil is off.
	Advisor *bool
	// Issue is the one the session starts from.
	Issue *proto.IssueRef
	// AutomationID is the automation that starts the session.
	AutomationID *string
	SessionSetup
}

// SessionSetup is what a session was asked to run with, beyond what [proto.Session] carries. It is
// kept so that the agent can be started again the way it was first started.
type SessionSetup struct {
	TaskPreferences *proto.TaskPreferences
	Model           *string
	// Effort is the lead's as created; the index has the newer one.
	Effort *proto.Effort
	Role   *string
	// Instructions are those of the lead's role, as they were at creation.
	Instructions *string
	// Agent is the Claude Code agent the lead runs as, as at creation.
	Agent *string
	// Repos are the ones the request asked for, in order.
	Repos []proto.AttachRepoRequest
	// Dispatch is set for a child session: who dispatched it, and from where.
	Dispatch *Dispatch
	// Context is what the agent is handed after the prompt, and the transcript does not show.
	Context *string
	// Attachments are the files sent with the prompt (workspace spec, section 1).
	Attachments []proto.Attachment
	// Branches name, by repo id, the branch to work on instead of the session's own.
	Branches map[string]string
}

// Dispatch is how a child session came to be. It is kept in the child's session.json.
type Dispatch struct {
	ParentSessionID string `json:"parent_session_id"`
	RootSessionID   string `json:"root_session_id"`
	// AgentID is the agent that dispatched the child: its report goes back to it.
	AgentID string `json:"agent_id"`
	// LeadAgentID is the id of the child's lead agent, fixed before that agent starts so that the
	// dispatch message can be addressed to it.
	LeadAgentID string `json:"lead_agent_id"`
	// MessageID is the `dispatch` message, which the child's reports answer.
	MessageID string `json:"message_id"`
	// StartPoints name, by repo id, the commit the child's branch starts at.
	StartPoints map[string]string `json:"start_points"`
}

// session.json is the session as it was created, with these members around its own.
type metaBefore struct {
	TaskPreferences *proto.TaskPreferences `json:"task_preferences,omitzero"`
}

type metaAfter struct {
	Repos        []proto.AttachRepoRequest `json:"repos,omitempty"`
	Dispatch     *Dispatch                 `json:"dispatch,omitzero"`
	Context      *string                   `json:"context,omitzero"`
	Attachments  []proto.Attachment        `json:"attachments,omitempty"`
	Branches     map[string]string         `json:"branches,omitempty"`
	Instructions *string                   `json:"instructions,omitzero"`
	Agent        *string                   `json:"agent,omitzero"`
}

func encodeMeta(session *proto.Session, setup *SessionSetup) ([]byte, error) {
	before, err := json.Marshal(metaBefore{setup.TaskPreferences})
	if err != nil {
		return nil, core.EncodingFailure(err)
	}
	own, err := proto.Marshal(session)
	if err != nil {
		return nil, core.EncodingFailure(err)
	}
	after, err := json.Marshal(metaAfter{
		setup.Repos, setup.Dispatch, setup.Context, setup.Attachments, setup.Branches,
		setup.Instructions, setup.Agent,
	}, json.Deterministic(true))
	if err != nil {
		return nil, core.EncodingFailure(err)
	}
	return joinObjects(before, own, after), nil
}

func joinObjects(objects ...[]byte) []byte {
	joined := []byte("{")
	for _, object := range objects {
		members := bytes.TrimSuffix(bytes.TrimPrefix(object, []byte("{")), []byte("}"))
		if len(joined) > 1 && len(members) > 0 {
			joined = append(joined, ',')
		}
		joined = append(joined, members...)
	}
	return append(joined, '}')
}

func decodeMeta(data []byte) (*proto.Session, *SessionSetup, error) {
	session, err := proto.Unmarshal[proto.Session](data)
	if err != nil {
		return nil, nil, core.EncodingFailure(err)
	}
	var extra struct {
		metaBefore
		metaAfter
	}
	if err := json.Unmarshal(data, &extra, jsontext.AllowDuplicateNames(true)); err != nil {
		return nil, nil, core.EncodingFailure(err)
	}
	return &session, &SessionSetup{
		TaskPreferences: extra.TaskPreferences,
		Model:           session.Model,
		Effort:          session.Effort,
		Role:            session.Role,
		Instructions:    extra.Instructions,
		Agent:           extra.Agent,
		Repos:           extra.Repos,
		Dispatch:        extra.Dispatch,
		Context:         extra.Context,
		Attachments:     extra.Attachments,
		Branches:        extra.Branches,
	}, nil
}

// readMeta is the session as it was created, before any event; nil when the directory holds
// nothing to rebuild a session from.
func (s *Store) readMeta(sessionID string) (*proto.Session, error) {
	data, err := os.ReadFile(s.home.MetaPath(sessionID))
	if errors.Is(err, fs.ErrNotExist) {
		return s.deriveMeta(sessionID)
	}
	if err != nil {
		return nil, core.Storage(err)
	}
	session, _, err := decodeMeta(data)
	if err != nil {
		return nil, err
	}
	if session.ID != sessionID {
		return nil, core.CorruptLog(sessionID, fmt.Sprintf("session.json describes session %s", session.ID))
	}
	session.Status = proto.SessionStatusQueued
	session.HeadSeq = 0
	session.UpdatedAt = session.CreatedAt
	return session, nil
}

// deriveMeta does its best for a log without session.json: the prompt and the runner are in the
// events, a custom title is not.
func (s *Store) deriveMeta(sessionID string) (*proto.Session, error) {
	file, err := os.Open(s.home.LogPath(sessionID))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, core.Storage(err)
	}
	defer file.Close()
	start, err := readLogStart(newLineReader(file))
	if start == nil || err != nil {
		return nil, err
	}
	session := &proto.Session{
		ID:             sessionID,
		Status:         proto.SessionStatusQueued,
		Runner:         "unknown",
		PermissionMode: proto.PermissionModeAsk,
		RootSessionID:  sessionID,
		CreatedAt:      start.createdAt,
		UpdatedAt:      start.createdAt,
	}
	if start.prompt != nil {
		session.Prompt = *start.prompt
	}
	session.Title = core.DefaultTitle(session.Prompt)
	if start.runner != nil {
		session.Runner = *start.runner
	}
	return session, nil
}

// logStart is what the first events of a log say: when it began, the first prompt and the runner
// of the first agent.
type logStart struct {
	createdAt      int64
	prompt, runner *string
}

// readLogStart reads up to the first line that is not an event; nil for a log without one event.
func readLogStart(lines *lineReader) (*logStart, error) {
	var start *logStart
	for start == nil || start.prompt == nil || start.runner == nil {
		line, _, err := lines.next()
		if err != nil {
			if core.IsKind(err, core.IO) {
				return nil, err
			}
			return start, nil
		}
		event, err := proto.Unmarshal[proto.Event](line)
		if err != nil {
			return start, nil
		}
		if start == nil {
			start = &logStart{createdAt: event.TS}
		}
		if sent, ok := event.Body.(*proto.EventUserMessage); ok && start.prompt == nil {
			start.prompt = &sent.Text
		}
		if spawned, ok := event.Body.(*proto.EventAgentSpawned); ok && start.runner == nil {
			start.runner = &spawned.Agent.Runner
		}
	}
	return start, nil
}
