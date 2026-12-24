// Package fileread reads files people hand to an AI assistant, or that
// assistants make: a page of a document's lines, or of a sheet's rows, at a
// time (Read), or its pages as they look, for a model that sees (See).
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
	// maxAnswerBytes bounds what a child answers with: a page is far smaller,
	// and MaxPictures of maxPictureBytes take two thirds of it.
	maxAnswerBytes = 1 << 20
	// scanTime ends the count of a long file's rows, and the drawing of more
	// pages: the page it was asked for is there by then.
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
	ErrType     = &Refusal{"type", "loại file này chưa đọc được (đọc được: pdf, docx, xlsx, csv, txt, md, html, jpg, png, webp)"}
	ErrNoText   = &Refusal{"no_text", "file không có chữ để đọc: có thể là file trống, hoặc file Word chỉ có ảnh (hãy lưu thành PDF rồi gửi lại)"}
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
	// See is the first page to see, of Most; 0 to read.
	See  int `json:"see,omitempty"`
	Most int `json:"most,omitempty"`
}

type answer struct {
	Page    *Page    `json:"page,omitempty"`
	Sight   *Sight   `json:"sight,omitempty"`
	Refused *Refusal `json:"refused,omitempty"`
}

func init() { sandbox.Register(work, serve) }

// serve reads, or sees, the page a request asks for. It runs in the child.
func serve(head, data []byte) (any, error) {
	var req request
	if err := json.Unmarshal(head, &req); err != nil {
		return nil, err
	}
	var out answer
	var err error
	deadline := time.Now().Add(scanTime)
	if req.See > 0 {
		var s Sight
		s, err = see(req.Name, data, req.See, req.Most, deadline)
		out.Sight = &s
	} else {
		var p Page
		p, err = parse(req.Name, data, req.Query, deadline)
		out.Page = &p
	}
	var refused *Refusal
	switch {
	case errors.As(err, &refused):
		return answer{Refused: refused}, nil
	case err != nil:
		// A library's own words about the file.
		return answer{Refused: ErrBroken}, nil
	}
	return out, nil
}

// Read reads a page of the file name, whose extension says its type. A file
// that cannot be read answers with a *Refusal.
func Read(ctx context.Context, name string, data []byte, q Query) (Page, error) {
	out, err := inChild(ctx, request{Name: name, Query: q}, data)
	if err != nil {
		return Page{}, err
	}
	if out.Page == nil {
		return Page{}, errors.New("fileread: the child gave no answer")
	}
	return *out.Page, nil
}

// inChild has a child answer a request, once there is a slot for it.
func inChild(ctx context.Context, req request, data []byte) (answer, error) {
	wait := time.NewTimer(waitTimeout)
	defer wait.Stop()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-wait.C:
		return answer{}, ErrBusy
	case <-ctx.Done():
		return answer{}, ErrBusy
	}
	var out answer
	err := sandbox.Run(ctx, work, sandbox.Bounds{Timeout: readTimeout, Answer: maxAnswerBytes}, req, data, &out)
	switch {
	case errors.Is(err, sandbox.ErrEnded):
		return answer{}, ErrHeavy
	case err != nil:
		return answer{}, err
	case out.Refused != nil:
		return answer{}, out.Refused
	}
	return out, nil
}
