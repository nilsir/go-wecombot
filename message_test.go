package wecombot_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/nilsir/go-wecombot"
)

func TestSend(t *testing.T) {
	text := wecombot.Text{
		Content:             "进度 <@user>",
		MentionedList:       []string{"user", "@all"},
		MentionedMobileList: []string{"10000"},
	}
	markdown := wecombot.Markdown{Content: "**进度** <@user>"}
	markdownV2 := wecombot.MarkdownV2{Content: "**进度** <@user>"}
	png := wecombot.Image{Data: []byte("\x89PNG\r\n\x1a\n")}
	jpeg := wecombot.Image{Data: []byte{0xff, 0xd8, 0xff, 0xe0}}
	file := wecombot.File{MediaID: " fake-media-id "}
	cases := []struct {
		name    string
		msg     wecombot.Message
		pointer wecombot.Message
		body    string
	}{
		{"text mentions", text, &text, `{"msgtype":"text","text":{"content":"进度 <@user>","mentioned_list":["user","@all"],"mentioned_mobile_list":["10000"]}}`},
		{"text without mentions", wecombot.Text{Content: "hello"}, nil, `{"msgtype":"text","text":{"content":"hello"}}`},
		{"markdown", markdown, &markdown, `{"msgtype":"markdown","markdown":{"content":"**进度** <@user>"}}`},
		{"markdown v2", markdownV2, &markdownV2, `{"msgtype":"markdown_v2","markdown_v2":{"content":"**进度** <@user>"}}`},
		{"image png", png, &png, `{"msgtype":"image","image":{"base64":"iVBORw0KGgo=","md5":"e9dd2797018cad79186e03e8c5aec8dc"}}`},
		{"image jpeg", jpeg, &jpeg, `{"msgtype":"image","image":{"base64":"/9j/4A==","md5":"d03d864b7f43db9ce34df5f720509d0e"}}`},
		{"file", file, &file, `{"msgtype":"file","file":{"media_id":" fake-media-id "}}`},
	}
	type contextKey struct{}
	ctx := context.WithValue(context.Background(), contextKey{}, "caller value")
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var want any
			if err := json.Unmarshal([]byte(test.body), &want); err != nil {
				t.Fatal(err)
			}
			calls := 0
			client := newClient(t, func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != http.MethodPost || req.URL.String() != webhook || req.Header.Get("Content-Type") != "application/json" {
					t.Errorf("unexpected send request: %s %s with content type %q", req.Method, req.URL, req.Header.Get("Content-Type"))
				}
				if got := req.Context().Value(contextKey{}); got != "caller value" {
					t.Errorf("request context value = %v", got)
				}
				var got any
				if err := json.NewDecoder(req.Body).Decode(&got); err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("JSON = %#v, error = %v, want %#v", got, err, want)
				}
				return reply(http.StatusOK, `{"errcode":0}`), nil
			})
			if err := client.Send(ctx, test.msg); err != nil || calls != 1 {
				t.Fatalf("value Send error = %v, calls = %d", err, calls)
			}
			if test.pointer != nil {
				if err := client.Send(ctx, test.pointer); err != nil || calls != 2 {
					t.Fatalf("pointer Send error = %v, calls = %d", err, calls)
				}
			}
		})
	}
}

func TestWebhookKeyRequests(t *testing.T) {
	const key = "fake +&=#?% and literal %2B"
	const sendPath = "/cgi-bin/webhook/send"
	const uploadPath = "/cgi-bin/webhook/upload_media"
	var paths []string
	client, err := wecombot.New(" \t"+key+"\r\n ", wecombot.WithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			paths = append(paths, req.URL.Path)
			if req.Method != http.MethodPost || req.URL.Scheme != "https" || req.URL.Host != "qyapi.weixin.qq.com" {
				t.Error("unexpected webhook request endpoint")
			}
			query := req.URL.Query()
			if len(query["key"]) != 1 || query.Get("key") != key {
				t.Error("request did not preserve the trimmed key as a single query value")
			}
			if req.URL.Path == uploadPath {
				if len(query) != 2 || len(query["type"]) != 1 || query.Get("type") != "file" {
					t.Error("upload query should add only type=file")
				}
				return reply(200, `{"errcode":0,"media_id":"fake-id"}`), nil
			}
			if len(query) != 1 {
				t.Error("send query should contain only the key")
			}
			return reply(200, `{"errcode":0}`), nil
		}),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Send(context.Background(), wecombot.Text{Content: "hello"}); err != nil {
		t.Fatal(err)
	}
	mediaID, err := client.UploadFile(context.Background(), "file.txt", strings.NewReader("sample"))
	if err != nil || mediaID != "fake-id" {
		t.Fatalf("UploadFile = %q, %v", mediaID, err)
	}
	if want := []string{sendPath, uploadPath}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("request paths = %v, want %v", paths, want)
	}
}

func TestSendContentBounds(t *testing.T) {
	for _, message := range []struct {
		name  string
		limit int
		make  func(string) wecombot.Message
	}{
		{"text", 2048, func(content string) wecombot.Message { return wecombot.Text{Content: content} }},
		{"markdown", 4096, func(content string) wecombot.Message { return wecombot.Markdown{Content: content} }},
		{"markdown_v2", 4096, func(content string) wecombot.Message { return wecombot.MarkdownV2{Content: content} }},
	} {
		t.Run(message.name, func(t *testing.T) {
			exact := strings.Repeat("界", message.limit/3) + strings.Repeat("a", message.limit%3)
			for _, test := range []struct {
				name    string
				content string
				valid   bool
			}{
				{"empty", "", false},
				{"invalid UTF-8", "ok\xff", false},
				{"limit", exact, true},
				{"limit plus one", exact + "a", false},
			} {
				t.Run(test.name, func(t *testing.T) {
					calls := 0
					client := newClient(t, func(req *http.Request) (*http.Response, error) {
						calls++
						var got map[string]json.RawMessage
						if err := json.NewDecoder(req.Body).Decode(&got); err != nil {
							t.Error(err)
						}
						var payload struct{ Content string }
						if err := json.Unmarshal(got[message.name], &payload); err != nil || payload.Content != test.content {
							t.Error("content was not transmitted intact")
						}
						return reply(200, `{"errcode":0}`), nil
					})
					err := client.Send(context.Background(), message.make(test.content))
					if (err == nil) != test.valid || (calls == 1) != test.valid {
						t.Fatalf("valid = %t, error = %v, calls = %d", test.valid, err, calls)
					}
				})
			}
		})
	}
}

func TestSendInvalidMessages(t *testing.T) {
	type embeddedText struct{ wecombot.Text }
	for _, test := range []struct {
		name string
		msg  wecombot.Message
	}{
		{"nil interface", nil},
		{"nil text", (*wecombot.Text)(nil)},
		{"nil markdown", (*wecombot.Markdown)(nil)},
		{"nil markdown v2", (*wecombot.MarkdownV2)(nil)},
		{"nil image", (*wecombot.Image)(nil)},
		{"nil file", (*wecombot.File)(nil)},
		{"embedded text", embeddedText{wecombot.Text{Content: "hello"}}},
		{"empty image", wecombot.Image{}},
		{"bad image signature", wecombot.Image{Data: []byte("GIF89a")}},
		{"blank media ID", wecombot.File{MediaID: " \t\n"}},
		{"empty media ID", wecombot.File{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := newClient(t, func(*http.Request) (*http.Response, error) {
				t.Error("invalid input issued an HTTP request")
				return reply(200, `{"errcode":0}`), nil
			})
			if err := client.Send(context.Background(), test.msg); err == nil {
				t.Fatal("invalid input returned success")
			}
		})
	}
}

func TestSendImageBounds(t *testing.T) {
	const limit = 2 * 1024 * 1024
	image := make([]byte, limit+1)
	copy(image, "\x89PNG\r\n\x1a\n")
	calls := 0
	client := newClient(t, func(req *http.Request) (*http.Response, error) {
		calls++
		if _, err := io.Copy(io.Discard, req.Body); err != nil {
			t.Error(err)
		}
		return reply(200, `{"errcode":0}`), nil
	})
	if err := client.Send(context.Background(), wecombot.Image{Data: image[:limit]}); err != nil || calls != 1 {
		t.Fatalf("at limit: error = %v, calls = %d", err, calls)
	}
	if err := client.Send(context.Background(), wecombot.Image{Data: image}); err == nil || calls != 1 {
		t.Fatalf("over limit: error = %v, calls = %d", err, calls)
	}
}
