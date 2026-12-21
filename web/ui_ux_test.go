package web

import (
	"strings"
	"testing"
)

func TestPhase3UIUXEnhancementsEmbedded(t *testing.T) {
	h := Handler(testAuthenticator(true))
	page := request(t, h, "/").Body.String()
	appJS := request(t, h, "/js/app.js").Body.String()
	threadsJS := request(t, h, "/js/threads.js").Body.String()
	mentionJS := request(t, h, "/js/thread-mentions.js").Body.String()
	pollsJS := request(t, h, "/js/polls.js").Body.String()
	canvasJS := request(t, h, "/js/ai-canvas.js").Body.String()
	chatCSS := request(t, h, "/css/chat.css").Body.String()

	// Poll modal dynamic note & disabled remove button when <= 2 options.
	if !strings.Contains(page, `id="pollVisibilityNote"`) {
		t.Fatal("missing pollVisibilityNote")
	}
	if !strings.Contains(pollsJS, "function updateVisibilityNote()") || !strings.Contains(pollsJS, "function syncOptionRemoveButtons()") {
		t.Fatal("polls.js missing dynamic visibility note or remove button guard")
	}

	// Help typo fix, shortcut hint, Japanese online users count.
	if strings.Contains(page, "後に棄され") || !strings.Contains(page, "後に破棄され") {
		t.Fatal("help modal typo was not fixed")
	}
	if !strings.Contains(page, "0人接続中") || !strings.Contains(appJS, "`${count}人接続中`") {
		t.Fatal("online users badge is not localized in Japanese")
	}
	if !strings.Contains(page, "composer-shortcut-hint") {
		t.Fatal("missing composer shortcut hint")
	}

	// Shared confirmation modal replaces window.confirm in chat/thread/poll/canvas.
	if !strings.Contains(page, `id="confirmActionModal"`) || !strings.Contains(appJS, "window.confirmAction = confirmAction;") {
		t.Fatal("missing shared confirmAction modal")
	}
	for name, src := range map[string]string{"threads.js": threadsJS, "polls.js": pollsJS, "ai-canvas.js": canvasJS} {
		if !strings.Contains(src, "confirmAction") {
			t.Fatalf("%s does not use confirmAction", name)
		}
	}

	// Jump-to-latest button, sending spinner, Cmd shortcut, Ctrl/Cmd+K quick switcher.
	for _, want := range []string{`id="jumpToLatest"`, `class="messages-stage"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("index.html missing %q", want)
		}
	}
	for _, want := range []string{
		"function updateJumpToLatest()",
		"S.sending = true;",
		"(e.ctrlKey || e.metaKey) && e.key === \"Enter\"",
		`event.key.toLowerCase() === "k"`,
		"function createMessageCopyButton(message)",
		"reaction-quick-bar",
		"async function stageChannelFiles(files)",
		"function avatarToneClass(id)",
		"function setNotificationTabAria(activeID)",
	} {
		if !strings.Contains(appJS, want) {
			t.Fatalf("app.js missing Phase 3 enhancement %q", want)
		}
	}

	// Thread & mention UX enhancements.
	for _, want := range []string{"async function stageThreadFiles(files)", "createMessageCopyButton", `e.key === "ArrowLeft"`, "setNotificationTabAria"} {
		if !strings.Contains(threadsJS, want) {
			t.Fatalf("threads.js missing %q", want)
		}
	}
	if !strings.Contains(mentionJS, "avatarToneClass") {
		t.Fatal("thread-mentions.js missing avatarToneClass")
	}

	// AI canvas Esc close, persisted width, keyboard resize.
	for _, want := range []string{"minihub_canvas_width", `e.key === "Escape"`, `e.key === "ArrowLeft"`} {
		if !strings.Contains(canvasJS, want) {
			t.Fatalf("ai-canvas.js missing %q", want)
		}
	}

	// Notification center ARIA tabs.
	for _, want := range []string{`role="tab"`, `aria-selected="true"`, `aria-controls="mentionList"`, `role="tabpanel"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("notification center missing ARIA attribute %q", want)
		}
	}

	// CSS styles for Phase 3 additions.
	for _, want := range []string{".messages-stage", ".jump-to-latest", ".composer-shortcut-hint", ".reaction-quick-bar", ".avatar-tone-0", ".avatar-tone-5", ".message-copy-action"} {
		if !strings.Contains(chatCSS, want) {
			t.Fatalf("chat.css missing %q", want)
		}
	}
}
