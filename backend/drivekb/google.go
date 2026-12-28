package drivekb

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Error codes shown on the Drive tab. They are stored in MySQL and
// translated by the UI, so raw Google responses never reach the page.
const (
	ErrCredentials = "credentials_invalid"
	ErrFolder      = "folder_not_found"
	ErrAPIDisabled = "drive_api_disabled"
	ErrForbidden   = "drive_forbidden"
	ErrUnavailable = "drive_unavailable"
	ErrTooLarge    = "too_large"
	ErrChanged     = "changed_while_reading"
	ErrEmbedding   = "embedding_failed"
	ErrVectorStore = "vector_store_failed"
	ErrInternal    = "internal"
	// ErrSharingHidden is a folder the Google guard cannot work with.
	ErrSharingHidden = "sharing_hidden"
	// ErrAuthor is the Google account for new notes (models.DriveNoteAuthor)
	// that Google no longer lets the app use.
	ErrAuthor = "author_signed_out"
	// ErrAuthorScope is an account that may not make files in the folder with
	// the narrow access it gave, ErrAuthorHidden one whose files the service
	// account could not change afterwards.
	ErrAuthorScope  = "author_needs_access"
	ErrAuthorHidden = "author_files_hidden"
	// ErrOAuthApp is the app's own registration with Google (OAuthApp) that
	// Google does not accept: no account can be used until it is set right.
	ErrOAuthApp = "google_app_rejected"
	// ErrStorageFull is an account without room for the file it owns,
	// ErrFolderFull a folder, drive or account with as many files as Google
	// allows. More access helps neither.
	ErrStorageFull = "storage_full"
	ErrFolderFull  = "folder_full"
)

// CodeError carries one of the codes above and the cause for the log.
type CodeError struct {
	Code  string
	Cause error
}

func (e *CodeError) Error() string { return e.Code + ": " + e.Cause.Error() }
func (e *CodeError) Unwrap() error { return e.Cause }

func coded(code string, cause error) error { return &CodeError{Code: code, Cause: cause} }

// CodeOf returns the code of err, or ErrInternal.
func CodeOf(err error) string {
	var c *CodeError
	if errors.As(err, &c) {
		return c.Code
	}
	return ErrInternal
}

var (
	// errNotFound is a file Google no longer shows to the service account.
	errNotFound = errors.New("drive file not found")
	// errBadRequest is how Google answers a page token it no longer accepts.
	errBadRequest = errors.New("drive rejected the request")
	// errUnexplained is a refusal without a reason.
	errUnexplained = errors.New("drive refused without a reason")
	// errTrashed is a root folder that someone moved to the trash.
	errTrashed = errors.New("the folder is in the trash")
)

const (
	googleTokenURL = "https://oauth2.googleapis.com/token"
	googleRevoke   = "https://oauth2.googleapis.com/revoke"
	googleDriveURL = "https://www.googleapis.com/drive/v3"
	googleUploads  = "https://www.googleapis.com/upload/drive/v3"
	// driveScope is all the sync asks for. Only the client that saves a note a
	// person has confirmed (write.go) asks for writeScope.
	driveScope = "https://www.googleapis.com/auth/drive.readonly"
	folderMime = "application/vnd.google-apps.folder"
	fileFields = "id,name,mimeType,parents,trashed,size,md5Checksum,modifiedTime,driveId"
	// sharingFields are asked for on the root folder, and on every file while
	// the Google guard is on. Google fills them in only for an account that may
	// share the file.
	sharingFields = fileFields + ",permissions(type,emailAddress,expirationTime,deleted,view)"
	// parentsPerQuery keeps one listing call to a reasonable query length.
	parentsPerQuery = 25
)

var driveHTTP = &http.Client{Timeout: 60 * time.Second}

// Credentials is the part of a service-account key file the sync uses. The
// token address in the file is ignored: requests only ever go to Google.
type Credentials struct {
	Type         string `json:"type"`
	ClientEmail  string `json:"client_email"`
	PrivateKeyID string `json:"private_key_id"`
	PrivateKey   string `json:"private_key"`
}

// ParseCredentials reads a service-account key file.
func ParseCredentials(raw []byte) (Credentials, *rsa.PrivateKey, error) {
	var c Credentials
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, nil, coded(ErrCredentials, errors.New("not a JSON key file"))
	}
	if c.Type != "service_account" || c.ClientEmail == "" || len(c.ClientEmail) > 255 || c.PrivateKey == "" {
		return c, nil, coded(ErrCredentials, errors.New("not a service-account key file"))
	}
	key, err := jwt.ParseRSAPrivateKeyFromPEM([]byte(c.PrivateKey))
	if err != nil {
		return c, nil, coded(ErrCredentials, errors.New("unreadable private key"))
	}
	return c, key, nil
}

type driveFile struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	MimeType     string    `json:"mimeType"`
	Parents      []string  `json:"parents"`
	Trashed      bool      `json:"trashed"`
	Size         string    `json:"size"`
	MD5          string    `json:"md5Checksum"`
	ModifiedTime time.Time `json:"modifiedTime"`
	DriveID      string    `json:"driveId"`

	Permissions  []drivePermission `json:"permissions,omitempty"`
	Capabilities struct {
		CanEdit        bool `json:"canEdit"`
		CanAddChildren bool `json:"canAddChildren"`
	} `json:"capabilities"`
}

func (f driveFile) isFolder() bool { return f.MimeType == folderMime }

// hidden entries belong to tools (.obsidian, .trash), not to the notes.
func (f driveFile) hidden() bool { return strings.HasPrefix(f.Name, ".") }

// isNote reports a stored Markdown file. A Google Doc named "x.md" has no
// checksum and is not one.
func (f driveFile) isNote() bool {
	return !f.isFolder() && f.MD5 != "" && strings.HasSuffix(strings.ToLower(f.Name), ".md")
}

func (f driveFile) sizeBytes() int64 {
	n, _ := strconv.ParseInt(f.Size, 10, 64)
	return n
}

type driveChange struct {
	FileID  string     `json:"fileId"`
	Removed bool       `json:"removed"`
	File    *driveFile `json:"file"`
}

// driveClient talks to the Drive API with a service account, or as the person
// who signed in with refresh (with).
type driveClient struct {
	email, keyID string
	key          *rsa.PrivateKey
	scope        string
	refresh      url.Values
	tokenURL     string
	baseURL      string
	uploadURL    string
	retryDelay   time.Duration

	mu      sync.Mutex
	token   string
	expires time.Time
}

func newDriveClient(credentials []byte) (*driveClient, error) {
	c, key, err := ParseCredentials(credentials)
	if err != nil {
		return nil, err
	}
	return &driveClient{
		email: c.ClientEmail, keyID: c.PrivateKeyID, key: key, scope: driveScope,
		tokenURL: googleTokenURL, baseURL: googleDriveURL, uploadURL: googleUploads, retryDelay: time.Second,
	}, nil
}

// grant is what the client shows Google for an access token.
func (c *driveClient) grant(now time.Time) (url.Values, error) {
	if c.refresh != nil {
		return c.refresh, nil
	}
	assertion := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": c.email, "scope": c.scope, "aud": googleTokenURL,
		"iat": now.Add(-30 * time.Second).Unix(), "exp": now.Add(55 * time.Minute).Unix(),
	})
	assertion.Header["kid"] = c.keyID
	signed, err := assertion.SignedString(c.key)
	if err != nil {
		return nil, coded(ErrCredentials, err)
	}
	return url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {signed}}, nil
}

func (c *driveClient) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if c.token != "" && now.Before(c.expires) {
		return c.token, nil
	}
	form, err := c.grant(now)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := driveHTTP.Do(req)
	if err != nil {
		return "", coded(ErrUnavailable, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error"`
	}
	if err == nil {
		err = json.Unmarshal(body, &out)
	}
	cause := fmt.Errorf("token status %d %s", resp.StatusCode, out.Error)
	switch {
	case resp.StatusCode == http.StatusOK && err == nil && out.AccessToken != "":
	case resp.StatusCode == http.StatusOK, busyStatus(resp.StatusCode), out.Error == "":
		// Only Google's own word ends a key or a sign-in, not an answer that
		// broke off or came from something in between.
		return "", coded(ErrUnavailable, cause)
	case c.refresh == nil:
		return "", coded(ErrCredentials, cause)
	case slices.Contains([]string{"invalid_client", "deleted_client", "disabled_client"}, out.Error):
		return "", coded(ErrOAuthApp, cause)
	default:
		// invalid_grant is a sign-in that ended, unauthorized_client one that
		// was given to another registration of the app: a new one mends both.
		return "", coded(ErrAuthor, cause)
	}
	c.token = out.AccessToken
	c.expires = now.Add(time.Duration(out.ExpiresIn)*time.Second - time.Minute)
	return c.token, nil
}

// get performs one read, retrying rate limits and server errors. maxBytes
// bounds the body; a longer one is an ErrTooLarge.
func (c *driveClient) get(ctx context.Context, path string, query url.Values, rangeHeader string, maxBytes int64) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		body, retry, err := c.getOnce(ctx, path, query, rangeHeader, maxBytes)
		if err == nil || !retry || attempt == 3 {
			return body, err
		}
		timer := time.NewTimer(c.retryDelay << attempt)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func (c *driveClient) getOnce(ctx context.Context, path string, query url.Values, rangeHeader string, maxBytes int64) ([]byte, bool, error) {
	token, err := c.accessToken(ctx)
	if err != nil {
		return nil, CodeOf(err) == ErrUnavailable, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path+"?"+query.Encode(), nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	resp, err := driveHTTP.Do(req)
	if err != nil {
		return nil, ctx.Err() == nil, coded(ErrUnavailable, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
		if err != nil {
			return nil, ctx.Err() == nil, coded(ErrUnavailable, err)
		}
		if int64(len(body)) > maxBytes {
			return nil, false, coded(ErrTooLarge, errors.New("response over the limit"))
		}
		return body, false, nil
	case http.StatusRequestedRangeNotSatisfiable:
		return nil, false, nil // an empty file has no first byte
	}
	retry, err := c.refusal(resp)
	return nil, retry, err
}

// busyStatus reports whether a status says that Google cannot answer just now.
func busyStatus(status int) bool {
	return status >= 500 || status == http.StatusTooManyRequests || status == http.StatusRequestTimeout
}

// refusal reads an answer that is not a success, and whether asking again at
// once may help.
func (c *driveClient) refusal(resp *http.Response) (retry bool, err error) {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var failure struct {
		Error struct {
			Message string `json:"message"`
			Errors  []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &failure)
	reason := ""
	if len(failure.Error.Errors) > 0 {
		reason = failure.Error.Errors[0].Reason
	}
	cause := fmt.Errorf("drive status %d %s", resp.StatusCode, reason)
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return false, errNotFound
	case resp.StatusCode == http.StatusBadRequest, resp.StatusCode == http.StatusGone:
		return false, coded(ErrUnavailable, errBadRequest)
	case resp.StatusCode == http.StatusUnauthorized:
		// The access token may end early. Whether the key or the sign-in still
		// counts is told when the next try asks for a new one (accessToken).
		c.mu.Lock()
		c.token = ""
		c.mu.Unlock()
		return true, coded(ErrUnavailable, cause)
	case busyStatus(resp.StatusCode), reason == "rateLimitExceeded", reason == "userRateLimitExceeded":
		return true, coded(ErrUnavailable, cause)
	case resp.StatusCode == http.StatusForbidden && reason == "":
		// Google gives the reason of every refusal that is about rights.
		return true, coded(ErrUnavailable, fmt.Errorf("%w: %w", errUnexplained, cause))
	}
	switch reason {
	case "dailyLimitExceeded", "sharingRateLimitExceeded", "UrlLeaseLimitExceeded":
		return false, coded(ErrUnavailable, cause) // later, not in a few seconds
	case "storageQuotaExceeded":
		return false, coded(ErrStorageFull, cause)
	case "teamDriveFileLimitExceeded", "numChildrenInNonRootLimitExceeded", "activeItemCreationLimitExceeded":
		return false, coded(ErrFolderFull, cause)
	case "accessNotConfigured":
		return false, coded(ErrAPIDisabled, cause)
	}
	return false, coded(ErrForbidden, cause)
}

func (c *driveClient) getJSON(ctx context.Context, path string, query url.Values, out any) error {
	body, err := c.get(ctx, path, query, "", 16<<20)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return coded(ErrUnavailable, fmt.Errorf("read Drive response: %w", err))
	}
	return nil
}

// file reads the current metadata of a file or folder.
func (c *driveClient) file(ctx context.Context, id, fields string) (f driveFile, err error) {
	err = c.getJSON(ctx, "/files/"+url.PathEscape(id), url.Values{"fields": {fields}, "supportsAllDrives": {"true"}}, &f)
	return f, err
}

// folder reads the root folder and checks that it is one.
func (c *driveClient) folder(ctx context.Context, id string) (driveFile, error) {
	f, err := c.file(ctx, id, sharingFields)
	switch {
	case errors.Is(err, errNotFound), err == nil && !f.isFolder():
		return f, coded(ErrFolder, errors.New("not a folder shared with the service account"))
	case err == nil && f.Trashed:
		return f, coded(ErrFolder, errTrashed)
	}
	return f, err
}

// children lists what lies directly inside the given folders, on request with
// whom it is shared.
func (c *driveClient) children(ctx context.Context, parents []string, sharing bool) ([]driveFile, error) {
	fields, pageSize := fileFields, "1000"
	if sharing {
		// Sharing lists can be long, and a response has a size limit.
		fields, pageSize = sharingFields, "100"
	}
	var out []driveFile
	for len(parents) > 0 {
		n := min(len(parents), parentsPerQuery)
		terms := make([]string, n)
		for i, id := range parents[:n] {
			terms[i] = "'" + id + "' in parents"
		}
		parents = parents[n:]
		query := url.Values{
			"q":                         {"(" + strings.Join(terms, " or ") + ") and trashed = false"},
			"fields":                    {"nextPageToken,incompleteSearch,files(" + fields + ")"},
			"pageSize":                  {pageSize},
			"supportsAllDrives":         {"true"},
			"includeItemsFromAllDrives": {"true"},
		}
		for {
			var page struct {
				NextPageToken    string      `json:"nextPageToken"`
				IncompleteSearch bool        `json:"incompleteSearch"`
				Files            []driveFile `json:"files"`
			}
			if err := c.getJSON(ctx, "/files", query, &page); err != nil {
				return nil, err
			}
			if page.IncompleteSearch {
				// Missing entries would look like deleted notes.
				return nil, coded(ErrUnavailable, errors.New("incomplete listing"))
			}
			out = append(out, page.Files...)
			if page.NextPageToken == "" {
				break
			}
			query.Set("pageToken", page.NextPageToken)
		}
	}
	return out, nil
}

func driveScopeQuery(sharedDriveID string) url.Values {
	q := url.Values{"supportsAllDrives": {"true"}}
	if sharedDriveID != "" {
		q.Set("driveId", sharedDriveID)
	}
	return q
}

func (c *driveClient) startPageToken(ctx context.Context, sharedDriveID string) (string, error) {
	var out struct {
		StartPageToken string `json:"startPageToken"`
	}
	if err := c.getJSON(ctx, "/changes/startPageToken", driveScopeQuery(sharedDriveID), &out); err != nil {
		return "", err
	}
	if out.StartPageToken == "" {
		return "", coded(ErrUnavailable, errors.New("no start page token"))
	}
	return out.StartPageToken, nil
}

// changes reads the change feed from token to its end and returns the token
// to continue from next time.
func (c *driveClient) changes(ctx context.Context, sharedDriveID, token string) ([]driveChange, string, error) {
	query := driveScopeQuery(sharedDriveID)
	query.Set("includeItemsFromAllDrives", "true")
	query.Set("includeRemoved", "true")
	query.Set("pageSize", "1000")
	query.Set("fields", "nextPageToken,newStartPageToken,changes(fileId,removed,file("+fileFields+"))")
	var out []driveChange
	for {
		query.Set("pageToken", token)
		var page struct {
			NextPageToken     string        `json:"nextPageToken"`
			NewStartPageToken string        `json:"newStartPageToken"`
			Changes           []driveChange `json:"changes"`
		}
		if err := c.getJSON(ctx, "/changes", query, &page); err != nil {
			return nil, "", err
		}
		out = append(out, page.Changes...)
		if page.NewStartPageToken != "" {
			return out, page.NewStartPageToken, nil
		}
		if page.NextPageToken == "" {
			return nil, "", coded(ErrUnavailable, errors.New("change feed ended without a token"))
		}
		token = page.NextPageToken
	}
}

// content downloads a file, or its first bytes when head is positive.
func (c *driveClient) content(ctx context.Context, id string, head, maxBytes int64) ([]byte, error) {
	rangeHeader := ""
	if head > 0 {
		rangeHeader = fmt.Sprintf("bytes=0-%d", head-1)
	}
	return c.get(ctx, "/files/"+url.PathEscape(id), url.Values{"alt": {"media"}, "supportsAllDrives": {"true"}}, rangeHeader, maxBytes)
}

// revisions lists the checksums of what a file has held, oldest first. Google
// shows them to whoever may change the file, and keeps them for 30 days.
func (c *driveClient) revisions(ctx context.Context, id string) ([]string, error) {
	query := url.Values{"pageSize": {"1000"}, "fields": {"nextPageToken,revisions(md5Checksum)"}}
	var out []string
	for {
		var page struct {
			NextPageToken string `json:"nextPageToken"`
			Revisions     []struct {
				MD5 string `json:"md5Checksum"`
			} `json:"revisions"`
		}
		if err := c.getJSON(ctx, "/files/"+url.PathEscape(id)+"/revisions", query, &page); err != nil {
			return nil, err
		}
		for _, r := range page.Revisions {
			out = append(out, r.MD5)
		}
		if page.NextPageToken == "" {
			return out, nil
		}
		query.Set("pageToken", page.NextPageToken)
	}
}

var driveIDExpr = regexp.MustCompile(`^[A-Za-z0-9_-]{10,128}$`)

// ParseFolderID accepts a folder ID or a Drive folder link.
func ParseFolderID(input string) (string, bool) {
	id := idOf(input, "/folders/")
	return id, driveIDExpr.MatchString(id)
}

// idOf returns the ID in a Google Drive link, where it follows before, and
// anything but a link as it is.
func idOf(input, before string) string {
	input = strings.TrimSpace(input)
	u, err := url.Parse(input)
	if err != nil || u.Host == "" {
		return input
	}
	if u.Host != "drive.google.com" {
		return ""
	}
	if _, after, ok := strings.Cut(u.Path, before); ok {
		id, _, _ := strings.Cut(after, "/")
		return id
	}
	return u.Query().Get("id")
}
