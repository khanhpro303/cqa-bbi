package voice

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vietbui/chat-quality-agent/sandbox"
)

// Speech is written down in a child of this test binary.
func TestMain(m *testing.M) {
	sandbox.Serve()
	os.Exit(m.Run())
}

// recognizer puts a program in place of the real one.
func recognizer(t *testing.T, script string) {
	t.Helper()
	at := t.TempDir()
	if err := os.WriteFile(filepath.Join(at, "voice-recognizer"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"vi.tzf", "silero_vad.onnx"} {
		if err := os.WriteFile(filepath.Join(at, model), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// The child of root is nobody, and has to find the program.
	for d := at; strings.HasPrefix(d, os.TempDir()) && d != os.TempDir(); d = filepath.Dir(d) {
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("VOICE_DIR", at)
}

func wavOf(seconds float64, channels int) []byte {
	return wavHead(make([]byte, int(seconds*rate)*2*channels), channels, rate, 16)
}

func wavHead(samples []byte, channels, hertz, bits int) []byte {
	b := bytes.NewBufferString("RIFF")
	put := func(values ...any) {
		for _, v := range values {
			_ = binary.Write(b, binary.LittleEndian, v)
		}
	}
	put(uint32(36 + len(samples)))
	b.WriteString("WAVEfmt ")
	put(uint32(16), uint16(1), uint16(channels), uint32(hertz), uint32(hertz*channels*bits/8), uint16(channels*bits/8), uint16(bits))
	b.WriteString("data")
	put(uint32(len(samples)))
	b.Write(samples)
	return b.Bytes()
}

func TestWritesDownWhatTheRecognizerHears(t *testing.T) {
	recognizer(t, `n=$(wc -c); [ "$2" = 2 ] && echo " nghe $n byte, nhường $(nice) "`)
	for _, c := range []struct {
		name string
		wav  []byte
		want string
	}{
		{"one channel", wavOf(1.5, 1), "nghe 48000 byte, nhường 10"},
		{"two channels", wavOf(1.5, 2), "nghe 48000 byte, nhường 10"},
		{"the longest", wavOf(MaxSeconds, 1), "nghe 3840000 byte, nhường 10"},
		{"a moment late", wavOf(MaxSeconds+1, 1), "nghe 3872000 byte, nhường 10"},
	} {
		if got, err := Write(t.Context(), WAV, c.wav); err != nil || got != c.want {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}

func TestSaysWhyThereAreNoWords(t *testing.T) {
	recognizer(t, `cat >/dev/null; printf 'nghe'`)
	odd := wavOf(1, 1)
	copy(odd[12:], "junk")
	for name, c := range map[string]struct {
		format    Format
		recording []byte
		want      error
	}{
		"too long":        {WAV, wavOf(MaxSeconds+3, 1), ErrLong},
		"a click":         {WAV, wavOf(0.1, 1), ErrSilent},
		"nothing":         {WAV, nil, ErrBroken},
		"another rate":    {WAV, wavHead(make([]byte, 48000), 1, 44100, 16), ErrBroken},
		"8 bits":          {WAV, wavHead(make([]byte, 48000), 1, rate, 8), ErrBroken},
		"no format":       {WAV, odd, ErrBroken},
		"not a recording": {WAV, []byte(strings.Repeat("x", 5000)), ErrBroken},
		"a huge part":     {WAV, append([]byte("RIFF\xff\xff\xff\xffWAVELIST\xff\xff\xff\xff"), make([]byte, 100)...), ErrBroken},
		"another format":  {"mp3", wavOf(1, 1), ErrBroken},
		"not opus":        {Opus, []byte("OggS no"), ErrBroken},
	} {
		if got, err := Write(t.Context(), c.format, c.recording); !errors.Is(err, c.want) || got != "" {
			t.Errorf("%s: %q, %v; want %v", name, got, err, c.want)
		}
	}
	recognizer(t, `cat >/dev/null; echo " "`)
	if _, err := Write(t.Context(), WAV, wavOf(1, 1)); !errors.Is(err, ErrSilent) {
		t.Errorf("silence: %v", err)
	}
	recognizer(t, `echo "no model" >&2; exit 3`)
	if _, err := Write(t.Context(), WAV, wavOf(1, 1)); !errors.Is(err, ErrFailed) {
		t.Errorf("a failure: %v", err)
	}
	t.Setenv("VOICE_DIR", "")
	if _, err := Write(t.Context(), WAV, wavOf(1, 1)); !errors.Is(err, ErrOff) || Ready() {
		t.Errorf("without a recognizer: %v, ready %t", err, Ready())
	}
	recognizer(t, "")
	if !Ready() {
		t.Error("not ready with all of it")
	}
	if err := os.Remove(filepath.Join(os.Getenv("VOICE_DIR"), "vi.tzf")); err != nil || Ready() {
		t.Errorf("ready without a model (%v)", err)
	}
}

func TestOnePersonLeavingFreesTheirPlace(t *testing.T) {
	recognizer(t, `sleep 30`)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	began := time.Now()
	if _, err := Write(ctx, WAV, wavOf(1, 1)); !errors.Is(err, context.DeadlineExceeded) || time.Since(began) > 5*time.Second {
		t.Errorf("left after %v: %v", time.Since(began), err)
	}
	if len(slots) != 0 {
		t.Errorf("%d places still taken", len(slots))
	}
	for range cap(slots) {
		slots <- struct{}{}
	}
	defer func() {
		for range cap(slots) {
			<-slots
		}
	}()
	if _, err := Write(ctx, WAV, wavOf(1, 1)); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waited for a place: %v", err)
	}
}

// With the real program and model (VOICE_TEST_DIR), as CI has them.
func TestHearsVietnamese(t *testing.T) {
	at := os.Getenv("VOICE_TEST_DIR")
	if at == "" {
		t.Skip("VOICE_TEST_DIR is not set: no recognizer to test with")
	}
	t.Setenv("VOICE_DIR", at)
	message, err := os.ReadFile("testdata/question.ogg")
	if err != nil {
		t.Fatal(err)
	}
	wav, err := exec.Command("opusdec", "--quiet", "--rate", "16000", "--force-wav", "testdata/question.ogg", "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	const want = "công ty mình có bao nhiêu phòng ban"
	for format, recording := range map[Format][]byte{Opus: message, WAV: wav} {
		if got, err := Write(t.Context(), format, recording); err != nil || strings.Trim(strings.ToLower(got), ".?") != want {
			t.Errorf("%s: %q, %v; want %q", format, got, err, want)
		}
	}
	if got, err := Write(t.Context(), WAV, wavOf(3, 1)); !errors.Is(err, ErrSilent) {
		t.Errorf("silence: %q, %v", got, err)
	}
}
