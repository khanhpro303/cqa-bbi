package kiotviet

import (
	"context"
	"net/url"
	"sort"
	"strconv"
)

const (
	branchPageSize = 100
	maxBranchPages = 100
)

// Branch is the non-sensitive branch identity exposed to the CQA selector.
// Contact details returned by KiotViet are deliberately not represented here.
type Branch struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`
}

type branchResponse struct {
	RemovedIDs []int64 `json:"removedIds"`
	Total      *int    `json:"total"`
	Data       []struct {
		ID         int64  `json:"id"`
		Name       string `json:"branchName"`
		Code       string `json:"branchCode"`
		RetailerID int64  `json:"retailerId"`
	} `json:"data"`
}

// ListBranches returns all active branches belonging to the configured
// retailer. Pagination is bounded and fails closed when KiotViet returns an
// inconsistent result set, so a branch can never be assigned across retailers.
func (c *Client) ListBranches(ctx context.Context, credentials Credentials) ([]Branch, error) {
	if credentials.RetailerID <= 0 {
		return nil, ErrCredentials
	}

	branches := make(map[int64]Branch)
	removed := make(map[int64]struct{})
	offset := 0
	expectedTotal := -1
	for page := 0; page < maxBranchPages; page++ {
		query := url.Values{
			"pageSize":    {strconv.Itoa(branchPageSize)},
			"currentItem": {strconv.Itoa(offset)},
		}
		var response branchResponse
		if err := c.get(ctx, credentials, "/branches", query, &response); err != nil {
			return nil, err
		}
		if len(response.Data) > branchPageSize {
			return nil, ErrUnavailable
		}
		if response.Total != nil {
			if *response.Total < 0 || *response.Total > branchPageSize*maxBranchPages {
				return nil, ErrUnavailable
			}
			if expectedTotal < 0 {
				expectedTotal = *response.Total
			} else if expectedTotal != *response.Total {
				return nil, ErrUnavailable
			}
		}

		for _, id := range response.RemovedIDs {
			if id <= 0 {
				continue
			}
			removed[id] = struct{}{}
			delete(branches, id)
		}

		newRecords := 0
		for _, raw := range response.Data {
			if raw.ID <= 0 || raw.RetailerID != credentials.RetailerID {
				return nil, ErrScope
			}
			if _, isRemoved := removed[raw.ID]; isRemoved {
				continue
			}
			branch := Branch{ID: raw.ID, Name: safeField(raw.Name, 255), Code: safeField(raw.Code, 100)}
			if existing, duplicate := branches[raw.ID]; duplicate {
				if existing != branch {
					return nil, ErrUnavailable
				}
				continue
			}
			branches[raw.ID] = branch
			newRecords++
		}

		count := len(response.Data)
		if expectedTotal >= 0 && offset+count > expectedTotal {
			return nil, ErrUnavailable
		}
		offset += count
		if expectedTotal >= 0 && offset == expectedTotal {
			break
		}
		if count == 0 || (count > 0 && newRecords == 0) {
			if expectedTotal < 0 && count == 0 {
				break
			}
			return nil, ErrUnavailable
		}
		if expectedTotal < 0 && count < branchPageSize {
			break
		}
		if page == maxBranchPages-1 {
			return nil, ErrUnavailable
		}
	}

	result := make([]Branch, 0, len(branches))
	for _, branch := range branches {
		result = append(result, branch)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Name != result[j].Name {
			return result[i].Name < result[j].Name
		}
		if result[i].Code != result[j].Code {
			return result[i].Code < result[j].Code
		}
		return result[i].ID < result[j].ID
	})
	return result, nil
}
