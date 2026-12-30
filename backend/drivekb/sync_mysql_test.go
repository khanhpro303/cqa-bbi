package drivekb

import (
	"cmp"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const testRoot = "rootfolder0001"

// fakeDrive answers the few Drive endpoints the sync uses.
type fakeDrive struct {
	mu       sync.Mutex
	files    map[string]*driveFile
	text     map[string]string
	changes  []driveChange
	calls    map[string]int
	fail     int
	badToken bool
	server   *httptest.Server
	// failWrite answers a change with this status and failReason, once it is
	// made when lateWrite is set, but lets the first goodWrites through.
	// readOnly is a folder the service account only reads.
	failWrite, writes, goodWrites int
	failReason                    string
	lateWrite, readOnly           bool
	// noSignIn answers whoever signs in as a person with this OAuth error,
	// noKey the service account. The next refused calls find their access token
	// not accepted, and hidden is how often a new file is not there yet.
	noSignIn, noKey string
	refused, hidden int
	// downAt is a path that is out of order. The text of files whose path starts
	// with bareAt is refused without a reason.
	downAt, bareAt string
	// onRead runs when the text of a file is asked for, onAsk before any other
	// read, with its path, and before a sign-in, with "/token" and its scope.
	onRead, onAsk func(id string)
	// held are the checksums each file has had, revoked the tokens taken back.
	held    map[string][]string
	revoked []string
}

func newFakeDrive(t *testing.T) *fakeDrive {
	d := &fakeDrive{files: map[string]*driveFile{}, text: map[string]string{}, calls: map[string]int{}, held: map[string][]string{}}
	d.files[testRoot] = &driveFile{ID: testRoot, Name: "Vault", MimeType: folderMime}
	d.server = httptest.NewServer(d)
	t.Cleanup(d.server.Close)
	return d
}

var parentTerm = regexp.MustCompile(`'([^']+)' in parents`)

func (d *fakeDrive) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	if r.URL.Path == "/revoke" {
		d.revoked = append(d.revoked, r.PostFormValue("token"))
		return
	}
	if r.URL.Path == "/token" {
		// The access token names what it is good for.
		scope, problem := "person", d.noSignIn
		if r.PostFormValue("grant_type") != "refresh_token" {
			claims := jwt.MapClaims{}
			_, _, _ = jwt.NewParser().ParseUnverified(r.PostFormValue("assertion"), claims)
			scope, problem = fmt.Sprint(claims["scope"]), d.noKey
		}
		if d.onAsk != nil {
			d.onAsk("/token " + scope)
		}
		if problem != "" {
			w.WriteHeader(http.StatusBadRequest)
			reply(map[string]string{"error": problem})
			return
		}
		reply(map[string]any{"access_token": scope, "expires_in": 3600})
		return
	}
	if d.refused > 0 {
		d.refused--
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if d.fail != 0 {
		w.WriteHeader(d.fail)
		return
	}
	if d.downAt == r.URL.Path {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if d.bareAt != "" && strings.HasPrefix(r.URL.Path, d.bareAt) && r.URL.Query().Get("alt") == "media" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	q := r.URL.Query()
	if d.onAsk != nil && r.Method == http.MethodGet && q.Get("alt") != "media" {
		d.onAsk(r.URL.Path)
	}
	// Like Google, answer with the sharing only when it was asked for.
	public := func(f driveFile) driveFile {
		if !strings.Contains(q.Get("fields"), "permissions(") {
			f.Permissions = nil
		}
		f.Capabilities.CanEdit = !d.readOnly && r.Header.Get("Authorization") != "Bearer "+driveScope
		return f
	}
	if r.Method != http.MethodGet {
		d.change(w, r, reply)
		return
	}
	switch {
	case r.URL.Path == "/files/generateIds":
		reply(map[string]any{"ids": []string{fmt.Sprintf("generated%05d", len(d.files))}})
	case r.URL.Path == "/changes/startPageToken":
		reply(map[string]string{"startPageToken": strconv.Itoa(len(d.changes))})
	case r.URL.Path == "/changes":
		d.calls["changes"]++
		from, err := strconv.Atoi(q.Get("pageToken"))
		if err != nil || d.badToken {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		reply(map[string]any{"newStartPageToken": strconv.Itoa(len(d.changes)), "changes": d.changes[from:]})
	case r.URL.Path == "/files":
		d.calls["list"]++
		out := []driveFile{}
		for _, m := range parentTerm.FindAllStringSubmatch(q.Get("q"), -1) {
			for _, f := range d.files {
				if slices.Contains(f.Parents, m[1]) && !f.Trashed {
					out = append(out, public(*f))
				}
			}
		}
		reply(map[string]any{"files": out})
	case strings.HasSuffix(r.URL.Path, "/revisions"):
		out := []map[string]string{}
		for _, sum := range d.held[strings.Split(r.URL.Path, "/")[2]] {
			out = append(out, map[string]string{"md5Checksum": sum})
		}
		reply(map[string]any{"revisions": out})
	default:
		id := strings.TrimPrefix(r.URL.Path, "/files/")
		id, export := strings.CutSuffix(id, "/export")
		f := d.files[id]
		if f != nil && strings.HasPrefix(id, "generated") && d.hidden > 0 {
			d.hidden, f = d.hidden-1, nil
		}
		if f == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if export {
			_, _ = w.Write([]byte("exported " + q.Get("mimeType")))
			return
		}
		if q.Get("alt") != "media" {
			reply(public(*f))
			return
		}
		body := d.text[id]
		if r.Header.Get("Range") != "" {
			d.calls["head"]++
			if len(body) > frontMatterHead {
				body = body[:frontMatterHead]
			}
		} else {
			d.calls["download"]++
		}
		if d.onRead != nil {
			d.onRead(id)
		}
		_, _ = w.Write([]byte(body))
	}
}

func (d *fakeDrive) touch(id string) {
	c := driveChange{FileID: id, Removed: d.files[id] == nil}
	if f := d.files[id]; f != nil {
		copied := *f
		c.File = &copied
	}
	d.changes = append(d.changes, c)
}

func (d *fakeDrive) folder(id, parent, name string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.files[id] = &driveFile{ID: id, Name: name, MimeType: folderMime, Parents: []string{parent}}
	d.touch(id)
}

func (d *fakeDrive) note(id, parent, name, text string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.put(id, parent, name, text)
}

// put is note for the hooks, which run while a call is answered.
func (d *fakeDrive) put(id, parent, name, text string) {
	sum := md5.Sum([]byte(text))
	d.files[id] = &driveFile{
		ID: id, Name: name, MimeType: "text/markdown", Parents: []string{parent}, Size: strconv.Itoa(len(text)),
		MD5: hex.EncodeToString(sum[:]), ModifiedTime: time.Now().UTC().Truncate(time.Millisecond),
	}
	d.text[id], d.held[id] = text, append(d.held[id], d.files[id].MD5)
	d.touch(id)
}

func (d *fakeDrive) remove(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.files, id)
	d.touch(id)
}

func (d *fakeDrive) take(name string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := d.calls[name]
	d.calls[name] = 0
	return n
}

type memIndex struct {
	mu   sync.Mutex
	docs map[string]chatmemory.VectorDoc
	fail bool
	// asked are the tags of the queries. sloppy ignores their filter, and
	// onQuery runs while the store is thinking.
	asked   []string
	sloppy  bool
	onQuery func()
}

func (m *memIndex) Name() string { return "mem" }
func (m *memIndex) Upsert(_ context.Context, docs []chatmemory.VectorDoc) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		return errors.New("store down")
	}
	for _, d := range docs {
		m.docs[d.ID] = d
	}
	return nil
}
func (m *memIndex) Query(_ context.Context, vector []float32, filter map[string]string, topK int) ([]chatmemory.VectorHit, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked = append(m.asked, filter["acl"])
	if m.onQuery != nil {
		m.onQuery()
	}
	if m.fail {
		return nil, errors.New("store down")
	}
	var hits []chatmemory.VectorHit
	for _, d := range m.docs {
		if m.sloppy || (d.Metadata["tenant_id"] == filter["tenant_id"] && d.Metadata["acl"] == filter["acl"]) {
			hits = append(hits, chatmemory.VectorHit{ID: d.ID, Score: cosine(vector, d.Vector), Text: d.Text})
		}
	}
	slices.SortFunc(hits, func(a, b chatmemory.VectorHit) int { return cmp.Compare(b.Score, a.Score) })
	return hits[:min(len(hits), topK)], nil
}

func cosine(a, b []float32) float64 {
	var dot, aa, bb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		aa += float64(a[i]) * float64(a[i])
		bb += float64(b[i]) * float64(b[i])
	}
	return dot / math.Sqrt(aa*bb)
}

func (m *memIndex) Delete(_ context.Context, ids []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		return errors.New("store down")
	}
	for _, id := range ids {
		delete(m.docs, id)
	}
	return nil
}
func (m *memIndex) acls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, d := range m.docs {
		out = append(out, d.Metadata["acl"])
	}
	slices.Sort(out)
	return slices.Compact(out)
}

type harness struct {
	*testing.T
	svc    *Service
	drive  *fakeDrive
	index  *memIndex
	tenant string
	clock  time.Time
	embeds int
}

const testKey = "0123456789abcdef0123456789abcdef"

func keyFile(t *testing.T) []byte {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	block := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	raw, _ := json.Marshal(Credentials{Type: "service_account", ClientEmail: "bot@test.iam", PrivateKeyID: "k", PrivateKey: string(block)})
	return raw
}

// newHarness connects a tenant at noon, outside the load window.
func newHarness(t *testing.T) *harness {
	t.Helper()
	dsn := os.Getenv("CQA_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("CQA_TEST_MYSQL_DSN not set")
	}
	if db.DB == nil {
		if err := db.Connect(dsn, true); err != nil {
			t.Fatal(err)
		}
		if err := db.AutoMigrate(); err != nil {
			t.Fatal(err)
		}
	}
	h := &harness{
		T: t, drive: newFakeDrive(t), index: &memIndex{docs: map[string]chatmemory.VectorDoc{}}, tenant: pkg.NewUUID(),
		clock: time.Date(2030, 1, 10, 12, 0, 0, 0, time.UTC),
	}
	h.svc = newService(h.index, func(_ context.Context, _ string, text string) ([]float32, error) {
		h.embeds++
		return []float32{float32(len(text)), 1}, nil
	}, "mem", "model", testKey)
	h.svc.now = func() time.Time { return h.clock }
	h.svc.location = func(string) *time.Location { return time.UTC }
	h.svc.newClient = func(raw []byte) (*driveClient, error) {
		c, err := newDriveClient(raw)
		if err == nil {
			c.baseURL, c.tokenURL, c.retryDelay = h.drive.server.URL, h.drive.server.URL+"/token", time.Millisecond
			c.uploadURL = h.drive.server.URL + "/upload"
		}
		return c, err
	}
	if err := h.svc.Connect(context.Background(), h.tenant, keyFile(t), testRoot, DefaultSettings); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *harness) right(tag, audience string, departments ...string) {
	h.Helper()
	if err := db.DB.Create(&models.KnowledgeAccessTag{TenantID: h.tenant, Tag: tag, Audience: audience, Departments: departments}).Error; err != nil {
		h.Fatal(err)
	}
}

func (h *harness) source() models.DriveKnowledgeSource {
	h.Helper()
	src, err := GetSource(context.Background(), h.tenant)
	if err != nil || src == nil {
		h.Fatalf("source: %v %v", src, err)
	}
	return *src
}

// tick runs the tenant if the scheduler would.
func (h *harness) tick() {
	h.Helper()
	if h.svc.due(context.Background(), h.source()) {
		h.svc.runTenant(context.Background(), h.tenant)
	}
}

func (h *harness) hourLater() { h.Helper(); h.clock = h.clock.Add(61 * time.Minute); h.tick() }

func (h *harness) syncNow() {
	h.Helper()
	h.clock = h.clock.Add(time.Minute)
	if err := h.svc.RequestSync(context.Background(), h.tenant); err != nil {
		h.Fatal(err)
	}
	h.tick()
	if src := h.source(); src.Error != "" || src.SyncRequestedAt != nil || src.LeaseUntil != nil {
		h.Fatalf("after sync: error=%q requested=%v lease=%v", src.Error, src.SyncRequestedAt, src.LeaseUntil)
	}
}

func (h *harness) file(id string) models.DriveKnowledgeFile {
	h.Helper()
	var f models.DriveKnowledgeFile
	if err := db.DB.Take(&f, "tenant_id = ? AND file_id = ?", h.tenant, id).Error; err != nil {
		h.Fatalf("file %s: %v", id, err)
	}
	return f
}

func (h *harness) text(id string) string {
	h.Helper()
	f := h.file(id)
	var parts []string
	if err := db.DB.Model(&models.DriveKnowledgeChunk{}).Where("tenant_id = ? AND file_id = ? AND version = ?", h.tenant, id, f.Version).
		Order("position").Pluck("content", &parts).Error; err != nil {
		h.Fatal(err)
	}
	return strings.Join(parts, "\n")
}

func (h *harness) wantReadable(id, tag string, want bool) {
	h.Helper()
	if got := IsLive(h.file(id), []string{tag}); got != want {
		h.Fatalf("%s readable with %s = %v, want %v", id, tag, got, want)
	}
}

func tagged(tags, body string) string { return "---\ntags: [" + tags + "]\n---\n" + body }

func TestSyncLoadsOnlyWhatChangedMySQL(t *testing.T) {
	h := newHarness(t)
	h.right("noi-bo", models.AccessInternal)
	h.right("mua-hang", models.AccessDepartment, "mua hàng")
	h.drive.folder("folderareas001", testRoot, "Areas")
	h.drive.folder("folderhidden01", testRoot, ".obsidian")
	h.drive.note("notegia0000001", "folderareas001", "Giá nhập.md", tagged("quyen/mua-hang", "# LS2\nGiá nhập 1 triệu"))
	h.drive.note("noteluat000001", testRoot, "Nghỉ phép.md", tagged("quyen/noi-bo", "Báo trước 7 ngày"))
	h.drive.note("notethuong0001", testRoot, "Nháp.md", tagged("bbi-hr", "Chưa chia quyền"))
	h.drive.note("notelatag00001", testRoot, "Lạ.md", tagged("quyen/chua-khai", "Tag chưa khai"))
	h.drive.note("notehidden0001", "folderhidden01", "cache.md", tagged("quyen/noi-bo", "x"))
	h.drive.note("noteoutside001", "someotherplace", "Ngoài.md", tagged("quyen/noi-bo", "x"))
	h.drive.files["filepdf0000001"] = &driveFile{ID: "filepdf0000001", Name: "a.pdf", MimeType: "application/pdf", MD5: "x", Parents: []string{testRoot}}

	// Noon: the ledger and the tags are read, nothing is downloaded.
	h.tick()
	src := h.source()
	if src.Error != "" || src.CheckedAt == nil || h.drive.take("download") != 0 {
		t.Fatalf("first check: %+v", src)
	}
	if n := h.drive.take("head"); n != 4 {
		t.Fatalf("read %d tags, want 4", n)
	}
	var ledger int64
	db.DB.Model(&models.DriveKnowledgeFile{}).Where("tenant_id = ?", h.tenant).Count(&ledger)
	if ledger != 5 {
		t.Fatalf("ledger = %d rows, want 1 folder and 4 notes", ledger)
	}
	if got := h.file("notegia0000001").Path; got != "Areas/Giá nhập.md" {
		t.Fatalf("path = %q", got)
	}
	known := []string{"mua-hang", "noi-bo"}
	for id, want := range map[string]string{
		"notegia0000001": StateWaiting, "notethuong0001": StateNoTag, "notelatag00001": StateUnknownTag,
	} {
		if got := FileState(h.file(id), known, 1024); got != want {
			t.Fatalf("%s state = %s, want %s", id, got, want)
		}
	}

	// Night: only the two notes someone may read are loaded.
	h.clock = time.Date(2030, 1, 10, 22, 30, 0, 0, time.UTC)
	h.tick()
	if n := h.drive.take("download"); n != 2 || h.embeds != 2 {
		t.Fatalf("downloads=%d embeds=%d, want 2 and 2", n, h.embeds)
	}
	h.wantReadable("notegia0000001", "mua-hang", true)
	h.wantReadable("notegia0000001", "noi-bo", false)
	if got := h.index.acls(); !slices.Equal(got, known) {
		t.Fatalf("acls = %v", got)
	}

	// Nothing changed: one call, no listing, no reading.
	h.drive.take("list")
	h.drive.take("changes")
	h.drive.take("head")
	h.hourLater()
	if h.drive.take("changes") != 1 || h.drive.take("list") != 0 || h.drive.take("head") != 0 || h.drive.take("download") != 0 {
		t.Fatal("an unchanged folder must cost one call")
	}

	// One note edited: only that one is read again, and only its new
	// passage is embedded.
	h.drive.note("noteluat000001", testRoot, "Nghỉ phép.md", tagged("quyen/noi-bo", "Báo trước 10 ngày"))
	h.hourLater()
	if h.drive.take("list") != 0 || h.drive.take("head") != 1 || h.drive.take("download") != 1 || h.embeds != 3 {
		t.Fatalf("edit cost too much: embeds=%d", h.embeds)
	}
	if got := h.text("noteluat000001"); got != "Báo trước 10 ngày" {
		t.Fatalf("text = %q", got)
	}
	var chunks int64
	db.DB.Model(&models.DriveKnowledgeChunk{}).Where("tenant_id = ?", h.tenant).Count(&chunks)
	if chunks != 2 || len(h.index.docs) != 2 {
		t.Fatalf("old version left behind: chunks=%d vectors=%d", chunks, len(h.index.docs))
	}
}

func TestSyncTagChangesMySQL(t *testing.T) {
	h := newHarness(t)
	h.right("mua-hang", models.AccessDepartment, "mua hàng")
	h.right("kho-van", models.AccessDepartment, "kho vận")
	id := "notegia0000001"
	h.drive.note(id, testRoot, "Giá.md", tagged("quyen/mua-hang", "Giá cũ"))
	h.syncNow()
	h.wantReadable(id, "mua-hang", true)

	// Widened by day: the new readers wait for the text that was meant for
	// them, the old readers keep the previous one.
	h.drive.note(id, testRoot, "Giá.md", tagged("quyen/mua-hang, quyen/kho-van", "Giá cho cả hai"))
	h.hourLater()
	h.wantReadable(id, "mua-hang", true)
	h.wantReadable(id, "kho-van", false)
	if h.text(id) != "Giá cũ" {
		t.Fatal("content must wait for the night")
	}
	h.syncNow()
	h.wantReadable(id, "kho-van", true)
	if embeds := h.embeds; embeds != 2 {
		t.Fatalf("embeds = %d", embeds)
	}

	// Same text, narrower tags: closed at the hourly check, without loading.
	h.drive.note(id, testRoot, "Giá.md", tagged("quyen/kho-van", "Giá cho cả hai"))
	h.hourLater()
	h.wantReadable(id, "mua-hang", false)
	h.wantReadable(id, "kho-van", true)
	h.syncNow()
	if h.embeds != 2 {
		t.Fatal("an unchanged passage was embedded again")
	}
	if got := h.index.acls(); !slices.Equal(got, []string{"kho-van"}) {
		t.Fatalf("acls = %v", got)
	}

	// Unreadable tags close the note completely.
	h.drive.note(id, testRoot, "Giá.md", tagged("quyen/kho-van, quyen/a/b", "Giá cho cả hai"))
	h.hourLater()
	h.wantReadable(id, "kho-van", false)
	if got := FileState(h.file(id), []string{"kho-van"}, 1024); got != StateBadTag {
		t.Fatalf("state = %s", got)
	}

	// Undoing that edit gives back the very version that is loaded already:
	// it opens again with the next load.
	h.drive.note(id, testRoot, "Giá.md", tagged("quyen/kho-van", "Giá cho cả hai"))
	h.hourLater()
	h.wantReadable(id, "kho-van", true)
}

func TestDepartmentsFollowMemoryNoteMySQL(t *testing.T) {
	h := newHarness(t)
	id := "notememory0001"
	memory := func(front string) string { return "---\ntitle: MEMORY\n" + front + "\n---\n# Quy ước" }
	wantList := func(unreadable bool, names ...string) {
		t.Helper()
		got, err := Departments(context.Background(), db.DB, h.tenant)
		if err != nil || got.Names == nil || !slices.Equal(got.Names, names) || got.Unreadable != unreadable {
			t.Fatalf("departments = %#v, %v; want %q, unreadable %v", got, err, names, unreadable)
		}
	}
	want := func(names ...string) {
		t.Helper()
		wantList(false, names...)
	}
	h.tick()
	want()

	// Broken from the start: there is no list to keep.
	h.drive.note(id, testRoot, "MEMORY.md", memory("phong-ban: [Sales"))
	h.hourLater()
	wantList(true)

	// The list needs no access tag, and opens nothing.
	h.drive.note(id, testRoot, "MEMORY.md", memory("phong-ban: [Sales, Kho vận]"))
	h.hourLater()
	want("Sales", "Kho vận")
	if f := h.file(id); f.LoadedMD5 != "" || len(f.AccessTags) != 0 || len(f.LiveTags) != 0 {
		t.Fatalf("the list opened the note: %+v", f)
	}
	if rights, err := ListRights(context.Background(), db.DB, h.tenant); err != nil || len(rights) != 0 {
		t.Fatalf("rights = %v, %v", rights, err)
	}

	// Only the note at the top of the folder counts.
	h.drive.folder("folderkho00001", testRoot, "Kho")
	h.drive.note("notememory0002", "folderkho00001", "MEMORY.md", memory("phong-ban: [Khác]"))
	h.drive.note("notememory0003", testRoot, "MEMORY (1).md", memory("phong-ban: [Khác]"))
	h.drive.note("notememory0004", testRoot, "MÉMORY.md", memory("phong-ban: [Khác]"))
	h.drive.note("notememory0005", testRoot, "memory.md", memory("phong-ban: [Khác]"))
	h.hourLater()
	want("Sales", "Kho vận")

	// An edit made while the note was elsewhere shows once it is back.
	h.drive.note(id, "folderkho00001", "MEMORY.md", memory("phong-ban: [Sales, Kho vận]"))
	h.hourLater()
	want()
	h.drive.note(id, "folderkho00001", "MEMORY.md", memory("phong-ban: [Sales]"))
	h.hourLater()
	h.drive.note(id, testRoot, "MEMORY.md", memory("phong-ban: [Sales]"))
	h.hourLater()
	want("Sales")

	// The list goes with the property and with the note.
	h.drive.note(id, testRoot, "MEMORY.md", memory("tags: x"))
	h.hourLater()
	want()
	// A front matter that cannot be read says nothing about the list: the last
	// one stays, and is marked until the note is repaired. The second note is
	// what an editor that reformats Markdown made of a good one.
	for _, broken := range []string{memory("phong-ban: [Marketing"), "---\n\ntitle: MEMORY aliases:\n\n- Quy ước tags:  \n- memory phong-ban:  \n- Marketing\n\n---\n", "---\nphong-ban: [Marketing]\n"} {
		h.drive.note(id, testRoot, "MEMORY.md", memory("phong-ban: [Sales]"))
		h.hourLater()
		want("Sales")
		h.drive.note(id, testRoot, "MEMORY.md", broken)
		h.hourLater()
		wantList(true, "Sales")
		h.hourLater()
		wantList(true, "Sales")
	}
	// A wrong access tag leaves the list readable.
	h.drive.note(id, testRoot, "MEMORY.md", memory("tags: [quyen/a/b]\nphong-ban: [Kho vận]"))
	h.hourLater()
	want("Kho vận")
	h.drive.note(id, testRoot, "MEMORY.md", memory("phong-ban: [Marketing]"))
	h.hourLater()
	want("Marketing")
	if err := h.svc.Disconnect(context.Background(), h.tenant); err != nil {
		t.Fatal(err)
	}
	want()
}

func TestDepartmentsHealAfterAnOlderAppMySQL(t *testing.T) {
	h := newHarness(t)
	id, other := "notememory0001", "noteother00001"
	h.drive.note(id, testRoot, "MEMORY.md", "---\nphong-ban: [Sales]\n---\n")
	h.drive.note(other, testRoot, "Khác.md", "---\ntags: x\n---\n")
	h.syncNow()
	// Read by a version without the column, before an upgrade or after a
	// rollback: the checksums match, but the list is missing or old.
	for _, left := range []any{nil, `["Cũ"]`} {
		if err := db.DB.Exec("UPDATE drive_knowledge_files SET departments = ? WHERE tenant_id = ?", left, h.tenant).Error; err != nil {
			t.Fatal(err)
		}
		h.drive.take("head")
		h.hourLater()
		if got, err := Departments(context.Background(), db.DB, h.tenant); err != nil || !slices.Equal(got.Names, []string{"Sales"}) {
			t.Fatalf("departments = %+v, %v", got, err)
		}
		if n := h.drive.take("head"); n != 1 {
			t.Fatalf("read %d notes, want only MEMORY.md", n)
		}
	}
}

func TestDepartmentsNeverTouchTheRightsOfTheNoteMySQL(t *testing.T) {
	h := newHarness(t)
	h.right("tai-chinh", models.AccessInternal)
	id, long := "notememory0001", strings.Repeat("Nội quy dài. ", 2000)
	front := func(tag, departments string) string {
		return "---\ntags: [quyen/" + tag + "]\nphong-ban: " + departments + "\n---\n" + long
	}
	h.drive.note(id, testRoot, "MEMORY.md", front("tai-chinh", "[Sales]"))
	h.syncNow()
	if err := db.DB.Exec("UPDATE drive_knowledge_files SET error = ?, retry_count = 3 WHERE file_id = ?", ErrEmbedding, id).Error; err != nil {
		t.Fatal(err)
	}
	before := h.file(id)
	if !slices.Equal(before.LiveTags, []string{"tai-chinh"}) {
		t.Fatalf("live tags = %v", before.LiveTags)
	}
	// An edit that is undone within the check: the top of the note shows other
	// tags, but Google names the version that is already loaded.
	h.drive.text[id] = front("noi-bo", "[Sales, Kho vận]")
	h.hourLater()
	after := h.file(id)
	if !slices.Equal(after.Departments, []string{"Sales", "Kho vận"}) {
		t.Fatalf("departments = %q", after.Departments)
	}
	after.Departments, after.UpdatedAt = before.Departments, before.UpdatedAt
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("reading the list changed the note:\n%+v\n%+v", before, after)
	}

	// A read that fails keeps the list, and the check goes on.
	delete(h.drive.files, id)
	h.hourLater()
	if got, err := Departments(context.Background(), db.DB, h.tenant); err != nil || len(got.Names) != 2 || h.source().Error != "" {
		t.Fatalf("departments = %+v, %v; source error %q", got, err, h.source().Error)
	}
}

func TestTagsMustComeFromTheListedVersionMySQL(t *testing.T) {
	h := newHarness(t)
	h.right("noi-bo", models.AccessInternal)
	h.syncNow()
	for id, body := range map[string]string{"noteshort00001": "Nội quy", "notelong000001": strings.Repeat("Nội quy dài. ", 2000)} {
		h.drive.note(id, testRoot, id+".md", tagged("quyen/noi-bo", body))
		listed := *h.drive.files[id]
		// Edited after Google listed it: the top now shows other tags.
		h.drive.note(id, testRoot, id+".md", tagged("quyen/khach-hang", body))
		h.drive.changes = append(h.drive.changes, driveChange{FileID: id, File: &listed})
		h.hourLater()
		if f := h.file(id); f.TagsMD5 != "" || f.Error != ErrChanged || len(f.AccessTags) != 0 {
			t.Fatalf("%s: tags of another version were saved: %+v", id, f)
		}
		// The edit is undone, so Google names the same version again.
		h.drive.note(id, testRoot, id+".md", tagged("quyen/noi-bo", body))
		h.hourLater()
		h.syncNow()
		h.wantReadable(id, "noi-bo", true)
	}
}

func TestLongNoteContinuesAfterAFailureMySQL(t *testing.T) {
	h := newHarness(t)
	h.right("noi-bo", models.AccessInternal)
	id := "notelong000001"
	var body strings.Builder
	for i := range 3 * passageBatch {
		fmt.Fprintf(&body, "# Mục %d\n%s\n\n", i, strings.Repeat(fmt.Sprintf("Quy định số %d. ", i), 60))
	}
	h.drive.note(id, testRoot, "A.md", tagged("quyen/noi-bo", body.String()))
	want := len(splitPassages(strings.TrimSpace(body.String())))
	if want <= 2*passageBatch {
		t.Fatalf("the note is too short for this test: %d passages", want)
	}
	embed := h.svc.embed
	h.svc.embed = func(ctx context.Context, tenantID, text string) ([]float32, error) {
		if h.embeds == passageBatch+5 {
			return nil, errors.New("embedding service down")
		}
		return embed(ctx, tenantID, text)
	}
	h.clock = h.clock.Add(time.Minute)
	if err := h.svc.RequestSync(context.Background(), h.tenant); err != nil {
		t.Fatal(err)
	}
	h.tick()
	if f := h.file(id); f.Error != ErrEmbedding || f.Version != "" {
		t.Fatalf("error=%q version=%q", f.Error, f.Version)
	}
	h.wantReadable(id, "noi-bo", false)

	h.svc.embed, h.embeds = embed, 0
	h.clock = h.clock.Add(10 * time.Minute)
	h.syncNow()
	h.wantReadable(id, "noi-bo", true)
	if h.embeds != want-passageBatch {
		t.Fatalf("embedded %d passages again, want only the %d missing ones", h.embeds, want-passageBatch)
	}
	var chunks int64
	db.DB.Model(&models.DriveKnowledgeChunk{}).Where("tenant_id = ?", h.tenant).Count(&chunks)
	if f := h.file(id); int(chunks) != want || len(h.index.docs) != want || f.ChunkCount != want || f.AttemptVersion != "" {
		t.Fatalf("chunks=%d vectors=%d, want %d of one version", chunks, len(h.index.docs), want)
	}
}

func TestSyncDeleteRestoreAndPurgeMySQL(t *testing.T) {
	h := newHarness(t)
	h.right("noi-bo", models.AccessInternal)
	text := tagged("quyen/noi-bo", "Nội quy")
	h.drive.folder("folderareas001", testRoot, "Areas")
	h.drive.note("notea000000001", "folderareas001", "A.md", text)
	h.drive.note("noteb000000001", testRoot, "B.md", text)
	h.syncNow()
	if h.embeds != 2 { // same text under two titles
		t.Fatalf("embeds = %d", h.embeds)
	}

	h.drive.remove("noteb000000001")
	h.hourLater()
	h.wantReadable("noteb000000001", "noi-bo", false)
	h.drive.note("noteb000000001", testRoot, "B.md", text)
	h.hourLater()
	h.wantReadable("noteb000000001", "noi-bo", true)

	// A folder moved out takes its notes with it, although Google names
	// only the folder.
	h.drive.folder("folderareas001", "someotherplace", "Areas")
	h.hourLater()
	h.wantReadable("notea000000001", "noi-bo", false)
	h.wantReadable("noteb000000001", "noi-bo", true)

	h.clock = h.clock.Add(purgeAfter + time.Hour)
	h.tick()
	var left int64
	db.DB.Model(&models.DriveKnowledgeChunk{}).Where("tenant_id = ? AND file_id = ?", h.tenant, "notea000000001").Count(&left)
	if left != 0 || len(h.index.docs) != 1 {
		t.Fatalf("purge left chunks=%d vectors=%d", left, len(h.index.docs))
	}

	// Disconnecting hides everything at once and forgets the key.
	if err := h.svc.Disconnect(context.Background(), h.tenant); err != nil {
		t.Fatal(err)
	}
	h.wantReadable("noteb000000001", "noi-bo", false)
	if src := h.source(); src.Enabled || len(src.CredentialsEncrypted) != 0 {
		t.Fatalf("source after disconnect: %+v", src)
	}
	// A purge that is interrupted is taken up again.
	h.index.fail = true
	h.clock = h.clock.Add(purgeAfter + time.Hour)
	h.tick()
	if len(h.index.docs) == 0 {
		t.Fatal("the store was down")
	}
	h.index.fail = false
	h.tick()
	db.DB.Model(&models.DriveKnowledgeChunk{}).Where("tenant_id = ?", h.tenant).Count(&left)
	if len(h.index.docs) != 0 || left != 0 {
		t.Fatal("a disconnected folder must still be purged")
	}
}

func TestSyncFailuresKeepDataMySQL(t *testing.T) {
	h := newHarness(t)
	h.right("noi-bo", models.AccessInternal)
	id := "notea000000001"
	h.drive.note(id, testRoot, "A.md", tagged("quyen/noi-bo", "Nội quy"))
	h.syncNow()

	// Google refuses or is down: nothing is treated as deleted.
	for _, status := range []int{http.StatusForbidden, http.StatusServiceUnavailable, http.StatusNotFound} {
		h.drive.fail = status
		h.hourLater()
		if src := h.source(); src.Error == "" || src.NextCheckAt == nil {
			t.Fatalf("status %d was not reported", status)
		}
		h.wantReadable(id, "noi-bo", true)
	}
	calls := func() int { h.drive.fail = 0; return h.drive.take("changes") }
	calls()
	h.tick()
	if calls() != 0 {
		t.Fatal("a failed sync must back off")
	}
	h.hourLater()
	if src := h.source(); src.Error != "" || src.ErrorCount != 0 {
		t.Fatalf("did not recover: %+v", src)
	}

	// A bookmark Google rejects leads to one complete listing.
	h.drive.badToken = true
	h.drive.take("list")
	h.hourLater()
	if h.drive.take("list") == 0 || h.source().Error != "" {
		t.Fatal("an expired bookmark must be replaced")
	}
	h.drive.badToken = false

	// The vector store is down: the note keeps its previous text.
	h.index.fail = true
	h.drive.note(id, testRoot, "A.md", tagged("quyen/noi-bo", "Nội quy mới"))
	h.clock = h.clock.Add(time.Minute)
	if err := h.svc.RequestSync(context.Background(), h.tenant); err != nil {
		t.Fatal(err)
	}
	h.tick()
	if f := h.file(id); f.Error != ErrVectorStore || h.text(id) != "Nội quy" {
		t.Fatalf("error=%q text=%q", f.Error, h.text(id))
	}
	h.wantReadable(id, "noi-bo", true)
	h.index.fail = false
	h.clock = h.clock.Add(10 * time.Minute)
	h.syncNow()
	if h.text(id) != "Nội quy mới" {
		t.Fatal("the note was not retried")
	}

	// Edited between the check and the load: the text is not taken.
	h.drive.note(id, testRoot, "A.md", tagged("quyen/noi-bo", "Bản ba"))
	h.hourLater()
	h.drive.text[id] = tagged("quyen/noi-bo", "Bản bốn")
	h.svc.runTenant(context.Background(), h.tenant)
	if h.text(id) != "Nội quy mới" {
		t.Fatal("text without a matching check was loaded")
	}

	// Too large: listed, closed, never loaded.
	h.drive.note(id, testRoot, "A.md", tagged("quyen/noi-bo", strings.Repeat("x", 1025<<10)))
	h.syncNow()
	h.wantReadable(id, "noi-bo", false)
	if got := FileState(h.file(id), []string{"noi-bo"}, 1024); got != StateTooLarge {
		t.Fatalf("state = %s", got)
	}
}

// Google sometimes refuses one file without saying why. The others go on, and
// the file is tried again later.
func TestSyncGoesOnPastAFileRefusedWithoutAReasonMySQL(t *testing.T) {
	h := newHarness(t)
	h.right("noi-bo", models.AccessInternal)
	first, second := "notea000000001", "noteb000000001"
	h.drive.note(first, testRoot, "A.md", tagged("quyen/noi-bo", "Nội quy"))
	h.drive.note(second, testRoot, "B.md", tagged("quyen/noi-bo", "Giờ làm"))
	h.drive.bareAt = "/files/" + first
	h.syncNow()
	if f := h.file(first); f.Error != ErrUnavailable || f.RetryAt == nil {
		t.Fatalf("the refused file: %q, again at %v", f.Error, f.RetryAt)
	}
	if h.source().Error != "" || h.text(second) != "Giờ làm" {
		t.Fatalf("the other file waits: source %q, text %q", h.source().Error, h.text(second))
	}
	h.drive.bareAt = ""
	h.hourLater()
	h.syncNow()
	if h.text(first) != "Nội quy" {
		t.Fatalf("not tried again: %+v", h.file(first))
	}

	// Refused for one file after the other it is not about the files.
	for i := range 3 * giveUpAfter {
		h.drive.note(fmt.Sprintf("notec%09d", i), testRoot, fmt.Sprintf("C%d.md", i), tagged("quyen/noi-bo", "Chữ"))
	}
	h.drive.bareAt = "/files/note"
	h.hourLater()
	var failed int64
	if err := db.DB.Model(&models.DriveKnowledgeFile{}).Where("tenant_id = ? AND error <> ''", h.tenant).Count(&failed).Error; err != nil {
		t.Fatal(err)
	}
	if src := h.source(); src.Error != ErrUnavailable || failed >= giveUpAfter {
		t.Fatalf("source %q, %d files marked", src.Error, failed)
	}
}

func TestLeaseStopsAWorkerWhoseSourceChangedMySQL(t *testing.T) {
	h := newHarness(t)
	h.right("noi-bo", models.AccessInternal)
	h.drive.note("notea000000001", testRoot, "A.md", tagged("quyen/noi-bo", "Nội quy"))
	src := h.source()
	src.LeaseToken = "someone else"
	client, err := h.svc.newClient(keyFile(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.svc.check(context.Background(), &src, client); !errors.Is(err, errLeaseLost) {
		t.Fatalf("err = %v", err)
	}
	var rows int64
	db.DB.Model(&models.DriveKnowledgeFile{}).Where("tenant_id = ?", h.tenant).Count(&rows)
	if rows != 0 {
		t.Fatal("a worker without the lease wrote to the ledger")
	}

	// Passages that the current worker is still loading are not its to clean.
	if err := db.DB.Create(&models.DriveKnowledgeChunk{ID: pkg.NewUUID(), TenantID: h.tenant, FileID: "notea000000001", Version: "loading"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := h.svc.sweep(context.Background(), src); !errors.Is(err, errLeaseLost) {
		t.Fatalf("sweep: %v", err)
	}
	if db.DB.Model(&models.DriveKnowledgeChunk{}).Where("tenant_id = ?", h.tenant).Count(&rows); rows != 1 {
		t.Fatal("a worker without the lease deleted passages")
	}
}

func TestAnotherFolderClosesTheOldNotesAtOnceMySQL(t *testing.T) {
	h := newHarness(t)
	h.right("noi-bo", models.AccessInternal)
	h.drive.folder("folderb0000001", testRoot, "B")
	h.drive.note("notea000000001", testRoot, "A.md", tagged("quyen/noi-bo", "Nội quy"))
	h.drive.note("noteb000000001", "folderb0000001", "B.md", tagged("quyen/noi-bo", "Quy trình"))
	h.syncNow()
	h.wantReadable("notea000000001", "noi-bo", true)
	embeds := h.embeds

	if err := h.svc.Connect(context.Background(), h.tenant, nil, "folderb0000001", DefaultSettings); err != nil {
		t.Fatal(err)
	}
	h.wantReadable("notea000000001", "noi-bo", false)
	h.wantReadable("noteb000000001", "noi-bo", false)
	h.tick()
	h.wantReadable("notea000000001", "noi-bo", false)
	h.wantReadable("noteb000000001", "noi-bo", true)
	if h.embeds != embeds || h.text("noteb000000001") != "Quy trình" {
		t.Fatalf("the shared note was loaded again: %d embeddings", h.embeds-embeds)
	}
}

func TestTrashedRootClosesItsNotesMySQL(t *testing.T) {
	h := newHarness(t)
	h.right("noi-bo", models.AccessInternal)
	id := "notea000000001"
	h.drive.note(id, testRoot, "A.md", tagged("quyen/noi-bo", "Nội quy"))
	h.syncNow()
	trash := func(trashed bool) {
		h.drive.files[testRoot].Trashed = trashed
		h.drive.touch(testRoot)
	}
	trash(true)
	h.hourLater()
	h.wantReadable(id, "noi-bo", false)
	if src := h.source(); src.Error != ErrFolder {
		t.Fatalf("error = %q", src.Error)
	}
	trash(false)
	h.hourLater()
	h.wantReadable(id, "noi-bo", true)
	if h.embeds != 1 {
		t.Fatal("a restored folder was loaded again")
	}
}

func TestIndexKeyNamesTheDatabase(t *testing.T) {
	key := func(change func(*config.Config)) string {
		cfg := &config.Config{AstraDBAPIEndpoint: "https://one.example", AstraDBToken: "t", AstraDBKeyspace: "k"}
		cfg.ChatMemory.DriveKBAstraCollection = "c"
		change(cfg)
		return New(cfg).indexKey
	}
	base := key(func(*config.Config) {})
	if base != key(func(c *config.Config) { c.AstraDBToken = "renewed" }) {
		t.Fatal("a renewed token is still the same database")
	}
	if base == key(func(c *config.Config) { c.AstraDBAPIEndpoint = "https://two.example" }) || base == key(func(c *config.Config) { c.AstraDBKeyspace = "other" }) {
		t.Fatal("another database must load the notes again")
	}
}

func TestConnectChecksFolderAndKeyMySQL(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.drive.note("notea000000001", testRoot, "A.md", "x")
	for name, tc := range map[string]struct {
		key    []byte
		folder string
		code   string
	}{
		"not json":     {[]byte("x"), testRoot, ErrCredentials},
		"wrong type":   {[]byte(`{"type":"authorized_user"}`), testRoot, ErrCredentials},
		"not shared":   {nil, "unknownfolder1", ErrFolder},
		"not a folder": {nil, "notea000000001", ErrFolder},
	} {
		if err := h.svc.Connect(ctx, h.tenant, tc.key, tc.folder, DefaultSettings); CodeOf(err) != tc.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := h.svc.Connect(ctx, pkg.NewUUID(), nil, testRoot, DefaultSettings); CodeOf(err) != ErrCredentials {
		t.Errorf("a first connection needs a key: %v", err)
	}
	// Midnight is a valid limit, not a missing value.
	if err := h.svc.Connect(ctx, h.tenant, nil, testRoot, Settings{MaxFileKB: 10, LoadFromHour: 0, LoadToHour: 0}); err != nil {
		t.Fatal(err)
	}
	src := h.source()
	if src.LoadFromHour != 0 || src.LoadToHour != 0 || src.MaxFileKB != 10 || src.ClientEmail != "bot@test.iam" || !h.svc.inLoadWindow(src) {
		t.Fatalf("source = %+v", src)
	}
	if strings.Contains(string(src.CredentialsEncrypted), "service_account") {
		t.Fatal("the key file is stored in clear text")
	}
	if fmt.Sprint(src.PageToken) != "" {
		t.Fatal("a new connection must list the folder")
	}
}
