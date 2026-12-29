package manager

import (
	"context"
	"os"
	"time"

	"calin/internal/core"
	"calin/internal/proto"
)

// StageAttachment checks an upload and keeps it until a message names it.
func (m *Manager) StageAttachment(name string, data []byte) (proto.Attachment, error) {
	return m.attachments.Stage(name, data, time.Now())
}

// UnstageAttachment forgets an upload no message named.
func (m *Manager) UnstageAttachment(id string) error { return m.attachments.Unstage(id) }

// staged are the uploads ids names, within the limits of one message.
func (m *Manager) staged(ids []string) ([]proto.Attachment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return m.attachments.Staged(ids)
}

// Attachment is one attachment of the session, with its bytes.
func (m *Manager) Attachment(ctx context.Context, sessionID, id string) (proto.Attachment, []byte, error) {
	if _, err := m.Get(ctx, sessionID); err != nil {
		return proto.Attachment{}, nil, err
	}
	attachment, path, err := m.attachments.Find(sessionID, id)
	if err != nil {
		return proto.Attachment{}, nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return proto.Attachment{}, nil, core.Storage(err)
	}
	return attachment, data, nil
}

// Attachments are those the session still has.
func (m *Manager) Attachments(ctx context.Context, sessionID string) ([]proto.Attachment, error) {
	if _, err := m.Get(ctx, sessionID); err != nil {
		return nil, err
	}
	return m.attachments.List(sessionID), nil
}

// DeleteAttachment deletes one attachment of the session and records it.
func (m *Manager) DeleteAttachment(ctx context.Context, sessionID, id string) error {
	if _, err := m.Get(ctx, sessionID); err != nil {
		return err
	}
	if err := m.refuseImported(sessionID); err != nil {
		return err
	}
	if err := m.attachments.Delete(sessionID, id); err != nil {
		return err
	}
	return m.recordDeleted(ctx, sessionID, []string{id})
}

func (m *Manager) recordDeleted(ctx context.Context, sessionID string, ids []string) error {
	_, err := m.record(ctx, sessionID, &proto.EventAttachmentsDeleted{AttachmentIDs: ids})
	return err
}

// deleteAllAttachments deletes every attachment of the session; it is recorded when there were any.
func (m *Manager) deleteAllAttachments(ctx context.Context, sessionID string) error {
	if err := m.refuseImported(sessionID); err != nil {
		return err
	}
	var ids []string
	for _, attachment := range m.attachments.List(sessionID) {
		if err := m.attachments.Delete(sessionID, attachment.ID); err != nil {
			return err
		}
		ids = append(ids, attachment.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	return m.recordDeleted(ctx, sessionID, ids)
}
