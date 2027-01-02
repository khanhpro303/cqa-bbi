// Package legalrag asks the company's store of Vietnamese law, a service on the
// same Docker network (github.com/khanhpro303/RAGLegalBBI, container
// legal-rag). It only finds passages: whichever agent asked writes the answer,
// with the AI provider and model the company chose for it.
package legalrag

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// timeout fits in a turn on personal Zalo, which has 45 seconds in all.
	timeout = 20 * time.Second
	// maxBody is well over the eight passages of 4,000 characters it sends.
	maxBody = 1 << 20
	// MaxQuery, MaxDocument and MaxNumber are the characters it takes.
	MaxQuery, MaxDocument, MaxNumber = 1000, 300, 30
)

var (
	// ErrArguments: the question is empty or something in it is too long.
	ErrArguments = errors.New("legalrag: invalid question")
	// ErrBusy: too many searches are running.
	ErrBusy = errors.New("legalrag: busy")
)

// slots keeps a burst of questions from filling the service, which has one CPU.
var slots = make(chan struct{}, 4)

// client goes straight to the service, past any proxy, and follows no redirect:
// the key goes to the configured address alone.
var client = &http.Client{
	Timeout:       timeout,
	Transport:     &http.Transport{MaxIdleConnsPerHost: cap(slots), IdleConnTimeout: time.Minute},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Query is one search. Document, a number such as 48/2024/QH15, keeps it to one
// text; Article and Clause narrow that.
type Query struct {
	Text     string `json:"cau_hoi"`
	Document string `json:"van_ban,omitempty"`
	Article  string `json:"dieu,omitempty"`
	Clause   string `json:"khoan,omitempty"`
}

// Passage is a piece of a legal text. Notice says what to mind about it, such as
// that the text is no longer in force.
type Passage struct {
	Number    string `json:"so_hieu,omitempty"`
	Title     string `json:"ten,omitempty"`
	Article   string `json:"dieu,omitempty"`
	Clause    string `json:"khoan,omitempty"`
	Status    string `json:"tinh_trang,omitempty"`
	InForce   string `json:"hieu_luc_tu,omitempty"`
	Notice    string `json:"luu_y,omitempty"`
	Text      string `json:"noi_dung"`
	Truncated bool   `json:"bi_cat,omitempty"`
}

// Answer is what a search found. Store says how fresh the store is; Stale that
// its weekly update is late.
type Answer struct {
	Passages []Passage `json:"doan"`
	Store    string    `json:"kho,omitempty"`
	Stale    bool      `json:"kho_cu,omitempty"`
}

func settings() (url, key string) {
	return strings.TrimRight(strings.TrimSpace(os.Getenv("LEGAL_RAG_URL")), "/"), strings.TrimSpace(os.Getenv("LEGAL_RAG_KEY"))
}

// Configured reports whether this server has the service. Without it no bot is
// told about the tool, and every turn is as it was.
func Configured() bool {
	url, key := settings()
	return url != "" && key != ""
}

// Search finds the passages closest to q. Its errors name no address and no
// question, so they can be logged.
func Search(ctx context.Context, q Query) (Answer, error) {
	var answer Answer
	q.Text, q.Document = strings.TrimSpace(q.Text), strings.TrimSpace(q.Document)
	q.Article, q.Clause = strings.TrimSpace(q.Article), strings.TrimSpace(q.Clause)
	if q.Text == "" || utf8.RuneCountInString(q.Text) > MaxQuery || utf8.RuneCountInString(q.Document) > MaxDocument ||
		utf8.RuneCountInString(q.Article) > MaxNumber || utf8.RuneCountInString(q.Clause) > MaxNumber {
		return answer, ErrArguments
	}
	base, key := settings()
	if base == "" || key == "" {
		return answer, errors.New("legalrag: not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return answer, ErrBusy
	}
	body, err := json.Marshal(q)
	if err != nil {
		return answer, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/tra-cuu", bytes.NewReader(body))
	if err != nil {
		return answer, errors.New("legalrag: LEGAL_RAG_URL is not an address")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return answer, errors.New("legalrag: no answer in time")
		}
		return answer, errors.New("legalrag: cannot be reached")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return answer, fmt.Errorf("legalrag: HTTP %d", res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil || len(raw) > maxBody {
		return answer, errors.New("legalrag: the answer could not be read")
	}
	if json.Unmarshal(raw, &answer) != nil {
		return Answer{}, errors.New("legalrag: the answer is not what it should be")
	}
	return answer, nil
}
