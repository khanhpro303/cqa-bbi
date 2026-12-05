package kiotviet

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func response(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func fixtureClient(t *testing.T, transport roundTripFunc) *Client {
	t.Helper()
	client := NewClient()
	client.httpClient.Transport = transport
	client.now = func() time.Time { return time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC) }
	return client
}

var fixtureCredentials = Credentials{Retailer: "BBI", ClientID: "client-id", ClientSecret: "secret"}

func fixtureScopedCredentials() Credentials {
	credentials := fixtureCredentials
	credentials.RetailerID = 42
	return credentials
}

func TestVerifyAlwaysAuthenticatesFresh(t *testing.T) {
	var tokenCalls atomic.Int32
	client := fixtureClient(t, func(request *http.Request) (*http.Response, error) {
		switch request.URL.Host {
		case "id.kiotviet.vn":
			tokenCalls.Add(1)
			if request.Method != http.MethodPost || request.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
				t.Fatalf("bad token request: %s %s", request.Method, request.Header.Get("Content-Type"))
			}
			body, _ := io.ReadAll(request.Body)
			form, _ := url.ParseQuery(string(body))
			if form.Get("scopes") != "PublicApi.Access" || form.Get("grant_type") != "client_credentials" ||
				form.Get("client_id") != "client-id" || form.Get("client_secret") != "secret" {
				t.Fatalf("bad OAuth form: %v", form)
			}
			return response(http.StatusOK, `{"access_token":"access","expires_in":86400,"extra":"allowed"}`), nil
		case "public.kiotapi.com":
			if request.URL.Path != "/branches" || request.URL.Query().Get("pageSize") != "1" {
				t.Fatalf("bad verify URL: %s", request.URL)
			}
			if request.Header.Get("Authorization") != "Bearer access" || request.Header.Get("Retailer") != "BBI" {
				t.Fatalf("credentials missing from request")
			}
			return response(http.StatusOK, `{"data":[{"retailerId":42,"branchName":"Kho tổng"}]}`), nil
		default:
			t.Fatalf("unexpected host: %s", request.URL.Host)
			return nil, nil
		}
	})

	for range 2 {
		retailerID, err := client.Verify(context.Background(), fixtureCredentials)
		if err != nil || retailerID != 42 {
			t.Fatalf("Verify() = %d, %v", retailerID, err)
		}
	}
	if tokenCalls.Load() != 2 {
		t.Fatalf("token calls = %d, want 2", tokenCalls.Load())
	}
}

func TestReconcileListIsBranchScopedAndBounded(t *testing.T) {
	client := fixtureClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "id.kiotviet.vn" {
			return response(http.StatusOK, `{"access_token":"access","expires_in":3600}`), nil
		}
		query := request.URL.Query()
		if request.URL.Path != "/invoices" || query.Get("branchIds") != "701" || query.Has("customerIds") || query.Get("pageSize") != "50" ||
			query.Get("fromPurchaseDate") != "2026-11-28T00:00:00" || query.Get("toPurchaseDate") != "2026-12-04T23:59:59.9999999" ||
			query.Get("includePayment") != "true" {
			t.Fatalf("bad invoice query: %s", request.URL)
		}
		return response(http.StatusOK, `{"total":2,"data":[{"branchId":701,"retailerId":42,"code":"HD001","purchaseDate":"2026-12-03T10:00:00","status":1,"statusValue":"Hoàn thành","total":1200000,"totalPayment":1000000}]}`), nil
	})

	summary, err := client.Reconcile(context.Background(), fixtureScopedCredentials(), 701, ReconcileInput{})
	if err != nil {
		t.Fatal(err)
	}
	if summary.BranchID != 701 || summary.FromDate != "2026-11-28" || summary.ToDate != "2026-12-04" || !summary.Truncated || len(summary.Invoices) != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	invoice := summary.Invoices[0]
	if invoice.Code != "HD001" || invoice.Status != "1" || invoice.StatusValue != "Hoàn thành" ||
		invoice.Total == nil || *invoice.Total != 1200000 || invoice.TotalPayment == nil || *invoice.TotalPayment != 1000000 {
		t.Fatalf("unexpected invoice: %+v", invoice)
	}
}

func TestReconcileRejectsCrossBranchResponse(t *testing.T) {
	client := fixtureClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "id.kiotviet.vn" {
			return response(http.StatusOK, `{"access_token":"access","expires_in":3600}`), nil
		}
		return response(http.StatusOK, `{"total":1,"data":[{"branchId":702,"retailerId":42,"code":"HD002"}]}`), nil
	})

	_, err := client.Reconcile(context.Background(), fixtureScopedCredentials(), 701, ReconcileInput{})
	if !errors.Is(err, ErrScope) {
		t.Fatalf("error = %v, want ErrScope", err)
	}
}

func TestReconcileMarksFullPageTruncatedWhenTotalMissing(t *testing.T) {
	client := fixtureClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "id.kiotviet.vn" {
			return response(http.StatusOK, `{"access_token":"access","expires_in":3600}`), nil
		}
		invoices := make([]string, pageSize)
		for i := range invoices {
			invoices[i] = `{"branchId":701,"retailerId":42,"code":"HD001"}`
		}
		return response(http.StatusOK, `{"data":[`+strings.Join(invoices, ",")+`]}`), nil
	})

	summary, err := client.Reconcile(context.Background(), fixtureScopedCredentials(), 701, ReconcileInput{})
	if err != nil || !summary.Truncated || len(summary.Invoices) != pageSize {
		t.Fatalf("summary = %+v, error = %v", summary, err)
	}
}

func TestUnauthorizedDataRequestDiscardsOnlyUsedToken(t *testing.T) {
	var tokenCalls atomic.Int32
	var dataCalls atomic.Int32
	client := fixtureClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "id.kiotviet.vn" {
			call := tokenCalls.Add(1)
			return response(http.StatusOK, `{"access_token":"access-`+strconv.Itoa(int(call))+`","expires_in":3600}`), nil
		}
		if dataCalls.Add(1) == 1 {
			return response(http.StatusUnauthorized, `{"message":"revoked"}`), nil
		}
		if request.Header.Get("Authorization") != "Bearer access-2" {
			t.Fatalf("authorization = %q", request.Header.Get("Authorization"))
		}
		return response(http.StatusOK, `{"total":1,"data":[{"id":701,"retailerId":42,"branchName":"Hà Nội","branchCode":"HN"}]}`), nil
	})

	if _, err := client.ListBranches(context.Background(), fixtureScopedCredentials()); !errors.Is(err, ErrCredentials) {
		t.Fatalf("first error = %v", err)
	}
	if branches, err := client.ListBranches(context.Background(), fixtureScopedCredentials()); err != nil || len(branches) != 1 || branches[0].ID != 701 {
		t.Fatalf("second lookup = %+v, %v", branches, err)
	}
	if tokenCalls.Load() != 2 {
		t.Fatalf("token calls = %d, want 2", tokenCalls.Load())
	}
}

func TestReconcileExactInvoiceRequiresBranchRetailerAndCodeMatch(t *testing.T) {
	client := fixtureClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "id.kiotviet.vn" {
			return response(http.StatusOK, `{"access_token":"access","expires_in":3600}`), nil
		}
		if request.URL.Path != "/invoices/code/HD001" {
			t.Fatalf("path = %q", request.URL.Path)
		}
		return response(http.StatusOK, `{"branchId":701,"retailerId":42,"code":"HD001","purchaseDate":"2026-12-03","total":0,"totalPayment":0}`), nil
	})

	summary, err := client.Reconcile(context.Background(), fixtureScopedCredentials(), 701, ReconcileInput{InvoiceCode: "HD001"})
	if err != nil || len(summary.Invoices) != 1 || summary.Invoices[0].Total == nil || *summary.Invoices[0].Total != 0 {
		t.Fatalf("Reconcile() = %+v, %v", summary, err)
	}
}

func TestReconcileExactInvoiceScopesOptionalRetailerID(t *testing.T) {
	tests := []struct {
		name string
		body string
		want error
	}{
		{name: "retailer omitted", body: `{"branchId":701,"code":"HD001"}`},
		{name: "wrong branch", body: `{"branchId":702,"retailerId":42,"code":"HD001"}`, want: ErrScope},
		{name: "wrong retailer", body: `{"branchId":701,"retailerId":43,"code":"HD001"}`, want: ErrScope},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := fixtureClient(t, func(request *http.Request) (*http.Response, error) {
				if request.URL.Host == "id.kiotviet.vn" {
					return response(http.StatusOK, `{"access_token":"access","expires_in":3600}`), nil
				}
				return response(http.StatusOK, test.body), nil
			})
			_, err := client.Reconcile(context.Background(), fixtureScopedCredentials(), 701, ReconcileInput{InvoiceCode: "HD001"})
			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestReconcileValidatesDateRange(t *testing.T) {
	client := NewClient()
	tests := []ReconcileInput{
		{FromDate: "2026-12-10", ToDate: "2026-12-01"},
		{FromDate: "2026-10-01", ToDate: "2026-12-01"},
		{FromDate: "04-12-2026", ToDate: "2026-12-04"},
		{InvoiceCode: "HD1", FromDate: "2026-12-01"},
	}
	for _, input := range tests {
		_, err := client.Reconcile(context.Background(), fixtureScopedCredentials(), 1, input)
		if !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("input %+v error = %v, want ErrInvalidInput", input, err)
		}
	}
}

func TestClientSanitizesTransportAndUpstreamErrors(t *testing.T) {
	secret := "upstream leaked secret"
	client := fixtureClient(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "id.kiotviet.vn" {
			return response(http.StatusUnauthorized, `{"error_description":"`+secret+`"}`), nil
		}
		return nil, errors.New(secret)
	})

	_, err := client.Verify(context.Background(), fixtureCredentials)
	if !errors.Is(err, ErrCredentials) || strings.Contains(err.Error(), secret) {
		t.Fatalf("error = %v", err)
	}
}

func TestDecodeBoundedRejectsOversizedResponse(t *testing.T) {
	err := decodeBounded(strings.NewReader(strings.Repeat("x", responseLimit+1)), &struct{}{})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("error = %v, want ErrUnavailable", err)
	}
}
