package agent

import (
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/message"
)

func TestSideQuestionContextKeepsOnlyConversationTail(t *testing.T) {
	msgs := []message.Message{
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "old question"}}},
		{Role: message.Assistant, Parts: []message.ContentPart{message.TextContent{Text: "old answer"}}},
		{Role: message.Tool, Parts: []message.ContentPart{message.TextContent{Text: "tool output"}}},
		{Role: message.Assistant, Parts: []message.ContentPart{message.ReasoningContent{Thinking: "hidden"}}},
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "new question"}}},
	}
	got := sideQuestionContext(msgs)
	if !strings.Contains(got, "new question") {
		t.Errorf("context = %q, want the newest message", got)
	}
	if strings.Contains(got, "tool output") {
		t.Errorf("context = %q, tool output must not be sent", got)
	}
	if strings.Contains(got, "hidden") {
		t.Errorf("context = %q, reasoning must not be sent", got)
	}
	if strings.Count(got, "User:") != 2 || strings.Count(got, "Assistant:") != 1 {
		t.Errorf("context = %q, want the conversation roles only", got)
	}
}

func TestSideQuestionContextTrimsToBudget(t *testing.T) {
	long := strings.Repeat("x", sideQuestionMaxChars+100)
	msgs := []message.Message{
		{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: long}}},
	}
	got := sideQuestionContext(msgs)
	if len([]rune(got)) > sideQuestionMaxChars {
		t.Errorf("context is %d runes, want at most %d", len([]rune(got)), sideQuestionMaxChars)
	}
}
