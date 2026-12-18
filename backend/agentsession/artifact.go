package agentsession

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

// KindArtifact is a step that made something for a person to open: a
// report, a sheet, a document. The page lists a run's artifacts and opens
// them in its artifact panel.
const KindArtifact = "artifact"

// Artifact is what a tool made, as its result names it. Any tool, on any
// tool server, adds an artifact to the run that called it by answering
// with an "artifact" object (ArtifactOf): the run records it after the
// call, and the page needs nothing more to show it.
type Artifact struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"content_type,omitempty"`
	Size        int    `json:"size,omitempty"`
	// Href is where the page reads it: a path under the tenant's API
	// (/tenants/:id), whose own route checks the reader's rights. With
	// ?view=1 it answers a preview (package artifactview).
	Href string `json:"href"`
}

// artifactHref is a path under the tenant API: no scheme, no host, no
// query (SafeHref adds: no way up).
var artifactHref = regexp.MustCompile(`^/[A-Za-z0-9._~%-]+(/[A-Za-z0-9._~%-]+)*$`)

// SafeHref reports whether href stays under the path it is joined to: no
// scheme, host or query, and no segment that is, or decodes to, "." or
// ".." or holds a slash (a URL parser reads %2e%2e as "..").
func SafeHref(href string) bool {
	if !artifactHref.MatchString(href) {
		return false
	}
	for _, seg := range strings.Split(href[1:], "/") {
		dec, err := url.PathUnescape(seg)
		if err != nil || dec == "." || dec == ".." || strings.ContainsAny(dec, "/\\") {
			return false
		}
	}
	return true
}

// Valid reports whether a has what the page needs and a safe Href.
func (a Artifact) Valid() bool {
	return strings.TrimSpace(a.ID) != "" && strings.TrimSpace(a.Name) != "" && SafeHref(a.Href)
}

// ArtifactOf returns the artifact a tool's JSON result names under
// "artifact", if it is valid.
func ArtifactOf(result string) (Artifact, bool) {
	result = strings.TrimSpace(result)
	if !strings.HasPrefix(result, "{") || !strings.Contains(result, `"artifact"`) {
		return Artifact{}, false
	}
	var body struct {
		Artifact *Artifact `json:"artifact"`
	}
	if json.Unmarshal([]byte(result), &body) != nil || body.Artifact == nil || !body.Artifact.Valid() {
		return Artifact{}, false
	}
	return *body.Artifact, true
}

// RecordArtifact adds to the run the artifact that tool's successful result
// names, if any. Call it after the tool's own event, so the artifact shows
// under the call that made it.
func (r *Run) RecordArtifact(tool, result string) {
	if r == nil {
		return
	}
	a, ok := ArtifactOf(result)
	if !ok {
		return
	}
	r.Event(Event{Kind: KindArtifact, Tool: tool, Name: a.Name, Status: StatusOK, Input: a})
}
