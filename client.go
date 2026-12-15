// Package wecombot sends messages through a WeCom group robot webhook.
package wecombot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	webhookHost    = "qyapi.weixin.qq.com"
	sendPath       = "/cgi-bin/webhook/send"
	uploadPath     = "/cgi-bin/webhook/upload_media"
	responseLimit  = 64 * 1024
	defaultTimeout = 10 * time.Second
)

// Client sends messages through one robot. Clients created with New can be
// reused concurrently.
type Client struct {
	httpClient *http.Client
	sendURL    string
	uploadURL  string
}

type clientOptions struct {
	httpClient *http.Client
}

// Option configures a new Client.
type Option func(*clientOptions) error

// WithHTTPClient uses the supplied client's settings, with redirects disabled.
// The original client is left untouched. Its transport and cookie jar are shared.
func WithHTTPClient(client *http.Client) Option {
	return func(opts *clientOptions) error {
		if client == nil {
			return errors.New("wecombot: nil HTTP client")
		}
		opts.httpClient = client
		return nil
	}
}

// New binds a Client to a complete official WeCom group robot webhook URL.
func New(webhookURL string, opts ...Option) (*Client, error) {
	invalidURL := errors.New("wecombot: invalid robot webhook URL")
	parsed, err := url.Parse(webhookURL)
	if err != nil || parsed.Scheme != "https" || !strings.EqualFold(parsed.Host, webhookHost) ||
		parsed.EscapedPath() != sendPath || parsed.User != nil || strings.Contains(webhookURL, "#") {
		return nil, invalidURL
	}
	query, err := url.ParseQuery(parsed.RawQuery)
	if err != nil || len(query) != 1 || len(query["key"]) != 1 || strings.Contains(parsed.RawQuery, "&") {
		return nil, invalidURL
	}
	key := query.Get("key")
	if strings.TrimSpace(key) == "" {
		return nil, invalidURL
	}

	config := clientOptions{httpClient: &http.Client{Timeout: defaultTimeout}}
	for _, opt := range opts {
		if opt == nil {
			return nil, errors.New("wecombot: nil client option")
		}
		if err := opt(&config); err != nil {
			return nil, err
		}
	}
	httpClient := *config.httpClient
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	endpoint := url.URL{Scheme: "https", Host: webhookHost, Path: sendPath, RawQuery: query.Encode()}
	sendURL := endpoint.String()
	query.Set("type", "file")
	endpoint.Path = uploadPath
	endpoint.RawQuery = query.Encode()
	return &Client{httpClient: &httpClient, sendURL: sendURL, uploadURL: endpoint.String()}, nil
}

// Send synchronously sends one typed message to the configured robot.
func (c *Client) Send(ctx context.Context, msg Message) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	body, err := encodeMessage(msg)
	if err != nil {
		return err
	}
	_, err = c.post(ctx, c.sendURL, "application/json", body)
	return err
}

type robotResponse struct {
	MediaID json.RawMessage
}

func (c *Client) post(ctx context.Context, endpoint, contentType string, body []byte) (robotResponse, error) {
	if err := checkContext(ctx); err != nil {
		return robotResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return robotResponse{}, errors.New("wecombot: could not build request")
	}
	req.Header.Set("Content-Type", contentType)
	// The POST must never be replayable, even if a connection fails before writing.
	req.GetBody = nil

	res, err := c.httpClient.Do(req)
	if err != nil {
		return robotResponse{}, operationError(ctx, err, "wecombot: request failed")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return robotResponse{}, &HTTPError{StatusCode: res.StatusCode}
	}

	data, err := io.ReadAll(io.LimitReader(res.Body, responseLimit+1))
	if err != nil {
		return robotResponse{}, operationError(ctx, err, "wecombot: could not read response")
	}
	if err := checkContext(ctx); err != nil {
		return robotResponse{}, err
	}
	if len(data) > responseLimit {
		return robotResponse{}, errors.New("wecombot: response exceeds 64 KiB")
	}
	var fields map[string]json.RawMessage
	if !utf8.Valid(data) || json.Unmarshal(data, &fields) != nil {
		return robotResponse{}, errors.New("wecombot: invalid robot response")
	}
	var code *int
	if json.Unmarshal(fields["errcode"], &code) != nil || code == nil {
		return robotResponse{}, errors.New("wecombot: invalid robot response")
	}
	if *code != 0 {
		return robotResponse{}, &APIError{Code: *code}
	}
	return robotResponse{MediaID: fields["media_id"]}, nil
}

func checkContext(ctx context.Context) error {
	if ctx == nil {
		return errors.New("wecombot: nil context")
	}
	return ctx.Err()
}

func operationError(ctx context.Context, err error, message string) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		return context.DeadlineExceeded
	}
	return errors.New(message)
}
