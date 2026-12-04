package zau

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/cristalhq/jwt/v5"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

var (
	ErrMissingEnv    = errors.New("missing environment variables")
	ErrRequestFailed = errors.New("request failed")
)

const (
	requestTimeout        = 30 * time.Second
	responseHeaderTimeout = 10 * time.Second
	idleConnTimeout       = 30 * time.Second
	maxIdleConnsPerHost   = 10
)

type Client struct {
	baseURL string
	apiKey  string
	hc      *http.Client
}

func NewClient(baseURL, apiKey string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout:   requestTimeout,
			Transport: otelhttp.NewTransport(defaultTransport()),
		}
	}

	return &Client{
		baseURL: strings.TrimSpace(baseURL),
		apiKey:  strings.TrimSpace(apiKey),
		hc:      httpClient,
	}
}

func defaultTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = responseHeaderTimeout
	transport.IdleConnTimeout = idleConnTimeout
	transport.MaxIdleConnsPerHost = maxIdleConnsPerHost

	return transport
}

func (c *Client) SetHomeController(
	ctx context.Context,
	cid int,
	member bool,
	joinDate time.Time,
) error {
	return c.sendData(
		ctx,
		http.MethodPatch,
		fmt.Sprintf("/controller/%d/member", cid),
		MemberControllerPayload{
			JoinDate: joinDate,
			IsMember: member,
		},
	)
}

func (c *Client) SetVisitingController(
	ctx context.Context,
	cid int,
	visiting bool,
	homeFacility string,
) error {
	return c.sendData(
		ctx,
		http.MethodPatch,
		fmt.Sprintf("/controller/%d/visit", cid),
		VisitControllerPayload{
			HomeFacility: homeFacility,
			IsVisitor:    visiting,
		},
	)
}

func (c *Client) SetRating(ctx context.Context, cid int, rating int) error {
	return c.sendData(
		ctx,
		http.MethodPatch,
		fmt.Sprintf("/controller/%d/rating", cid),
		RatingControllerPayload{
			Rating: rating,
		},
	)
}

func (c *Client) SetCoreDetails(
	ctx context.Context,
	cid int,
	fname string,
	lname string,
	email string,
	allowEmails bool,
	namePrivacy bool,
) error {
	return c.sendData(
		ctx,
		http.MethodPatch,
		fmt.Sprintf("/controller/%d", cid),
		PatchControllerPayload{
			FName:            fname,
			LName:            lname,
			Email:            email,
			UseNamePrivacy:   namePrivacy,
			BroadcastOptedIn: allowEmails,
		},
	)
}

func (c *Client) SetRoles(ctx context.Context, cid int, roles []string) error {
	return c.sendData(
		ctx,
		http.MethodPut,
		fmt.Sprintf("/controller/%d/roles", cid),
		RolesControllerPayload{
			Roles: roles,
		},
	)
}

func (c *Client) CreateUser(
	ctx context.Context,
	cid int,
	fname string,
	lname string,
	email string,
	allowEmails bool,
	namePrivacy bool,
	rating int,
	homeFacility string,
	member bool,
	visiting bool,
	joinDate time.Time,
	roles []string,
) error {
	return c.sendData(
		ctx,
		http.MethodPost,
		fmt.Sprintf("/controller/%d", cid),
		PostControllerPayload{
			CID:              cid,
			FName:            fname,
			LName:            lname,
			Email:            email,
			UseNamePrivacy:   namePrivacy,
			BroadcastOptedIn: allowEmails,
			Rating:           rating,
			HomeFacility:     homeFacility,
			IsMember:         member,
			IsVisitor:        visiting,
			JoinDate:         joinDate,
			RoleCodes:        roles,
		},
	)
}

func (c *Client) RemoveCerts(ctx context.Context, cid int) error {
	return c.sendData(
		ctx,
		http.MethodPatch,
		fmt.Sprintf("/controller/%d/remove-cert", cid),
		nil,
	)
}

func (c *Client) FetchRoster(ctx context.Context) (Roster, error) {
	req, err := c.newZauAuthRequest(ctx, http.MethodGet, "/user", nil)
	if err != nil {
		return Roster{}, err
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return Roster{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return Roster{}, fmt.Errorf("status %s: %w", resp.Status, ErrRequestFailed)
	}

	var zauData Roster

	err = json.NewDecoder(resp.Body).Decode(&zauData)
	if err != nil {
		return Roster{}, err
	}

	return zauData, nil
}

func (c *Client) FetchRoles(ctx context.Context) ([]string, error) {
	req, err := c.newZauAuthRequest(ctx, http.MethodGet, "/controller/role", nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %s: %w", resp.Status, ErrRequestFailed)
	}

	var zauData []Role

	err = json.NewDecoder(resp.Body).Decode(&zauData)
	if err != nil {
		return nil, err
	}

	availableRoles := make([]string, 0, len(zauData))
	for _, role := range zauData {
		availableRoles = append(availableRoles, role.Code)
	}

	return availableRoles, nil
}

func (c *Client) sendData(ctx context.Context, method, path string, data any) error {
	var payload []byte

	var err error

	if data == nil {
		payload = []byte("{}")
	} else {
		payload, err = json.Marshal(data)
		if err != nil {
			return err
		}
	}

	bodyReader := bytes.NewReader(payload)

	req, err := c.newZauAuthRequest(ctx, method, path, bodyReader)
	if err != nil {
		return err
	}

	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}

	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		responseBody, _ := io.ReadAll(resp.Body)

		return fmt.Errorf("status %s: %s: %w", resp.Status, responseBody, ErrRequestFailed)
	}

	return nil
}

func (c *Client) newZauAuthRequest(
	ctx context.Context,
	method, path string,
	body io.Reader,
) (*http.Request, error) {
	if c.baseURL == "" {
		return nil, ErrMissingEnv
	}

	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, fmt.Errorf("error creating request: %w", err)
	}

	token, err := c.generateJWT()
	if err != nil {
		return nil, fmt.Errorf("generate jwt: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+token)

	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "roster-sync/1.0")
	req.Header.Set("Content-Type", "application/json")

	return req, nil
}

func (c *Client) generateJWT() (string, error) {
	signer, err := jwt.NewSignerHS(jwt.HS256, []byte(c.apiKey))
	if err != nil {
		return "", fmt.Errorf("create signer: %w", err)
	}

	now := time.Now()

	claims := &jwt.RegisteredClaims{
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(30 * time.Second)),
		Subject:   "roster-sync",
	}

	token, err := jwt.NewBuilder(signer).Build(claims)
	if err != nil {
		return "", fmt.Errorf("build token: %w", err)
	}

	return token.String(), nil
}
