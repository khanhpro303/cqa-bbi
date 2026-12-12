package channels

import (
	"context"
	"encoding/json"
	"strconv"
)

// GetInternalWorkGroupPage verifies the pagination envelope before a private
// task may be sent to a group. The caller must check every page and member.
func (z *ZaloOAAdapter) GetInternalWorkGroupPage(ctx context.Context, groupID string, offset, count int) (GMFGroupMembersData, error) {
	var page GMFGroupMembersData
	if z == nil || !zaloReconciliationID.MatchString(groupID) || offset < 0 || count < 1 || count > 50 {
		return page, ErrInternalWorkUnavailable
	}
	result, err := z.doRequestQueryParams(ctx, "GET", zaloAPIBaseV3+"/group/listmember", map[string]string{
		"group_id": groupID, "offset": strconv.Itoa(offset), "count": strconv.Itoa(count),
	})
	if err != nil || result["error"] != float64(0) {
		return page, ErrInternalWorkUnavailable
	}
	raw, err := json.Marshal(result["data"])
	if err != nil {
		return page, ErrInternalWorkUnavailable
	}
	var wire struct {
		Offset      *int             `json:"offset"`
		Count       *int             `json:"count"`
		Total       *int             `json:"total"`
		MemberCount *int             `json:"member_count"`
		Members     []GMFGroupMember `json:"members"`
	}
	if json.Unmarshal(raw, &wire) != nil || wire.Offset == nil || wire.Count == nil || wire.Total == nil || wire.MemberCount == nil ||
		wire.Members == nil || *wire.Offset != offset || *wire.Count != count || *wire.Total < 0 ||
		len(wire.Members) != *wire.MemberCount || len(wire.Members) > count || *wire.Total < offset+len(wire.Members) {
		return page, ErrInternalWorkUnavailable
	}
	return GMFGroupMembersData{Offset: *wire.Offset, Count: *wire.Count, Total: *wire.Total, MemberCount: *wire.MemberCount, Members: wire.Members}, nil
}
