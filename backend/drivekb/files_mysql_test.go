package drivekb

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/db/models"
)

func (d *fakeDrive) upload(id, parent, name, mimeType, text string, shared ...drivePermission) {
	d.note(id, parent, name, text)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.files[id].MimeType, d.files[id].Permissions = mimeType, shared
	if strings.HasPrefix(mimeType, googleAppMime) {
		d.files[id].Size = ""
	}
}

func anyoneMay() drivePermission { return drivePermission{Type: "anyone"} }

// Who may take a file that carries no access tag is what Google Drive says.
func TestCanTake(t *testing.T) {
	open, lan, none := models.KnowledgeTagList{readerAnyone}, models.KnowledgeTagList{"lan@bbi.vn"}, models.KnowledgeTagList{}
	staff := Reader{Staff: true}
	linked := Reader{Staff: true, Google: &GoogleAccount{Email: "Lan@bbi.vn"}}
	manager := Reader{Staff: true, Manager: true}
	for name, c := range map[string]struct {
		readers *models.KnowledgeTagList
		reader  Reader
		want    bool
	}{
		"open, staff":                {&open, staff, true},
		"open, customer":             {&open, Reader{Staff: true, Customer: true}, false},
		"open, nobody":               {&open, Reader{}, false},
		"shared, not linked":         {&lan, staff, false},
		"shared, no Google is known": {&lan, Reader{Staff: true, GoogleUnlinked: true}, false},
		"shared with them":           {&lan, linked, true},
		"shared with no one":         {&none, linked, false},
		"unknown":                    {nil, linked, false},
		"unknown, manager":           {nil, manager, true},
		"manager who is a customer":  {&open, Reader{Staff: true, Manager: true, Customer: true}, false},
	} {
		if got := canTake(c.readers, c.reader); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestFindAndTakeFilesMySQL(t *testing.T) {
	h := newHarness(t)
	h.drive.folder("sales00000001", testRoot, "Kinh doanh")
	h.drive.folder("deep000000001", "sales00000001", "Catalogue")
	h.drive.upload("cata000000001", "deep000000001", "Catalogue LS2 2026.pdf", pdfMime, "%PDF ls2", anyoneMay())
	h.drive.upload("cost000000001", "sales00000001", "Giá vốn LS2.pdf", pdfMime, "%PDF von", drivePermission{Type: "user", EmailAddress: "lan@bbi.vn"})
	h.drive.upload("sheet00000001", testRoot, "Bảng giá LS2", googleAppMime+"spreadsheet", "sheet", anyoneMay())
	h.drive.upload("short00000001", testRoot, "LS2 shortcut", googleAppMime+"shortcut", "", anyoneMay())
	h.drive.note("note000000001", testRoot, "LS2.md", tagged("quyen/noi-bo", "LS2"))
	h.drive.upload("else000000001", "nowhere000001", "LS2 ngoài.pdf", pdfMime, "%PDF", anyoneMay())
	h.syncNow()

	as := func(r Reader) Asker { return func(*gorm.DB) (Reader, error) { return r, nil } }
	staff, manager := as(Reader{Staff: true}), as(Reader{Staff: true, Manager: true})
	all := func(File) bool { return true }

	files, more, closed, err := h.svc.FindFiles(t.Context(), h.tenant, staff, "ls2 catalogue", all, 10)
	if err != nil || len(files) != 2 || more != 0 || closed != 1 {
		t.Fatalf("find = %+v, %d more, %d closed, %v", files, more, closed, err)
	}
	if f := files[0]; f.ID != "cata000000001" || f.Path != "Kinh doanh/Catalogue/Catalogue LS2 2026.pdf" || !f.Open || f.Size != 8 {
		t.Errorf("the one named so comes first: %+v", f)
	}
	if f := files[1]; f.Name != "Bảng giá LS2.pdf" || f.Size != 0 {
		t.Errorf("a Google document goes out as PDF: %+v", f)
	}
	if files, more, closed, err := h.svc.FindFiles(t.Context(), h.tenant, manager, "ls2", all, 1); err != nil || len(files) != 1 || more != 2 || closed != 0 {
		t.Errorf("manager = %+v, %d more, %d closed, %v", files, more, closed, err)
	}
	if files, _, _, err := h.svc.FindFiles(t.Context(), h.tenant, manager, "ls2", func(f File) bool { return strings.HasPrefix(f.Name, "Giá") }, 10); err != nil || len(files) != 1 {
		t.Errorf("only what the caller keeps: %+v, %v", files, err)
	}

	take := func(asker Asker, id string, most int64) (File, string, error) {
		f, data, err := h.svc.TakeFile(t.Context(), h.tenant, asker, id, most)
		return f, string(data), err
	}
	if f, data, err := take(staff, "cata000000001", 100); err != nil || data != "%PDF ls2" || f.Name != "Catalogue LS2 2026.pdf" {
		t.Errorf("take = %+v %q %v", f, data, err)
	}
	if f, data, err := take(staff, "sheet00000001", 100); err != nil || data != "exported "+pdfMime || f.Name != "Bảng giá LS2.pdf" {
		t.Errorf("take a Google document = %+v %q %v", f, data, err)
	}
	if _, data, err := take(manager, "cost000000001", 100); err != nil || data != "%PDF von" {
		t.Errorf("manager takes = %q %v", data, err)
	}
	for id, want := range map[string]error{"cost000000001": ErrFileClosed, "note000000001": ErrNoFile, "short00000001": ErrNoFile, "else000000001": ErrNoFile, "sales00000001": ErrNoFile, "gone000000001": ErrNoFile, "../x": ErrNoFile} {
		if _, _, err := take(staff, id, 100); !errors.Is(err, want) {
			t.Errorf("take %s: %v, want %v", id, err, want)
		}
	}
	for _, id := range []string{"cata000000001", "sheet00000001"} {
		if _, _, err := take(staff, id, 4); !errors.Is(err, ErrFileTooLarge) {
			t.Errorf("%s over the limit: %v", id, err)
		}
	}
	if _, _, _, err := h.svc.FindFiles(t.Context(), "another tenant", staff, "ls2", all, 10); !errors.Is(err, ErrNotConnected) {
		t.Errorf("no folder: %v", err)
	}
	h.drive.mu.Lock()
	h.drive.fail = http.StatusForbidden
	h.drive.mu.Unlock()
	if _, _, _, err := h.svc.FindFiles(t.Context(), h.tenant, staff, "ls2", all, 10); err == nil {
		t.Error("a failing Google reads as nothing found")
	}
}

func TestFileQueryQuotes(t *testing.T) {
	if got := fileQuery([]string{"giá", `o'neal\`}); got != `((name contains 'giá' and name contains 'o\'neal\\') or fullText contains 'giá o\'neal\\')` {
		t.Error(got)
	}
}

func TestParseFileLink(t *testing.T) {
	const id = "1AbCdEfGhIjKlMnOp"
	for link, want := range map[string]string{
		"https://drive.google.com/file/d/" + id + "/view?usp=sharing":                                  "https://drive.google.com/file/d/" + id + "/view",
		" drive.google.com/file/d/" + id:                                                               "https://drive.google.com/file/d/" + id + "/view",
		"https://drive.google.com/open?id=" + id + "&usp=drive_fs":                                     "https://drive.google.com/file/d/" + id + "/view",
		"https://drive.google.com/uc?export=download&id=" + id:                                         "https://drive.google.com/file/d/" + id + "/view",
		"https://docs.google.com/spreadsheets/d/" + id + "/edit?gid=0#gid=0":                           "https://docs.google.com/spreadsheets/d/" + id + "/edit",
		"https://docs.google.com/document/u/0/d/" + id + "/edit":                                       "https://docs.google.com/document/d/" + id + "/edit",
		"https://drive.google.com/file/u/1/d/" + id + "/view":                                          "https://drive.google.com/file/d/" + id + "/view",
		"https://docs.google.com/spreadsheets/d/" + id + "/edit?usp=sharing&ouid=1&rtpof=true&sd=true": "https://drive.google.com/file/d/" + id + "/view",
		"https://drive.google.com/drive/folders/" + id + "?usp=sharing":                                "",
		"https://drive.google.com.evil.test/file/d/" + id:                                              "",
		"https://evil.test/file/d/" + id:                                                               "",
		"https://user@evil.test/drive.google.com/file/d/" + id:                                         "",
		"file:///drive.google.com/file/d/" + id:                                                        "",
		"https://drive.google.com/file/d/../../x":                                                      "",
		"http://169.254.169.254/file/d/" + id:                                                          "",
	} {
		got, ok := ParseFileLink(link)
		if ok != (want != "") || (ok && got.URL() != want) {
			t.Errorf("%s = %+v %v, want %q", link, got, ok, want)
		}
	}
}

// An open link is read as anyone could; whatever Google answers instead of the
// file is not taken for it.
func TestPublicFile(t *testing.T) {
	const id = "1AbCdEfGhIjKlMnOp"
	var asked []string
	answer := func(w http.ResponseWriter, _ *http.Request) {}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RequestURI())
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("an open link is read with credentials")
		}
		answer(w, r)
	}))
	defer server.Close()
	outside := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("followed a redirect out of Google") }))
	defer outside.Close()
	base, host := publicBase, publicHost
	defer func() { publicBase, publicHost = base, host }()
	publicBase = func(name string) string { return server.URL + "/" + name }
	publicHost = func(u *url.URL) bool { return "http://"+u.Host == server.URL }
	read := func(link string) (string, string, error) {
		parsed, ok := ParseFileLink(link)
		if !ok {
			t.Fatal(link)
		}
		name, data, err := PublicFile(t.Context(), parsed, 10)
		return name, string(data), err
	}
	file := func(disposition, data string) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "drive.google.com") {
				http.Redirect(w, r, "/content", http.StatusSeeOther)
				return
			}
			w.Header().Set("Content-Disposition", disposition)
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write([]byte(data))
		}
	}
	answer = file(`attachment; filename="B_ng gi_.pdf"; filename*=UTF-8''B%E1%BA%A3ng%20gi%C3%A1.pdf`, "%PDF")
	if name, data, err := read("https://drive.google.com/file/d/" + id + "/view?resourcekey=0-k"); err != nil || name != "Bảng giá.pdf" || data != "%PDF" {
		t.Errorf("read = %q %q %v", name, data, err)
	}
	if asked[0] != "/drive.google.com/uc?export=download&id="+id+"&resourcekey=0-k" {
		t.Errorf("asked %v", asked)
	}
	asked = nil
	for link, want := range map[string]string{"spreadsheets": "/export?format=pdf", "document": "/export?format=pdf", "presentation": "/export/pdf?"} {
		asked = nil
		if _, _, err := read("https://docs.google.com/" + link + "/d/" + id + "/edit"); err != nil || asked[0] != "/docs.google.com/"+link+"/d/"+id+want {
			t.Errorf("%s: %v %v", link, asked, err)
		}
	}
	answer = file(`attachment; filename="to.pdf"`, "quá mười byte")
	if _, _, err := read("https://drive.google.com/file/d/" + id); !errors.Is(err, ErrFileTooLarge) {
		t.Errorf("large: %v", err)
	}
	for name, page := range map[string]func(http.ResponseWriter, *http.Request){
		"sign in":  func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, outside.URL, http.StatusFound) },
		"a page":   func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>")) },
		"inline":   file("inline", "x"),
		"no such":  func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) },
		"not open": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) },
	} {
		answer = page
		if _, _, err := read("https://drive.google.com/file/d/" + id); !errors.Is(err, ErrLinkClosed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	answer = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }
	if _, _, err := read("https://drive.google.com/file/d/" + id); err == nil || errors.Is(err, ErrLinkClosed) {
		t.Errorf("a failing Google reads as a closed link: %v", err)
	}
}
