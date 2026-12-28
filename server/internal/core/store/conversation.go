package store

import (
	"strings"

	"calin/internal/proto"
)

// itemKind says how the conversation shows an item; empty for an event that is not about one.
func itemKind(body proto.EventBody) string {
	var item *proto.Item
	if started, ok := body.(*proto.EventItemStarted); ok {
		item = &started.Item
	} else if completed, ok := body.(*proto.EventItemCompleted); ok {
		item = &completed.Item
	} else {
		return ""
	}
	switch content := item.Content.(type) {
	case *proto.ContentTool:
		if len(content.Locations) > 0 {
			return "located_tool"
		}
		return "tool"
	case *proto.ContentText:
		if strings.TrimSpace(content.Text) != "" {
			return "text"
		}
	case *proto.ContentReasoning:
	}
	return "hidden"
}

// conversationKeys names the row of the conversation the event belongs to, and the tool call it
// is about when that row needs it. Both are empty for none.
func conversationKeys(event *proto.Event) (key string, tool *string) {
	switch body := event.Body.(type) {
	case *proto.EventUserMessage:
		return "user:" + event.ID, nil
	case *proto.EventInputQueued:
		return "user:" + body.InputID, nil
	case *proto.EventInputHanded:
		return "user:" + body.InputID, nil
	case *proto.EventInputWithdrawn:
		return "user:" + body.InputID, nil
	case *proto.EventItemStarted:
		return itemKeys(&body.Item)
	case *proto.EventItemCompleted:
		return itemKeys(&body.Item)
	case *proto.EventItemDelta:
		return "item:" + body.ItemID, nil
	case *proto.EventQuestionAsked:
		return "question:" + body.Question.ID, nil
	case *proto.EventQuestionAnswered:
		return "question:" + body.QuestionID, nil
	case *proto.EventPermissionRequested:
		return "permission:" + body.Request.ID, body.Request.ItemID
	case *proto.EventPermissionResolved:
		return "permission:" + body.RequestID, nil
	case *proto.EventMessageSent:
		return messageKey(&body.Message), nil
	case *proto.EventMessageReceived:
		return messageKey(&body.Message), nil
	case *proto.EventError, *proto.EventRepoCommandsProposed, *proto.EventBuildFoldersFreed:
		return event.ID, nil
	case *proto.EventSessionStatus, *proto.EventAgentSpawned, *proto.EventAgentStatus,
		*proto.EventAgentSession, *proto.EventPlanUpdated, *proto.EventUsage,
		*proto.EventContextUsage, *proto.EventCompaction, *proto.EventIdleReturn,
		*proto.EventToolOutputMeasured, *proto.EventRepoAttached, *proto.EventFileChanged,
		*proto.EventPullRequestOpened, *proto.EventPullRequestUpdated, *proto.EventWorkLinked,
		*proto.EventWorkUnlinked, *proto.EventWorkflowStarted, *proto.EventWorkflowNode,
		*proto.EventWorkflowFinished, *proto.EventLimits, *proto.EventSessionArchived,
		*proto.EventSessionPinned, *proto.EventSessionRenamed, *proto.EventStepsSet,
		*proto.EventTodoChanged, *proto.EventModelChanged, *proto.EventEffortChanged,
		*proto.EventAutoResumeChanged, *proto.EventAdvisorChanged, *proto.EventAutoResumeArmed,
		*proto.EventIgnored, *proto.EventAttachmentsDeleted, *proto.EventWorktreeRemoved,
		*proto.EventWorktreeRestored, *proto.EventBranchDeleted:
	}
	return "", nil
}

func itemKeys(item *proto.Item) (key string, tool *string) {
	if content, ok := item.Content.(*proto.ContentTool); ok && content.ToolKind == proto.ToolKindTask {
		tool = &item.ID
	}
	return "item:" + item.ID, tool
}

func messageKey(message *proto.AgentMessage) string {
	if message.Kind == proto.MessageKindDispatch {
		return "dispatch:" + message.ID
	}
	return "message:" + message.ID
}
