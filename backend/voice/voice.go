// Package voice writes down what a person says in Vietnamese: the words of a
// recording, for the box they would have typed them in.
//
// The model (TinyASR) runs on this server's CPU, in the program
// voice-recognizer of the app image. Each recording has a process of its own,
// in the sandbox: a recording may come from anyone (a voice message that was
// forwarded), nothing of it is kept, and no memory is held while nobody speaks.
package voice

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/sandbox"
)

const (
	// MaxSeconds is the longest recording.
	MaxSeconds = 120
	// MaxWAV bounds a recording of that length as the page sends it, with a
	// little to spare: a page stops a moment late.
	MaxWAV = (MaxSeconds + 2) * second
	// MaxOpus bounds a voice message, which is packed: Telegram's take about
	// 4 KB a second.
	MaxOpus = 4 << 20

	rate   = 16000 // samples a second, as the model hears
	second = 2 * rate

	// waitTimeout ends the wait for a slot, runTimeout the work after it. Both
	// fit in the minute nginx waits for an answer.
	waitTimeout = 10 * time.Second
	runTimeout  = 40 * time.Second
	// cpuSeconds is for the two threads of the recognizer.
	cpuSeconds = 90
	threads    = "2"
	maxText    = 64 << 10
	work       = "write-down-speech"
)

// Why there are no words.
var (
	ErrOff    = errors.New("voice: this server has no speech recognition")
	ErrBusy   = errors.New("voice: other recordings are being written down")
	ErrSilent = errors.New("voice: nobody is heard")
	ErrLong   = errors.New("voice: the recording is too long")
	ErrBroken = errors.New("voice: not a recording that can be read")
	ErrFailed = errors.New("voice: the recording could not be written down")
)

var refusals = map[string]error{"silent": ErrSilent, "long": ErrLong, "broken": ErrBroken}

// Format is how a recording is packed.
type Format string

const (
	// WAV is what the page sends: 16-bit PCM, one channel, 16 kHz.
	WAV Format = "wav"
	// Opus is a voice message of Telegram: Opus in an Ogg file.
	Opus Format = "opus"
)

// slots bounds the recordings at work at once.
var slots = make(chan struct{}, 2)

// dir holds the program and its models; the app image sets it.
func dir() string { return os.Getenv("VOICE_DIR") }

// Ready reports whether this server can write down speech.
func Ready() bool {
	if dir() == "" {
		return false
	}
	for _, name := range []string{"voice-recognizer", "vi.tzf", "silero_vad.onnx"} {
		if info, err := os.Stat(filepath.Join(dir(), name)); err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}

type request struct {
	Dir    string `json:"dir"`
	Format Format `json:"format"`
}

type answer struct {
	Text    string  `json:"text"`
	Seconds float64 `json:"seconds"`
	Refused string  `json:"refused,omitempty"`
}

func init() { sandbox.RegisterLong(work, cpuSeconds, serve) }

// Write writes down a recording. What it says is not logged.
func Write(ctx context.Context, format Format, recording []byte) (string, error) {
	if !Ready() {
		return "", ErrOff
	}
	wait := time.NewTimer(waitTimeout)
	defer wait.Stop()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-wait.C:
		return "", ErrBusy
	case <-ctx.Done():
		return "", ctx.Err()
	}
	var out answer
	started := time.Now()
	err := sandbox.Run(ctx, work, sandbox.Bounds{Timeout: runTimeout, Answer: maxText}, request{Dir: dir(), Format: format}, recording, &out)
	switch {
	case errors.Is(err, sandbox.ErrEnded):
		return "", ErrFailed
	case err != nil:
		return "", err
	case out.Refused != "":
		return "", refusals[out.Refused]
	}
	log.Printf("[voice] %.1f s of speech written down in %.1f s", out.Seconds, time.Since(started).Seconds())
	return out.Text, nil
}

// serve writes down the recording. It runs in the child.
func serve(head, recording []byte) (any, error) {
	var req request
	if err := json.Unmarshal(head, &req); err != nil {
		return nil, err
	}
	var samples []byte
	var err error
	switch req.Format {
	case WAV:
		samples, err = pcm(recording)
	case Opus:
		samples, err = opus(recording)
	default:
		err = ErrBroken
	}
	for code, refusal := range refusals {
		if errors.Is(err, refusal) {
			return answer{Refused: code}, nil
		}
	}
	if err != nil {
		return nil, err
	}
	// Behind what else the server does: a customer's answer goes first.
	cmd := exec.Command("nice", "-n", "10", filepath.Join(req.Dir, "voice-recognizer"), req.Dir, threads)
	cmd.Stdin = bytes.NewReader(samples)
	text, problem := sandbox.Buffer{Max: maxText / 2}, sandbox.Buffer{Max: 200}
	cmd.Stdout, cmd.Stderr = &text, &problem
	if err := cmd.Run(); err != nil {
		return nil, errors.New(err.Error() + ": " + problem.String())
	}
	words := strings.TrimSpace(strings.ToValidUTF8(text.String(), ""))
	if words == "" {
		return answer{Refused: "silent"}, nil
	}
	return answer{Text: words, Seconds: float64(len(samples)) / second}, nil
}

// opus unpacks a voice message with opusdec (opus-tools).
func opus(recording []byte) ([]byte, error) {
	cmd := exec.Command("opusdec", "--quiet", "--rate", "16000", "--force-wav", "-", "-")
	cmd.Stdin = bytes.NewReader(recording)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	const most = 2 * MaxWAV // two channels at most count
	wav, err := io.ReadAll(io.LimitReader(out, most+1))
	if len(wav) > most {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, ErrLong
	}
	if errors.Join(err, cmd.Wait()) != nil {
		return nil, ErrBroken
	}
	return pcm(wav)
}

// pcm is the sound in a WAV file, as one channel.
func pcm(wav []byte) ([]byte, error) {
	if len(wav) < 12 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return nil, ErrBroken
	}
	channels := 0
	for rest := wav[12:]; len(rest) >= 8; {
		name, size := string(rest[:4]), int(binary.LittleEndian.Uint32(rest[4:]))
		rest = rest[8:]
		if name == "data" {
			if channels == 0 {
				return nil, ErrBroken
			}
			// A size written before the end was known says nothing.
			return mono(rest[:min(size, len(rest))], channels)
		}
		if size > len(rest) {
			break
		}
		if name == "fmt " {
			if size < 16 || !speakable(rest) {
				return nil, ErrBroken
			}
			channels = int(binary.LittleEndian.Uint16(rest[2:]))
		}
		rest = rest[min(size+size%2, len(rest)):]
	}
	return nil, ErrBroken
}

// speakable: 16-bit PCM at 16 kHz, of one or two channels.
func speakable(format []byte) bool {
	kind, channels := binary.LittleEndian.Uint16(format), binary.LittleEndian.Uint16(format[2:])
	return (kind == 1 || kind == 0xFFFE) && (channels == 1 || channels == 2) &&
		binary.LittleEndian.Uint32(format[4:]) == rate && binary.LittleEndian.Uint16(format[14:]) == 16
}

func mono(samples []byte, channels int) ([]byte, error) {
	if channels == 2 {
		one := make([]byte, 0, len(samples)/2)
		for ; len(samples) >= 4; samples = samples[4:] {
			left, right := int16(binary.LittleEndian.Uint16(samples)), int16(binary.LittleEndian.Uint16(samples[2:]))
			one = binary.LittleEndian.AppendUint16(one, uint16(int16((int(left)+int(right))/2)))
		}
		samples = one
	}
	switch samples = samples[:len(samples)&^1]; {
	case len(samples) > MaxWAV:
		return nil, ErrLong
	case len(samples) < second/4: // too short for a word
		return nil, ErrSilent
	}
	return samples, nil
}
