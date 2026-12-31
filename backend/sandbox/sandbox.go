// Package sandbox works on files people send in a child process of this same
// binary. The libraries that parse PDF, Office and other files hold no bounds:
// a few hundred bytes can take gigabytes, or end the process. A child has a
// limit on its memory and CPU time, no rights, none of the server's secrets,
// and is killed when it takes too long: a hostile file costs its own work,
// never the server.
//
// A package registers its work with Register, and calls it with Run. A program
// that uses such a package calls Serve first thing in main (a test binary in
// TestMain).
package sandbox

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"runtime/debug"
	"syscall"
	"time"
)

const (
	// Limits of a child, and of each program it starts: data it may allocate,
	// and CPU seconds, unless its work was registered with others.
	memoryBytes = 400 << 20
	cpuSeconds  = 15
	// nobody is who a child of root becomes, as in the server's container:
	// what takes over a parser finds no file or secret of the server's.
	nobody = 65534
)

// ErrEnded: the limits, or the timeout, ended the work, or its answer was too
// long.
var ErrEnded = errors.New("sandbox: the work went past its limits")

// Work answers for a file: head is what Run was given, as JSON.
type Work func(head, data []byte) (answer any, err error)

type registered struct {
	work Work
	cpu  uint64
}

var (
	works = map[string]registered{}
	// serving: this program calls Serve. Without it a Run would start the
	// whole program again.
	serving bool
)

// Register names work for Run; packages call it as they load.
func Register(name string, work Work) { RegisterLong(name, cpuSeconds, work) }

// RegisterLong is Register for work that takes more CPU time: cpu seconds for
// the child, and as many for each program it starts.
func RegisterLong(name string, cpu uint64, work Work) { works[name] = registered{work, cpu} }

// Serve does the work this process was started for, and exits; in any other
// process it does nothing.
func Serve() {
	serving = true
	if len(os.Args) != 2 || works[os.Args[1]].work == nil {
		return
	}
	if err := serve(works[os.Args[1]], os.Stdin, os.Stdout); err != nil {
		log.Fatal(err)
	}
	os.Exit(0)
}

func serve(asked registered, in io.Reader, out io.Writer) error {
	// The collector works harder near the limit instead of running into it.
	debug.SetMemoryLimit(memoryBytes * 3 / 4)
	if err := errors.Join(limitMemory(), syscall.Setrlimit(syscall.RLIMIT_CPU, &syscall.Rlimit{Cur: asked.cpu, Max: asked.cpu})); err != nil {
		return err
	}
	if os.Geteuid() == 0 {
		if err := errors.Join(syscall.Setgroups(nil), syscall.Setgid(nobody), syscall.Setuid(nobody)); err != nil {
			return err
		}
	}
	r := bufio.NewReader(in)
	head, err := r.ReadBytes('\n')
	if err != nil {
		return err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	answer, err := asked.work(head, data)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(answer)
}

// Bounds are the limits of a Run that its caller sets.
type Bounds struct {
	Timeout time.Duration
	// Answer is the longest answer, in bytes.
	Answer int
}

// Run has a child do the work name on data, and reads its answer into answer.
func Run(ctx context.Context, name string, b Bounds, head any, data []byte, answer any) error {
	if !serving {
		return errors.New("sandbox: this program does not call Serve first")
	}
	first, err := json.Marshal(head)
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	work, cancel := context.WithTimeout(ctx, b.Timeout)
	defer cancel()
	cmd := exec.CommandContext(work, self, name)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8"}
	cmd.Stdin = io.MultiReader(bytes.NewReader(append(first, '\n')), bytes.NewReader(data))
	stdout, stderr := Buffer{Max: b.Answer}, Buffer{Max: 1 << 10}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// A group of its own: a kill takes the programs the child started along.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil && work.Err() == nil && !errors.As(err, &exit):
		return err // the child did not start
	case err != nil || stdout.Len() == b.Answer:
		log.Printf("[sandbox] %s of %d bytes ended: %v: %.200s", name, len(data), err, stderr.String())
		return ErrEnded
	}
	return json.Unmarshal(stdout.Bytes(), answer)
}

// Buffer keeps the first Max bytes written to it and drops the rest.
type Buffer struct {
	bytes.Buffer
	Max int
}

func (b *Buffer) Write(p []byte) (int, error) {
	if room := b.Max - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
