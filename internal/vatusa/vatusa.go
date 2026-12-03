package vatusa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

var (
	ErrMissingEnv    = errors.New("missing environment variables")
	ErrInvalidStatus = errors.New("invalid status code returned")
)

const (
	// VATUSA only accepts the API key as a query parameter, so it has to be in
	// the URL. The instrumented URL carries a placeholder and the real key
	// travels in this header until apiKeyTransport restores it on the wire.
	internalParamHeader = "X-Roster-Sync-Internal-Param"
	redactedValue       = "REDACTED"
)

type apiKeyTransport struct {
	next http.RoundTripper
}

func (t apiKeyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	apiKey := req.Header.Get(internalParamHeader)
	if apiKey == "" {
		return t.next.RoundTrip(req)
	}

	wireReq := req.Clone(req.Context())

	query := wireReq.URL.Query()
	query.Set("apikey", apiKey)
	wireReq.URL.RawQuery = query.Encode()
	wireReq.Header.Del(internalParamHeader)

	return t.next.RoundTrip(wireReq)
}

type Client struct {
	url    string
	apiKey string
	hc     *http.Client
}

func NewClient(url, apiKey string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout: 30 * time.Second,
			Transport: otelhttp.NewTransport(apiKeyTransport{
				next: http.DefaultTransport,
			}),
		}
	}

	return &Client{
		url:    url,
		apiKey: apiKey,
		hc:     httpClient,
	}
}

func (c *Client) FetchRoster(ctx context.Context) ([]Controller, error) {
	req, err := c.newVatusaRequest(ctx, http.MethodGet, "/facility/ZAU/roster/both")
	if err != nil {
		return nil, err
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("%w: %s", ErrInvalidStatus, resp.Status)

		return nil, err
	}

	var vatusaData Roster

	err = json.NewDecoder(resp.Body).Decode(&vatusaData)
	if err != nil {
		return nil, err
	}

	return vatusaData.Data, nil
}

func (c *Client) FetchACE(ctx context.Context) ([]int, error) {
	req, err := c.newVatusaRequest(ctx, http.MethodGet, "/user/roles/ZHQ/ACE")
	if err != nil {
		return nil, err
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("%w: %s", ErrInvalidStatus, resp.Status)

		return nil, err
	}

	var aceData ACERoster

	err = json.NewDecoder(resp.Body).Decode(&aceData)
	if err != nil {
		return nil, err
	}

	cids := make([]int, 0, len(aceData.Data))
	for _, member := range aceData.Data {
		cids = append(cids, member.CID)
	}

	return cids, nil
}

func (c *Client) FetchFacilityInfo(ctx context.Context) (*FacilityInfo, error) {
	req, err := c.newVatusaRequest(ctx, http.MethodGet, "/facility/ZAU")
	if err != nil {
		return nil, err
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("%w: %s", ErrInvalidStatus, resp.Status)

		return nil, err
	}

	var facilityData Facility

	err = json.NewDecoder(resp.Body).Decode(&facilityData)
	if err != nil {
		return nil, err
	}

	return &facilityData.Data.Facility.Info, nil
}

func (c *Client) newVatusaRequest(ctx context.Context, method, path string) (*http.Request, error) {
	if c.apiKey == "" || c.url == "" {
		return nil, ErrMissingEnv
	}

	req, err := http.NewRequestWithContext(
		ctx,
		method,
		c.url+path,
		nil,
	)
	if err != nil {
		return nil, err
	}

	query := url.Values{}
	query.Set("apikey", redactedValue)
	query.Set("t", strconv.FormatInt(time.Now().UnixMilli(), 10))

	req.URL.RawQuery = query.Encode()

	req.Header.Set(internalParamHeader, c.apiKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "zau-roster-sync/1.0")

	return req, nil
}

func (ct *CertSyncDate) UnmarshalJSON(byteSlice []byte) error {
	// The JSON data byte array is a quoted string, e.g., "2025-12-08 03:23:09"
	// We unmarshal it into a regular string variable.
	if string(byteSlice) == "null" {
		return nil
	}

	stringTime := string(bytes.Trim(byteSlice, "\""))

	timeTime, err := time.Parse("2006-01-02 15:04:05", stringTime)
	if err != nil {
		return err
	}

	*ct = CertSyncDate(timeTime)

	return nil
}
