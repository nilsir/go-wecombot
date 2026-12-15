package wecombot_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/nilsir/go-wecombot"
)

func TestUploadFile(t *testing.T) {
	const filename = `测试 "sample".bin`
	content := []byte{0, 1, 2, 3, 4, 255}
	calls := 0
	client := newClient(t, func(req *http.Request) (*http.Response, error) {
		calls++
		switch calls {
		case 1:
			query := req.URL.Query()
			if req.Method != http.MethodPost || req.URL.Scheme != "https" || req.URL.Host != "qyapi.weixin.qq.com" ||
				req.URL.Path != "/cgi-bin/webhook/upload_media" || len(query) != 2 ||
				query.Get("key") != "pretend-wecom-key" || query.Get("type") != "file" {
				t.Fatalf("unexpected upload request: %s %s", req.Method, req.URL)
			}
			media := readFilePart(t, req, filename, len(content))
			if got, err := io.ReadAll(media); err != nil || !bytes.Equal(got, content) {
				t.Fatalf("uploaded bytes = %v, error = %v", got, err)
			}
			return reply(200, `{"errcode":0,"type":"file","media_id":"fake-media-id"}`), nil
		case 2:
			if req.URL.Path != "/cgi-bin/webhook/send" || req.URL.Query().Has("type") {
				t.Fatalf("unexpected send request: %s", req.URL)
			}
			var body struct {
				Type string `json:"msgtype"`
				File struct {
					MediaID string `json:"media_id"`
				} `json:"file"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Type != "file" || body.File.MediaID != "fake-media-id" {
				t.Fatalf("send body = %+v, error = %v", body, err)
			}
			return reply(200, `{"errcode":0}`), nil
		default:
			t.Fatal("extra HTTP call")
			return nil, nil
		}
	})
	input := &trackedBody{Reader: bytes.NewReader(content)}
	id, err := client.UploadFile(context.Background(), filename, input)
	if err != nil || id != "fake-media-id" || calls != 1 || input.closed {
		t.Fatalf("UploadFile = %q, %v, requests = %d, input closed = %t", id, err, calls, input.closed)
	}
	if err := client.Send(context.Background(), wecombot.File{MediaID: id}); err != nil || calls != 2 {
		t.Fatalf("Send = %v, requests = %d", err, calls)
	}
}

func readFilePart(t *testing.T, req *http.Request, filename string, size int) io.Reader {
	t.Helper()
	mediaType, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		t.Fatalf("unexpected multipart header: %q, error = %v", req.Header.Get("Content-Type"), err)
	}
	form := multipart.NewReader(req.Body, params["boundary"])
	part, err := form.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	disposition, fields, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
	if err != nil || disposition != "form-data" || len(fields) != 3 ||
		fields["name"] != "media" || fields["filename"] != filename ||
		fields["filelength"] != strconv.Itoa(size) || part.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("unexpected media headers: %v, error = %v", part.Header, err)
	}
	return readerFunc(func(p []byte) (int, error) {
		n, err := part.Read(p)
		if err == io.EOF {
			if _, nextErr := form.NextPart(); nextErr != io.EOF {
				t.Fatalf("expected a single multipart part, got %v", nextErr)
			}
		}
		return n, err
	})
}

func TestUploadFileSize(t *testing.T) {
	const maxSize = 20 * 1024 * 1024
	for _, size := range []int{5, 6, maxSize, maxSize + 1, maxSize + 500} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			calls := 0
			client := newClient(t, func(req *http.Request) (*http.Response, error) {
				calls++
				n, err := io.Copy(io.Discard, readFilePart(t, req, "size.bin", size))
				if err != nil || n != int64(size) {
					t.Fatalf("read %d file bytes, error = %v, want %d", n, err, size)
				}
				return reply(200, `{"errcode":0,"media_id":"id"}`), nil
			})
			readBytes := 0
			data := readerFunc(func(p []byte) (int, error) {
				n := min(size-readBytes, len(p))
				if n == 0 {
					return 0, io.EOF
				}
				clear(p[:n])
				readBytes += n
				return n, nil
			})
			id, err := client.UploadFile(context.Background(), "size.bin", data)
			if size < 6 || size > maxSize {
				if id != "" || err == nil || calls != 0 {
					t.Fatalf("UploadFile = %q, %v, requests = %d, want validation error before a request", id, err, calls)
				}
			} else if id != "id" || err != nil || calls != 1 {
				t.Fatalf("UploadFile = %q, %v, requests = %d, want one successful request", id, err, calls)
			}
			if want := min(size, maxSize+1); readBytes != want {
				t.Fatalf("reader supplied %d bytes, want %d", readBytes, want)
			}
		})
	}
}

func TestUploadFileInvalidInput(t *testing.T) {
	client := newClient(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid upload reached network transport")
		return nil, nil
	})
	ctx := context.Background()
	for _, name := range []string{"", "\t ", ".", "..", "/absolute", "../relative", `dir\file`, "file\r\n", "file\x00", "file\u0085"} {
		t.Run(strconv.Quote(name), func(t *testing.T) {
			r := readerFunc(func([]byte) (int, error) {
				t.Fatal("reader called for invalid filename")
				return 0, io.EOF
			})
			if id, err := client.UploadFile(ctx, name, r); id != "" || err == nil {
				t.Fatalf("UploadFile = %q, %v, want invalid filename error", id, err)
			}
		})
	}
	for _, r := range []io.Reader{nil, (*strings.Reader)(nil)} {
		if id, err := client.UploadFile(ctx, "file.bin", r); id != "" || err == nil {
			t.Fatalf("UploadFile = %q, %v, want nil reader error", id, err)
		}
	}
	if id, err := client.UploadFile(ctx, "sensitive-filename", readerFunc(func(p []byte) (int, error) {
		return copy(p, "sensitive-content"), errors.New("sensitive-reader-error")
	})); id != "" || err == nil {
		t.Fatalf("UploadFile = %q, %v, want reader error", id, err)
	} else {
		assertNoSecrets(t, err, "sensitive-filename", "sensitive-content", "sensitive-reader-error")
	}
}

func TestUploadFileCancellation(t *testing.T) {
	client := newClient(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("canceled upload reached network transport")
		return nil, nil
	})
	for _, cancelBeforeRead := range []bool{true, false} {
		t.Run(strconv.FormatBool(cancelBeforeRead), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if cancelBeforeRead {
				cancel()
			}
			reads := 0
			id, err := client.UploadFile(ctx, "file.bin", readerFunc(func(p []byte) (int, error) {
				reads++
				cancel()
				return copy(p, "123456"), nil
			}))
			wantReads := 1
			if cancelBeforeRead {
				wantReads = 0
			}
			if id != "" || !errors.Is(err, context.Canceled) || reads != wantReads {
				t.Fatalf("UploadFile = %q, %v, reads = %d, want cancellation and %d reads", id, err, reads, wantReads)
			}
		})
	}
}

func TestUploadFileInvalidResponse(t *testing.T) {
	cases := map[string]string{
		"business error": `{"errcode":40001,"errmsg":"invalid credential","media_id":"ignore-id"}`,
		"missing ID":     `{"errcode":0}`,
		"null ID":        `{"errcode":0,"media_id":null}`,
		"empty ID":       `{"errcode":0,"media_id":""}`,
		"blank ID":       `{"errcode":0,"media_id":"  \t"}`,
		"numeric ID":     `{"errcode":0,"media_id":7}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			calls := 0
			client := newClient(t, func(*http.Request) (*http.Response, error) {
				calls++
				return reply(200, body), nil
			})
			id, err := client.UploadFile(context.Background(), "report.bin", strings.NewReader("123456"))
			if id != "" || err == nil || calls != 1 {
				t.Fatalf("UploadFile = %q, %v, requests = %d, want response error after one request", id, err, calls)
			}
			if name == "business error" {
				var apiErr *wecombot.APIError
				if !errors.As(err, &apiErr) || apiErr.Code != 40001 {
					t.Fatalf("UploadFile error = %v, want API error 40001", err)
				}
			}
		})
	}
}
