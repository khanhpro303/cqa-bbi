package kiotviet

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"testing"
)

func TestListBranchesPaginatesByRealOffsetAndOmitsSensitiveFields(t *testing.T) {
	client := fixtureClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "id.kiotviet.vn" {
			return response(http.StatusOK, `{"access_token":"access","expires_in":3600}`), nil
		}
		query := request.URL.Query()
		if query.Get("pageSize") != "100" {
			t.Fatalf("pageSize = %q", query.Get("pageSize"))
		}
		switch query.Get("currentItem") {
		case "0":
			return response(http.StatusOK, `{"total":3,"pageSize":100,"data":[{"id":701,"retailerId":42,"branchName":"Hà Nội","branchCode":"HN","contactNumber":"0900000000","email":"secret@example.com"},{"id":702,"retailerId":42,"branchName":"Đà Nẵng","branchCode":"DN","address":"private"}]}`), nil
		case "2":
			return response(http.StatusOK, `{"total":3,"pageSize":100,"data":[{"id":703,"retailerId":42,"branchName":"Sài Gòn","branchCode":"SG"}]}`), nil
		default:
			t.Fatalf("unexpected currentItem: %s", query.Get("currentItem"))
			return nil, nil
		}
	})

	branches, err := client.ListBranches(context.Background(), fixtureScopedCredentials())
	if err != nil {
		t.Fatal(err)
	}
	if len(branches) != 3 || branches[0].ID != 701 || branches[1].ID != 703 || branches[2].ID != 702 {
		t.Fatalf("branches = %+v", branches)
	}
	encoded, err := json.Marshal(branches)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != `[{"id":701,"name":"Hà Nội","code":"HN"},{"id":703,"name":"Sài Gòn","code":"SG"},{"id":702,"name":"Đà Nẵng","code":"DN"}]` {
		t.Fatalf("unsafe or unexpected JSON: %s", encoded)
	}
}

func TestListBranchesRemovesIDsReportedOnLaterPage(t *testing.T) {
	client := fixtureClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "id.kiotviet.vn" {
			return response(http.StatusOK, `{"access_token":"access","expires_in":3600}`), nil
		}
		offset, _ := strconv.Atoi(request.URL.Query().Get("currentItem"))
		if offset == 0 {
			return response(http.StatusOK, `{"total":2,"data":[{"id":701,"retailerId":42,"branchName":"Old","branchCode":"OLD"}]}`), nil
		}
		return response(http.StatusOK, `{"total":2,"removedIds":[701,-1,0],"data":[{"id":702,"retailerId":42,"branchName":"Current","branchCode":"NEW"}]}`), nil
	})

	branches, err := client.ListBranches(context.Background(), fixtureScopedCredentials())
	if err != nil || len(branches) != 1 || branches[0].ID != 702 {
		t.Fatalf("ListBranches() = %+v, %v", branches, err)
	}
}

func TestListBranchesRejectsCrossRetailerAndInconsistentPagination(t *testing.T) {
	t.Run("cross retailer", func(t *testing.T) {
		client := fixtureClient(t, func(request *http.Request) (*http.Response, error) {
			if request.URL.Host == "id.kiotviet.vn" {
				return response(http.StatusOK, `{"access_token":"access","expires_in":3600}`), nil
			}
			return response(http.StatusOK, `{"total":1,"data":[{"id":701,"retailerId":43,"branchName":"Foreign"}]}`), nil
		})
		_, err := client.ListBranches(context.Background(), fixtureScopedCredentials())
		if !errors.Is(err, ErrScope) {
			t.Fatalf("error = %v, want ErrScope", err)
		}
	})

	t.Run("total changes", func(t *testing.T) {
		client := fixtureClient(t, func(request *http.Request) (*http.Response, error) {
			if request.URL.Host == "id.kiotviet.vn" {
				return response(http.StatusOK, `{"access_token":"access","expires_in":3600}`), nil
			}
			if request.URL.Query().Get("currentItem") == "0" {
				return response(http.StatusOK, `{"total":2,"data":[{"id":701,"retailerId":42,"branchName":"One"}]}`), nil
			}
			return response(http.StatusOK, `{"total":3,"data":[{"id":702,"retailerId":42,"branchName":"Two"}]}`), nil
		})
		_, err := client.ListBranches(context.Background(), fixtureScopedCredentials())
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("error = %v, want ErrUnavailable", err)
		}
	})
}

func TestBranchOperationsRequirePositiveRetailerID(t *testing.T) {
	if _, err := NewClient().ListBranches(context.Background(), fixtureCredentials); !errors.Is(err, ErrCredentials) {
		t.Fatalf("ListBranches error = %v", err)
	}
	if _, err := NewClient().Reconcile(context.Background(), fixtureCredentials, 701, ReconcileInput{}); !errors.Is(err, ErrCredentials) {
		t.Fatalf("Reconcile error = %v", err)
	}
}
