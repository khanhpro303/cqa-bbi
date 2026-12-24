// Package fileread reads files people hand to an AI assistant, or that
// assistants make: a page of a document's lines, or of a sheet's rows, at a
// time.
//
// Such a file may come from anyone, and the libraries that parse PDF and
// Office files hold no bounds: a few hundred bytes can take gigabytes, or end
// the process. So each read runs in a child process of this same binary
// (ServeChild), with a limit on its memory and CPU time, and is killed when it
// takes too long. A hostile file costs its own read, never the server.
package fileread

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Bounds of a read.
const (
	// waitTimeout ends the wait for a slot, readTimeout the read after it.
	waitTimeout = 10 * time.Second
	readTimeout = 20 * time.Second
	// maxAnswerBytes bounds what a child answers with: a page is far smaller.
	maxAnswerBytes = 1 << 20
)

// slots bounds the reads at work at once, so that their memory is bounded too:
// childMemoryBytes each, and as much again for the pdftotext of a PDF.
var slots = make(chan struct{}, 2)

// Extensions are the file types Read reads.
var Extensions = []string{".pdf", ".docx", ".xlsx", ".csv", ".txt", ".md", ".html"}

// Extension is a file name's, in lower case.
func Extension(name string) string { return strings.ToLower(filepath.Ext(name)) }

// Refusal says why a file cannot be read, for the assistant or the person who
// sent it. Code names the reason for the page's own words.
type Refusal struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (r *Refusal) Error() string { return r.Message }

// Is matches by code: a child's refusal comes back as another value.
func (r *Refusal) Is(target error) bool {
	other, ok := target.(*Refusal)
	return ok && other.Code == r.Code
}

// Reasons a file is not read.
var (
	ErrType     = &Refusal{"type", "loại file này chưa đọc được (đọc được: pdf, docx, xlsx, csv, txt, md, html)"}
	ErrNoText   = &Refusal{"no_text", "file không có chữ để đọc: có thể là bản scan, ảnh chụp hoặc file trống"}
	ErrEncoding = &Refusal{"encoding", "file chữ không phải UTF-8: hãy lưu lại dạng UTF-8, hoặc gửi file xlsx"}
	ErrLocked   = &Refusal{"locked", "file có mật khẩu: hãy bỏ mật khẩu rồi gửi lại"}
	ErrBroken   = &Refusal{"broken", "file hỏng hoặc không đúng định dạng của đuôi file"}
	ErrHeavy    = &Refusal{"heavy", "file quá nặng để đọc: hãy tách nhỏ, hoặc lưu lại dạng csv"}
	ErrBusy     = &Refusal{"busy", "máy chủ đang đọc file khác: thử lại sau"}
	ErrNoPDF    = &Refusal{"no_pdf", "máy chủ chưa cài công cụ đọc PDF"}
)

// Query is the part of a file to read.
type Query struct {
	// Sheet of a workbook; the first one when empty.
	Sheet string `json:"sheet,omitempty"`
	// Find keeps the rows or lines that hold this text, in any case.
	Find string `json:"find,omitempty"`
	// From is the first row or line to read (they count from 1).
	From int `json:"from,omitempty"`
}

// Page is what a read answers with. A row is its number in the file, then
// its cells; a line of text is its number, then the line.
type Page struct {
	Sheets []string `json:"sheets,omitempty"`
	Sheet  string   `json:"sheet,omitempty"`
	// Next is where the next page starts; 0 when this is the last.
	Next int `json:"next_from,omitempty"`
	// Total counts the rows (or lines) that hold something, and Matched those
	// among them that Find keeps.
	Total   int  `json:"total"`
	Matched *int `json:"matched,omitempty"`
	// Partial: the file is so long that the read stopped before its end, and
	// Total and Matched count up to there.
	Partial bool `json:"partial,omitempty"`
	// Uncalculated: the workbook holds formulas saved without their results,
	// as by a program other than a spreadsheet. Their cells read as empty.
	Uncalculated bool `json:"formulas_without_results,omitempty"`
	// Head is the top of the sheet, when the page starts below it: the rows
	// that name its columns.
	Head [][]string `json:"head,omitempty"`
	Rows [][]string `json:"rows"`
}

// request is what the child reads first, on a line of its own; the file's
// bytes follow.
type request struct {
	Name  string `json:"name"`
	Query Query  `json:"query"`
}

type answer struct {
	Page    *Page    `json:"page,omitempty"`
	Refused *Refusal `json:"refused,omitempty"`
}

// Read reads a page of the file name, whose extension says its type. A file
// that cannot be read answers with a *Refusal.
func Read(ctx context.Context, name string, data []byte, q Query) (Page, error) {
	if !served {
		return Page{}, errors.New("fileread: this program does not call ServeChild first")
	}
	wait := time.NewTimer(waitTimeout)
	defer wait.Stop()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-wait.C:
		return Page{}, ErrBusy
	case <-ctx.Done():
		return Page{}, ErrBusy
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	head, err := json.Marshal(request{Name: name, Query: q})
	if err != nil {
		return Page{}, err
	}
	self, err := os.Executable()
	if err != nil {
		return Page{}, err
	}
	cmd := exec.CommandContext(ctx, self, childArg)
	// The file's parser gets none of the server's secrets.
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8"}
	cmd.Stdin = io.MultiReader(bytes.NewReader(append(head, '\n')), bytes.NewReader(data))
	var stderr bounded
	cmd.Stderr = &stderr
	// A group of its own: a kill takes the programs the child started along.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	stdout := bounded{max: maxAnswerBytes}
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if ctx.Err() == nil && !errors.As(err, &exit) {
			return Page{}, err // the child did not start
		}
		// The limits, or the timeout, ended it.
		log.Printf("[fileread] a %s of %d bytes was not read: %v: %.200s", Extension(name), len(data), err, stderr.String())
		return Page{}, ErrHeavy
	}
	var out answer
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		return Page{}, err
	}
	switch {
	case out.Refused != nil:
		return Page{}, out.Refused
	case out.Page == nil:
		return Page{}, errors.New("fileread: the child gave no answer")
	}
	return *out.Page, nil
}

// bounded keeps the first max bytes written to it (1 KB when 0) and drops the
// rest.
type bounded struct {
	bytes.Buffer
	max int
}

func (b *bounded) Write(p []byte) (int, error) {
	limit := b.max
	if limit == 0 {
		limit = 1 << 10
	}
	if room := limit - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
