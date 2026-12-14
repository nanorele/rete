package modal

import (
	"testing"

	"rete/internal/ui/workspace"
)

func TestCloseConfirmListsAtMostAFewNames(t *testing.T) {
	var dirty []*workspace.RequestTab
	for i := 0; i < 40; i++ {
		dirty = append(dirty, workspace.NewRequestTab("req"))
	}
	_, names := CloseMessage(dirty)
	if len(names) > 9 {
		t.Fatalf("%d names listed: the list pushes the Save / Don't Save / Cancel buttons out of the dialog", len(names))
	}
	if last := names[len(names)-1]; last != "…and 32 more" {
		t.Fatalf("the tail must be summarised, got %q", last)
	}
}

func TestCloseMessageNamesTheOnlyTabInTheQuestion(t *testing.T) {
	tab := workspace.NewRequestTab("orders")
	msg, names := CloseMessage([]*workspace.RequestTab{tab})
	if names != nil {
		t.Fatalf("a single tab must not be listed, got %q", names)
	}
	if want := "Do you want to save the changes you made to " + tab.GetCleanTitle() + "?"; msg != want {
		t.Fatalf("message = %q, want %q", msg, want)
	}
}

func TestCloseMessageListsEveryTabUpToTheLimit(t *testing.T) {
	var dirty []*workspace.RequestTab
	for i := 0; i < 8; i++ {
		dirty = append(dirty, workspace.NewRequestTab("req"))
	}
	msg, names := CloseMessage(dirty)
	if len(names) != 8 {
		t.Fatalf("%d names listed, want all 8", len(names))
	}
	if want := "Do you want to save the changes to the following 8 requests?"; msg != want {
		t.Fatalf("message = %q, want %q", msg, want)
	}
}
