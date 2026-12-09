package deliver

import (
	"strings"
	"testing"

	"github.com/AmmarAlGhifary/control-tower/internal/mailbox"
)

func TestFormat(t *testing.T) {
	got := Format(mailbox.Message{ID: "01ABC", From: "dev", Sender: "agent", Body: "done\x1b[201~\x1b]0;x\x07 ok\n", ReplyTo: "01XYZ"})
	want := "[tower] message from dev (agent, not the user) · id 01ABC · reply to 01XYZ\ndone ok\n---\nReply with: tower reply 01ABC \"<message>\""
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if u := Format(mailbox.Message{ID: "1", From: "user", Sender: "user", Body: "stop"}); !strings.Contains(u, "(from the user)") || strings.Contains(u, "Reply with") {
		t.Fatalf("user message: %s", u)
	}
	if u := Format(mailbox.Message{ID: "1", From: "unverified", Sender: "unverified", Body: "x"}); !strings.Contains(u, "(unverified sender)") {
		t.Fatalf("unverified message: %s", u)
	}
}
