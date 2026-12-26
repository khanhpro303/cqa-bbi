// Package fileread reads files people hand to an AI assistant, or that
// assistants make: a page of a document's lines, or of a sheet's rows, at a
// time.
//
// Such a file may come from anyone: each read runs in the sandbox.
package fileread

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/sandbox"
)

// Bounds of a read.
const (
	// waitTimeout ends the wait for a slot, readTimeout the read after it.
	waitTimeout = 10 * time.Second
	readTimeout = 20 * time.Second
	// maxAnswerBytes bounds what a child answers with: a page is far smaller.
	maxAnswerBytes = 1 << 20
	// scanTime ends the count of a long file's rows: the page it was asked for
	// is there by then.
	scanTime = 8 * time.Second
	// work names a read in the sandbox.
	work = "read-file"
)

// slots bounds the reads at work at once, so that their memory is bounded too:
// a child's each, and as much again for the pdftotext of a PDF.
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
	ErrType     = &Refusal{"type", "loại file này chưa đọc được (đọc được: pdf, docx, xlsx, csv, txt, md, html, ảnh jpg, png, webp)"}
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
	// as by a program other than a spreadsheet. Their cells read as empty, or 0.
	Uncalculated bool `json:"formulas_without_results,omitempty"`
	// Head is the top of the sheet, when the page starts below it: the rows
	// that name its columns.
	Head [][]string `json:"head,omitempty"`
	Rows [][]string `json:"rows"`
}

type request struct {
	Name  string `json:"name"`
	Query Query  `json:"query"`
}

type answer struct {
	Page    *Page    `json:"page,omitempty"`
	Refused *Refusal `json:"refused,omitempty"`
}

func init() { sandbox.Register(work, serve) }

// serve reads the page a request asks for. It runs in the child.
func serve(head, data []byte) (any, error) {
	var req request
	if err := json.Unmarshal(head, &req); err != nil {
		return nil, err
	}
	page, err := parse(req.Name, data, req.Query, time.Now().Add(scanTime))
	var refused *Refusal
	switch {
	case errors.As(err, &refused):
		return answer{Refused: refused}, nil
	case err != nil:
		// A library's own words about the file.
		return answer{Refused: ErrBroken}, nil
	}
	return answer{Page: &page}, nil
}

// Read reads a page of the file name, whose extension says its type. A file
// that cannot be read answers with a *Refusal.
func Read(ctx context.Context, name string, data []byte, q Query) (Page, error) {
	var out answer
	err := inSlot(ctx, func() error {
		return sandbox.Run(ctx, work, sandbox.Bounds{Timeout: readTimeout, Answer: maxAnswerBytes}, request{Name: name, Query: q}, data, &out)
	})
	switch {
	case errors.Is(err, sandbox.ErrEnded):
		return Page{}, ErrHeavy
	case err != nil:
		return Page{}, err
	case out.Refused != nil:
		return Page{}, out.Refused
	case out.Page == nil:
		return Page{}, errors.New("fileread: the child gave no answer")
	}
	return *out.Page, nil
}

// inSlot does a read once there is a slot for it.
func inSlot(ctx context.Context, read func() error) error {
	wait := time.NewTimer(waitTimeout)
	defer wait.Stop()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
		return read()
	case <-wait.C:
		return ErrBusy
	case <-ctx.Done():
		return ErrBusy
	}
}
