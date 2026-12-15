package wecombot_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nilsir/go-wecombot"
)

const webhook = "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=pretend-wecom-key"

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	return f(req)
}

func reply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func newClient(t *testing.T, transport roundTripFunc) *wecombot.Client {
	t.Helper()
	client, err := wecombot.New(webhook, wecombot.WithHTTPClient(&http.Client{Transport: transport}))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestNew(t *testing.T) {
	for _, link := range []string{webhook, strings.Replace(webhook, "pretend-wecom-key", "fake%20%2B%26%23%3D", 1)} {
		if _, err := wecombot.New(link); err != nil {
			t.Errorf("expected valid webhook: %v", err)
		}
	}

	cases := map[string]string{
		"protocol":         strings.Replace(webhook, "https", "http", 1),
		"host":             strings.Replace(webhook, "qyapi.weixin.qq.com", "qyapi.weixin.qq.com.example.test", 1),
		"port":             strings.Replace(webhook, "qyapi.weixin.qq.com", "qyapi.weixin.qq.com:443", 1),
		"credentials":      strings.Replace(webhook, "qyapi.weixin.qq.com", "user:secret@qyapi.weixin.qq.com", 1),
		"path":             strings.Replace(webhook, "/send", "/upload_media", 1),
		"escaped path":     strings.Replace(webhook, "/send", "/s%65nd", 1),
		"fragment":         webhook + "#secret",
		"empty fragment":   webhook + "#",
		"empty key":        strings.Replace(webhook, "pretend-wecom-key", "", 1),
		"missing key":      strings.Split(webhook, "?")[0],
		"blank key":        strings.Replace(webhook, "pretend-wecom-key", "%20+", 1),
		"duplicate key":    webhook + "&key=other",
		"unused parameter": webhook + "&next=other",
		"bad escape":       webhook + "%QQ",
	}
	for name, link := range cases {
		t.Run(name, func(t *testing.T) {
			client, err := wecombot.New(link)
			if client != nil || err == nil {
				t.Fatalf("New = %v, %v, want nil client and error", client, err)
			}
			assertNoSecrets(t, err, "pretend-wecom-key", link, "secret")
		})
	}

	for _, opt := range []wecombot.Option{nil, wecombot.WithHTTPClient(nil)} {
		if client, err := wecombot.New(webhook, opt); client != nil || err == nil {
			t.Fatalf("New with invalid option = %v, %v", client, err)
		}
	}
}

func assertNoSecrets(t *testing.T, err error, secrets ...string) {
	t.Helper()
	for current := err; current != nil; current = errors.Unwrap(current) {
		for _, representation := range []string{current.Error(), fmt.Sprintf("%+v", current), fmt.Sprintf("%#v", current)} {
			for _, secret := range secrets {
				if strings.Contains(representation, secret) {
					t.Fatal("error exposed sensitive data")
				}
			}
		}
	}
}

func TestResponse(t *testing.T) {
	const bodyLimit = 64 * 1024
	makeSizedBody := func(size int) string {
		return `{"errcode":0}` + strings.Repeat(" ", size-len(`{"errcode":0}`))
	}
	cases := []struct {
		name       string
		status     int
		body       string
		wantError  bool
		wantStatus int
		wantCode   int
	}{
		{name: "success", status: 200, body: `{"errcode":0}`},
		{name: "unknown field", status: 201, body: `{"errcode":0,"extra":{"any":true}}`},
		{name: "body limit", status: 200, body: makeSizedBody(bodyLimit)},
		{name: "too large", status: 200, body: makeSizedBody(bodyLimit + 1), wantError: true},
		{name: "business error", status: 200, body: `{"errcode":40001,"errmsg":"invalid credential"}`, wantError: true, wantCode: 40001},
		{name: "missing code", status: 200, body: `{"errmsg":"sensitive-response-body"}`, wantError: true},
		{name: "wrong-case code", status: 200, body: `{"ERRCODE":0}`, wantError: true},
		{name: "invalid UTF-8", status: 200, body: "{\"errcode\":0,\"extra\":\"\xff\"}", wantError: true},
		{name: "null code", status: 200, body: `{"errcode":null}`, wantError: true},
		{name: "null response", status: 200, body: `null`, wantError: true},
		{name: "string code", status: 200, body: `{"errcode":"0"}`, wantError: true},
		{name: "fractional code", status: 200, body: `{"errcode":0.0}`, wantError: true},
		{name: "array response", status: 200, body: `[{"errcode":0}]`, wantError: true},
		{name: "html", status: 200, body: `<html>sensitive-response-body</html>`, wantError: true},
		{name: "truncated", status: 200, body: `{"errcode":0`, wantError: true},
		{name: "trailing junk", status: 200, body: `{"errcode":0}sensitive-response-body`, wantError: true},
		{name: "trailing JSON", status: 200, body: `{"errcode":0}{}`, wantError: true},
		{name: "non-2xx", status: 503, body: `sensitive-response-body`, wantError: true, wantStatus: 503},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			body := &trackedBody{Reader: strings.NewReader(test.body)}
			calls := 0
			client := newClient(t, func(req *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: test.status, Body: body}, nil
			})
			err := client.Send(context.Background(), wecombot.Text{Content: "hello"})
			if (err != nil) != test.wantError || calls != 1 || !body.closed {
				t.Fatalf("error = %v, calls = %d, body closed = %t", err, calls, body.closed)
			}
			var httpErr *wecombot.HTTPError
			if got := errors.As(err, &httpErr); got != (test.wantStatus != 0) || got && httpErr.StatusCode != test.wantStatus {
				t.Fatalf("HTTP error = %v, want status %d", httpErr, test.wantStatus)
			}
			var apiErr *wecombot.APIError
			if got := errors.As(err, &apiErr); got != (test.wantCode != 0) || got && apiErr.Code != test.wantCode {
				t.Fatalf("API error = %v, want code %d", apiErr, test.wantCode)
			}
			assertNoSecrets(t, err, "sensitive-response-body", "invalid credential")
		})
	}
}

type trackedBody struct {
	io.Reader
	closed bool
}

func (b *trackedBody) Close() error {
	b.closed = true
	return nil
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(data []byte) (int, error) { return f(data) }

func TestResponseReadFailure(t *testing.T) {
	body := &trackedBody{Reader: readerFunc(func([]byte) (int, error) {
		return 0, errors.New("sensitive-response-body")
	})}
	client := newClient(t, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: body}, nil
	})
	err := client.Send(context.Background(), wecombot.Text{Content: "hello"})
	if err == nil || !body.closed {
		t.Fatalf("error = %v, body closed = %t", err, body.closed)
	}
	assertNoSecrets(t, err, "sensitive-response-body")
}

func TestRedirect(t *testing.T) {
	for _, test := range []struct {
		name     string
		status   int
		location string
		wantHTTP bool
	}{
		{"302", http.StatusFound, "https://example.test/other", true},
		{"307", http.StatusTemporaryRedirect, "https://example.test/other", true},
		{"malformed location", http.StatusFound, "https://%xy.example.test/secret-location", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			testRedirect(t, test.status, test.location, test.wantHTTP)
		})
	}
}

func testRedirect(t *testing.T, status int, location string, wantHTTP bool) {
	t.Helper()
	calls := 0
	redirected := false
	httpClient := &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls++
			res := reply(status, "secret-response")
			res.Header = http.Header{"Location": []string{location}}
			return res, nil
		}),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			redirected = true
			return nil
		},
	}
	client, err := wecombot.New(webhook, wecombot.WithHTTPClient(httpClient))
	if err != nil {
		t.Fatal(err)
	}
	err = client.Send(context.Background(), wecombot.Text{Content: "hello"})
	var httpErr *wecombot.HTTPError
	if err == nil || errors.As(err, &httpErr) != wantHTTP || wantHTTP && httpErr.StatusCode != status || calls != 1 || redirected {
		t.Fatalf("error = %v, calls = %d, original redirect hook called = %t", err, calls, redirected)
	}
	if err := httpClient.CheckRedirect(nil, nil); err != nil || !redirected {
		t.Fatal("original redirect hook was modified")
	}
	assertNoSecrets(t, err, "secret-response", "secret-location", "pretend-wecom-key", webhook)
}

func TestErrorRedaction(t *testing.T) {
	const key = "fake +&#="
	const requestContent = "sensitive-request-content"
	link := strings.Replace(webhook, "pretend-wecom-key", url.QueryEscape(key), 1)
	for name, returned := range map[string]string{
		"raw":             key,
		"query escaped":   url.QueryEscape(key),
		"path escaped":    url.PathEscape(key),
		"lowercase hex":   "fake%20%2b%26%23%3d",
		"partial escape":  "fake %2B%26%23=",
		"JSON escape":     `fake +\u0026#=`,
		"link":            link,
		"request content": requestContent,
		"request JSON":    `{"msgtype":"text","text":{"content":"` + requestContent + `"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			client, err := wecombot.New(link, wecombot.WithHTTPClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return reply(200, fmt.Sprintf(`{"errcode":40001,"errmsg":%q}`, "upstream echoed "+returned)), nil
			})}))
			if err != nil {
				t.Fatal(err)
			}
			err = client.Send(context.Background(), wecombot.Text{Content: requestContent})
			var apiErr *wecombot.APIError
			if !errors.As(err, &apiErr) || apiErr.Code != 40001 {
				t.Fatalf("wrong API error: %v", err)
			}
			assertNoSecrets(t, err, key, link, returned)
		})
	}

	client := newClient(t, func(req *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("transport exposed %s and %s", req.URL, requestContent)
	})
	err := client.Send(context.Background(), wecombot.Text{Content: requestContent})
	if err == nil {
		t.Fatal("expected transport error")
	}
	assertNoSecrets(t, err, webhook, "pretend-wecom-key", requestContent)
}

func TestContextErrors(t *testing.T) {
	calls := 0
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := newClient(t, func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("unexpected request")
	})
	if err := client.Send(ctx, wecombot.Text{Content: "hi"}); !errors.Is(err, context.Canceled) || calls != 0 {
		t.Fatalf("pre-canceled Send = %v, calls = %d", err, calls)
	}

	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	client = newClient(t, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(readerFunc(func(p []byte) (int, error) {
			cancel()
			return copy(p, `{"errcode":0}`), io.EOF
		}))}, nil
	})
	if err := client.Send(ctx, wecombot.Text{Content: "hi"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Send canceled during body read = %v", err)
	}

	httpClient := &http.Client{Timeout: 5 * time.Millisecond, Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, fmt.Errorf("%s: %w", req.URL, req.Context().Err())
	})}
	client, err := wecombot.New(webhook, wecombot.WithHTTPClient(httpClient))
	if err != nil {
		t.Fatal(err)
	}
	err = client.Send(context.Background(), wecombot.Text{Content: "hi"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("HTTP timeout = %v, want context.DeadlineExceeded", err)
	}
	assertNoSecrets(t, err, webhook, "pretend-wecom-key")
}

func TestConcurrentClient(t *testing.T) {
	type requestKey struct{}
	cancelCtx, cancel := context.WithCancel(context.WithValue(context.Background(), requestKey{}, "cancelled"))
	defer cancel()
	client := newClient(t, func(req *http.Request) (*http.Response, error) {
		id, ok := req.Context().Value(requestKey{}).(string)
		if !ok {
			return nil, errors.New("missing request identity")
		}
		if id == "cancelled" {
			cancel()
			return nil, req.Context().Err()
		}
		switch req.URL.Path {
		case "/cgi-bin/webhook/send":
			var msg struct{ Text wecombot.Text }
			if err := json.NewDecoder(req.Body).Decode(&msg); err != nil || msg.Text.Content != id {
				t.Errorf("send %q returned invalid request content %q", id, msg.Text.Content)
			}
			return reply(200, `{"errcode":0}`), nil
		case "/cgi-bin/webhook/upload_media":
			form, err := req.MultipartReader()
			if err != nil {
				return nil, err
			}
			part, err := form.NextPart()
			if err != nil {
				return nil, err
			}
			defer part.Close()
			data, err := io.ReadAll(part)
			if err != nil || part.FileName() != id+".txt" || string(data) != id {
				t.Errorf("upload %q returned invalid file %q with content %q", id, part.FileName(), data)
			}
			return reply(200, fmt.Sprintf(`{"errcode":0,"media_id":%q}`, "media-"+id)), nil
		default:
			return nil, errors.New("unexpected request path")
		}
	})

	const workers = 8
	start := make(chan struct{})
	results := make(chan error, workers+1)
	for i := 0; i < workers; i++ {
		id := fmt.Sprintf("concurrent-%d", i)
		go func() {
			<-start
			ctx := context.WithValue(context.Background(), requestKey{}, id)
			if err := client.Send(ctx, wecombot.Text{Content: id}); err != nil {
				results <- err
				return
			}
			mediaID, err := client.UploadFile(ctx, id+".txt", strings.NewReader(id))
			if err == nil && mediaID != "media-"+id {
				err = fmt.Errorf("upload for %s returned media ID %q", id, mediaID)
			}
			results <- err
		}()
	}
	go func() {
		<-start
		err := client.Send(cancelCtx, wecombot.Text{Content: "cancel this request"})
		if !errors.Is(err, context.Canceled) {
			results <- fmt.Errorf("expected cancellation, got %v", err)
			return
		}
		results <- nil
	}()
	close(start)
	for i := 0; i < workers+1; i++ {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
}
