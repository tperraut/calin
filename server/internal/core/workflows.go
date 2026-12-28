package core

import (
	"strconv"
	"strings"

	"calin/internal/proto"
)

const (
	loopLabelPrefix = "Up to "
	loopLabelSuffix = " times"
)

// LoopMax reads a loop's limit back from its label: the wire type has no other place for it.
func LoopMax(node *proto.WorkflowNodeInfo) *uint32 {
	if node.Kind != "loop" {
		return nil
	}
	count, ok := strings.CutPrefix(node.Label, loopLabelPrefix)
	if ok {
		count, ok = strings.CutSuffix(count, loopLabelSuffix)
	}
	if !ok {
		return nil
	}
	limit, err := strconv.ParseUint(strings.TrimPrefix(count, "+"), 10, 32)
	if err != nil {
		return nil
	}
	value := uint32(limit)
	return &value
}
