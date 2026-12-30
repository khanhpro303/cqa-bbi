package drivekb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// A file someone opened to anyone with its link is read without any account:
// Google itself then says whether it is open, and nothing the company's
// service account may see can get out this way.

var (
	// ErrNotFileLink is a link to something else than one Google Drive file.
	ErrNotFileLink = errors.New("not a link to a Google Drive file")
	// ErrLinkClosed is a file that is not open to anyone with the link.
	ErrLinkClosed = errors.New("the Google Drive file is not open to anyone with the link")
)

// publicBase is replaced by tests.
var publicBase = func(host string) string { return "https://" + host }

var publicHTTP = &http.Client{
	Timeout: 60 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !publicHost(req.URL) {
			// Also the sign-in page: the file is not open.
			return http.ErrUseLastResponse
		}
		return nil
	},
}

// publicHost is where Google serves open files from.
var publicHost = func(u *url.URL) bool {
	host := u.Hostname()
	return u.Scheme == "https" && u.Port() == "" && (host == "drive.google.com" || host == "docs.google.com" ||
		host == "drive.usercontent.google.com" || strings.HasSuffix(host, ".googleusercontent.com"))
}

// FileLink is a link to one file on Google Drive.
type FileLink struct {
	ID string
	// doc is the kind of Google document the link opens; empty for a file.
	doc, resourceKey string
}

// URL opens the file in a browser.
func (l FileLink) URL() string {
	if l.doc != "" {
		return "https://docs.google.com/" + l.doc + "/d/" + l.ID + "/edit"
	}
	return FileURL(l.ID)
}

// linkAccount is which of the signed-in accounts a copied link was open in.
var linkAccount = regexp.MustCompile(`/u/[0-9]+/`)

// ParseFileLink reads a link people copy from Google Drive or its editors.
func ParseFileLink(link string) (FileLink, bool) {
	link = strings.TrimSpace(link)
	if !strings.Contains(link, "://") {
		link = "https://" + link
	}
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return FileLink{}, false
	}
	path := linkAccount.ReplaceAllString(u.Path, "/")
	q := u.Query()
	out := FileLink{resourceKey: q.Get("resourcekey")}
	switch strings.ToLower(u.Host) {
	case "drive.google.com":
		if out.ID = q.Get("id"); strings.Contains(path, "/file/d/") {
			out.ID = idOf("https://drive.google.com"+path, "/file/d/")
		}
		if strings.Contains(path, "/folders/") {
			out.ID = ""
		}
	case "docs.google.com":
		for _, kind := range []string{"document", "spreadsheets", "presentation", "drawings", "file"} {
			if _, after, ok := strings.Cut(path, "/"+kind+"/d/"); ok {
				out.ID, _, _ = strings.Cut(after, "/")
				// An Office file opened in an editor stays the file it is.
				if kind != "file" && q.Get("rtpof") != "true" {
					out.doc = kind
				}
			}
		}
	}
	return out, driveIDExpr.MatchString(out.ID)
}

// download is where Google serves the content: the file, or the document as PDF.
func (l FileLink) download() string {
	q := url.Values{}
	if l.resourceKey != "" {
		q.Set("resourcekey", l.resourceKey)
	}
	switch l.doc {
	case "":
		q.Set("export", "download")
		q.Set("id", l.ID)
		return publicBase("drive.google.com") + "/uc?" + q.Encode()
	case "presentation", "drawings":
		return publicBase("docs.google.com") + "/" + l.doc + "/d/" + l.ID + "/export/pdf?" + q.Encode()
	}
	q.Set("format", "pdf")
	return publicBase("docs.google.com") + "/" + l.doc + "/d/" + l.ID + "/export?" + q.Encode()
}

// PublicFile reads the file behind link as anyone could.
func PublicFile(ctx context.Context, link FileLink, maxBytes int64) (name string, data []byte, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link.download(), nil)
	if err != nil {
		return "", nil, err
	}
	resp, err := publicHTTP.Do(req)
	if err != nil {
		return "", nil, coded(ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return "", nil, coded(ErrUnavailable, fmt.Errorf("drive link status %d", resp.StatusCode))
	}
	// Whatever is not the file is a page for people: sign in, ask for access,
	// or a warning before a file far over any limit here.
	disposition, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
	if resp.StatusCode != http.StatusOK || err != nil || disposition != "attachment" || params["filename"] == "" {
		return "", nil, ErrLinkClosed
	}
	if resp.ContentLength > maxBytes {
		return params["filename"], nil, ErrFileTooLarge
	}
	data, err = io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return "", nil, coded(ErrUnavailable, err)
	}
	if int64(len(data)) > maxBytes {
		return params["filename"], nil, ErrFileTooLarge
	}
	return params["filename"], data, nil
}
