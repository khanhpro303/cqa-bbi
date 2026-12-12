package channels

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
)

// GetInternalWorkGroupPage verifies the pagination envelope before a private
// task may be sent to a group. The caller must check every page and member.
func (z *ZaloOAAdapter) GetInternalWorkGroupPage(ctx context.Context, groupID string, offset, count int) (GMFGroupMembersData, error) {
	var page GMFGroupMembersData
	if z == nil || z.client == nil || !zaloReconciliationID.MatchString(groupID) || offset < 0 || count < 1 || count > 50 {
		return page, ErrInternalWorkUnavailable
	}
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, zaloAPIBaseV3+"/group/listmember", nil)
		if err != nil {
			return page, ErrInternalWorkUnavailable
		}
		query := req.URL.Query()
		query.Set("group_id", groupID)
		query.Set("offset", strconv.Itoa(offset))
		query.Set("count", strconv.Itoa(count))
		req.URL.RawQuery = query.Encode()

		z.mu.Lock()
		token := z.creds.AccessToken
		z.mu.Unlock()
		if token == "" {
			return page, ErrInternalWorkUnavailable
		}
		req.Header["access_token"] = []string{token}

		status, body, err := doInternalWorkRequestOnce(z.client, req)
		if err != nil || status != http.StatusOK {
			return page, ErrInternalWorkUnavailable
		}
		var response struct {
			Error *int `json:"error"`
			Data  *struct {
				Offset      *int             `json:"offset"`
				Count       *int             `json:"count"`
				Total       *int             `json:"total"`
				MemberCount *int             `json:"member_count"`
				Members     []GMFGroupMember `json:"members"`
			} `json:"data"`
		}
		if json.Unmarshal(body, &response) != nil || response.Error == nil {
			return page, ErrInternalWorkUnavailable
		}
		if *response.Error == -216 && attempt == 0 {
			z.mu.Lock()
			currentToken := z.creds.AccessToken
			z.mu.Unlock()
			if currentToken == token && z.refreshToken(ctx) != nil {
				return page, ErrInternalWorkUnavailable
			}
			continue
		}
		if *response.Error != 0 || response.Data == nil {
			return page, ErrInternalWorkUnavailable
		}
		wire := response.Data
		if wire.Offset == nil || wire.Count == nil || wire.Total == nil || wire.MemberCount == nil ||
			wire.Members == nil || *wire.Offset != offset || *wire.Count != count || *wire.Total < 0 ||
			len(wire.Members) != *wire.MemberCount || len(wire.Members) > count || *wire.Total < offset+len(wire.Members) {
			return page, ErrInternalWorkUnavailable
		}
		return GMFGroupMembersData{Offset: *wire.Offset, Count: *wire.Count, Total: *wire.Total, MemberCount: *wire.MemberCount, Members: wire.Members}, nil
	}
	return page, ErrInternalWorkUnavailable
}
