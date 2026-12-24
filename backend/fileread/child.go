package fileread

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"runtime/debug"
	"syscall"
	"time"
)

const (
	// childArg makes this binary read a file from its input and exit.
	childArg = "read-file"
	// Limits of a child, and of each program it starts: data it may allocate,
	// and CPU seconds.
	childMemoryBytes = 400 << 20
	childCPUSeconds  = 15
	// nobody is who a child of root becomes, as in the server's container:
	// what takes over a parser finds no file or secret of the server's.
	nobody = 65534
	// childScanTime ends the count of a long file's rows: the page it was
	// asked for is there by then.
	childScanTime = 8 * time.Second
)

// served: this program calls ServeChild. Without it a Read would start the
// whole program again.
var served bool

// ServeChild answers one Read, and exits, when this process was started for
// it. The programs that call Read call it first thing in main (a test binary
// in TestMain).
func ServeChild() {
	served = true
	if len(os.Args) != 2 || os.Args[1] != childArg {
		return
	}
	if err := serve(os.Stdin, os.Stdout); err != nil {
		log.Fatal(err)
	}
	os.Exit(0)
}

func serve(in io.Reader, out io.Writer) error {
	// The collector works harder near the limit instead of running into it.
	debug.SetMemoryLimit(childMemoryBytes * 3 / 4)
	for resource, limit := range map[int]uint64{syscall.RLIMIT_DATA: childMemoryBytes, syscall.RLIMIT_CPU: childCPUSeconds} {
		if err := syscall.Setrlimit(resource, &syscall.Rlimit{Cur: limit, Max: limit}); err != nil {
			return err
		}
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
	var req request
	if err := json.Unmarshal(head, &req); err != nil {
		return err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	page, err := parse(req.Name, data, req.Query, time.Now().Add(childScanTime))
	var refused *Refusal
	switch {
	case errors.As(err, &refused):
		return json.NewEncoder(out).Encode(answer{Refused: refused})
	case err != nil:
		// A library's own words about the file.
		return json.NewEncoder(out).Encode(answer{Refused: ErrBroken})
	}
	return json.NewEncoder(out).Encode(answer{Page: &page})
}
