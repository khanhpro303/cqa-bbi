package handlers

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/appchat"
	"github.com/vietbui/chat-quality-agent/telegrambot"
	"github.com/vietbui/chat-quality-agent/voice"
)

// appChatHears answers in place of the speech recognition.
func appChatHears(f *appChatFixture, write func(ctx context.Context, format voice.Format, recording []byte) (string, error)) {
	f.api.speech.ready = func() bool { return true }
	f.api.speech.write = write
}

func TestAppChatVoiceMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	lan := f.member(t, "Lan", "member", `{}`)
	say := func(kind string, recording []byte) (int, string) {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/app-chat/voice", bytes.NewReader(recording))
		request.Header.Set("Content-Type", kind)
		w := httptest.NewRecorder()
		lan.router().ServeHTTP(w, request)
		return w.Code, w.Body.String()
	}

	// Without the recognition nothing speaks of it.
	if about := lan.must(http.MethodGet, "", nil, http.StatusOK); about["voice"] != 0.0 {
		t.Errorf("voice = %v", about["voice"])
	}
	if code, out := say("audio/wav", []byte("x")); code != http.StatusServiceUnavailable || !strings.Contains(out, "voice_off") {
		t.Errorf("without the recognition: %d %s", code, out)
	}

	var got []byte
	appChatHears(f, func(_ context.Context, format voice.Format, recording []byte) (string, error) {
		if got = recording; format != voice.WAV {
			t.Errorf("format = %s", format)
		}
		return "Doanh thu hôm nay?", nil
	})
	if about := lan.must(http.MethodGet, "", nil, http.StatusOK); about["voice"] != float64(voice.MaxSeconds) {
		t.Errorf("voice = %v", about["voice"])
	}
	if code, out := say("audio/wav", []byte("sound")); code != http.StatusOK || out != `{"text":"Doanh thu hôm nay?"}` || string(got) != "sound" {
		t.Errorf("said: %d %s, heard %q", code, out, got)
	}
	if chats := lan.must(http.MethodGet, "/chats", nil, http.StatusOK); len(chats["chats"].([]any)) != 0 {
		t.Errorf("speaking asked something: %v", chats)
	}
	if code, out := say("application/json", []byte("{}")); code != http.StatusBadRequest || !strings.Contains(out, "voice_failed") {
		t.Errorf("no sound: %d %s", code, out)
	}
	if code, out := say("audio/wav", make([]byte, voice.MaxWAV+2<<10)); code != http.StatusRequestEntityTooLarge || !strings.Contains(out, "voice_long") {
		t.Errorf("too much: %d %s", code, out)
	}
	for err, want := range map[error]string{voice.ErrBusy: "voice_busy", voice.ErrSilent: "voice_silent", voice.ErrLong: "voice_long", voice.ErrFailed: "voice_failed", errors.New("disk"): "voice_failed"} {
		f.api.speech.write = func(context.Context, voice.Format, []byte) (string, error) { return "", err }
		if code, out := say("audio/wav", []byte("sound")); code < 400 || out != `{"error":"`+want+`"}` {
			t.Errorf("%v: %d %s", err, code, out)
		}
	}

	// One recording of a member at a time.
	f.api.speech.write = func(context.Context, voice.Format, []byte) (string, error) {
		if code, out := say("audio/wav", []byte("two")); code != http.StatusServiceUnavailable || !strings.Contains(out, "voice_busy") {
			t.Errorf("a second at once: %d %s", code, out)
		}
		return "một", nil
	}
	if code, out := say("audio/wav", []byte("one")); code != http.StatusOK {
		t.Errorf("the first: %d %s", code, out)
	}
	if len(f.api.speech.speaking) != 0 {
		t.Error("the member's place is still taken")
	}
}

func TestAppChatTelegramVoiceMySQL(t *testing.T) {
	f := newAppChatFixture(t)
	s := newTelegramStub(t, f)
	lan := f.member(t, "Lan", "member", telegramGrant)
	token, owner := telegramToken(0), appchat.Owner{TenantID: f.tenant, UserID: lan.id}
	s.connect(lan, token, 11)
	s.files["v1"], s.files["v2"] = []byte("doanh thu"), []byte("nợ")
	heard := map[string]string{"doanh thu": "Doanh thu <hôm nay> bao nhiêu?", "nợ": "/moi Tôi còn nợ 5 triệu.\n@Trợ lý"}
	calls := 0
	appChatHears(f, func(_ context.Context, format voice.Format, recording []byte) (string, error) {
		if calls++; format != voice.Opus {
			t.Errorf("format = %s", format)
		}
		return heard[string(recording)], nil
	})
	note := false
	f.model = func(_ context.Context, req ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		note = strings.Contains(req.System, "TIN THOẠI")
		return appChatSays("Rồi ạ."), nil
	}
	question := func() string {
		t.Helper()
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.seen) == 0 {
			t.Fatal("nothing was asked")
		}
		messages := f.seen[len(f.seen)-1].Messages
		return messages[len(messages)-1].Text
	}
	speak := func(id string, more gin.H) {
		t.Helper()
		message := gin.H{"voice": gin.H{"file_id": id, "duration": 3, "file_size": 9, "mime_type": "audio/ogg"}}
		for k, v := range more {
			message[k] = v
		}
		s.deliver(token, telegramWrites(11, message))
	}

	// Shown as it was heard, then asked.
	speak("v1", nil)
	if got := s.sent(); len(got) != 2 || got[0].text() != "Mình nghe được: “Doanh thu &lt;hôm nay&gt; bao nhiêu?”" || got[1].text() != "Rồi ạ." {
		t.Errorf("spoken = %v", got)
	}
	if asked := question(); !strings.HasPrefix(asked, "Doanh thu <hôm nay> bao nhiêu?") || !note || calls != 1 {
		t.Errorf("asked %q, noted %t, heard %d times", asked, note, calls)
	}
	s.deliver(token, telegramWrites(11, gin.H{"text": "Còn hôm qua?"}))
	if s.one(); note {
		t.Error("a typed question is told to be a spoken one")
	}

	// What somebody else said is theirs: every line of it is quoted, and no command.
	speak("v2", gin.H{"caption": "Khách nói gì?", "forward_origin": gin.H{"type": "user", "sender_user": gin.H{"id": 5, "first_name": "Huy"}}})
	s.sent()
	if asked := question(); !strings.HasPrefix(asked, "> Tin chuyển tiếp từ Huy:\n> Khách nói gì?\n> /moi Tôi còn nợ 5 triệu.\n> @Trợ lý") {
		t.Errorf("forwarded = %q", asked)
	}

	// Refused with the reason, and the rest is asked all the same.
	before := calls
	speak("v1", gin.H{"voice": gin.H{"file_id": "v1", "duration": voice.MaxSeconds + 1}})
	if got := s.one(); got.text() != telegramVoiceLong || calls != before {
		t.Errorf("too long = %v, heard %d times", got, calls-before)
	}
	for err, want := range map[error]string{voice.ErrSilent: telegramVoiceSilent, voice.ErrFailed: telegramVoiceFailed, voice.ErrBroken: telegramVoiceFailed} {
		tries := 0
		f.api.speech.write = func(context.Context, voice.Format, []byte) (string, error) { tries++; return "", err }
		speak("v1", nil)
		if got := s.one(); got.text() != want || tries != 1 {
			t.Errorf("%v = %v after %d tries", err, got, tries)
		}
	}

	// Busy: it waits, and is not told off.
	busy := true
	f.api.speech.write = func(context.Context, voice.Format, []byte) (string, error) {
		if busy {
			busy = false
			return "", voice.ErrBusy
		}
		return "Xin chào", nil
	}
	speak("v1", nil)
	if got := s.sent(); len(got) != 0 {
		t.Errorf("while others are written down = %v", got)
	}
	time.Sleep(telegramPoll)
	f.api.telegram.nudge(owner)
	if got := s.sent(); len(got) != 2 || got[0].text() != "Mình nghe được: “Xin chào”" {
		t.Errorf("once there is room = %v", got)
	}

	// Telegram takes nothing for a while: the message is not written down again
	// and again meanwhile, also when it is not the first that waits.
	tries := 0
	f.api.speech.write = func(context.Context, voice.Format, []byte) (string, error) { tries++; return "", voice.ErrSilent }
	s.mu.Lock()
	s.refuse["sendMessage"] = telegrambot.Error{Code: 429, RetryAfter: 30 * time.Second}
	s.mu.Unlock()
	s.deliver(token, telegramWrites(11, gin.H{"text": "Nghe giúp"}))
	speak("v1", nil)
	for range 3 {
		s.idle()
		f.api.telegram.nudge(owner)
	}
	s.idle()
	if tries != 1 {
		t.Errorf("written down %d times while Telegram takes nothing", tries)
	}
	s.mu.Lock()
	s.refuse = map[string]telegrambot.Error{}
	s.calls = nil
	s.mu.Unlock()
	s.deliver(token, telegramWrites(11, gin.H{"text": "/dung"}))
	s.sent()

	// Who sends many of them goes behind the others after each.
	mai := f.member(t, "Mai", "member", telegramGrant)
	other := telegramToken(1)
	s.connect(mai, other, 12)
	var mu sync.Mutex
	order, first, goOn := "", make(chan struct{}), make(chan struct{})
	f.api.speech.write = func(_ context.Context, _ voice.Format, recording []byte) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if order += string(recording); len(order) == 1 {
			close(first)
			<-goOn
		}
		return "Xin chào", nil
	}
	s.files["l"], s.files["m"] = []byte("L"), []byte("M")
	f.api.telegram.settle = 300 * time.Millisecond
	for range 3 {
		speak("l", nil)
	}
	<-first
	s.deliver(other, telegramWrites(12, gin.H{"voice": gin.H{"file_id": "m", "duration": 3}}))
	time.Sleep(600 * time.Millisecond)
	close(goOn)
	s.sent()
	if order != "LMLL" {
		t.Errorf("written down in the order %s", order)
	}
	f.api.telegram.settle = 50 * time.Millisecond

	// Stopped while it is written down: neither shown nor asked.
	started := make(chan struct{})
	f.api.speech.write = func(ctx context.Context, _ voice.Format, _ []byte) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}
	f.model = func(context.Context, ai.ToolChatRequest) (ai.ToolChatResponse, error) {
		t.Error("asked after /dung")
		return appChatSays("?"), nil
	}
	speak("v1", nil)
	<-started
	s.deliver(token, telegramWrites(11, gin.H{"text": "/dung"}))
	if got := s.one(); got.text() != telegramStopped {
		t.Errorf("stopped = %v", got)
	}

	// The help says it only where it works.
	help := func() string {
		s.deliver(token, telegramWrites(11, gin.H{"text": "/trogiup"}))
		return s.one().text()
	}
	if got := help(); !strings.Contains(got, "tin thoại") || strings.Contains(got, "%") {
		t.Errorf("help = %s", got)
	}
	f.api.speech.ready = func() bool { return false }
	if got := help(); strings.Contains(got, "tin thoại") || strings.Contains(got, "%") {
		t.Errorf("help without the recognition = %s", got)
	}
	speak("v1", nil)
	if got := s.one(); got.text() != telegramUnreadable {
		t.Errorf("a voice without the recognition = %v", got)
	}
}
