package wecombot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/textproto"
	"strings"
	"unicode"
)

const (
	minUploadBytes = 6
	maxUploadBytes = 20 * 1024 * 1024
)

// UploadFile uploads a file for this robot and returns its media ID. The caller
// owns data and is responsible for closing it if needed.
func (c *Client) UploadFile(ctx context.Context, filename string, data io.Reader) (string, error) {
	if err := checkContext(ctx); err != nil {
		return "", err
	}
	if strings.TrimSpace(filename) == "" || filename == "." || filename == ".." ||
		strings.ContainsAny(filename, "/\\") || strings.ContainsFunc(filename, unicode.IsControl) {
		return "", errors.New("wecombot: invalid upload filename")
	}
	if isNil(data) {
		return "", errors.New("wecombot: missing upload reader")
	}

	content, err := io.ReadAll(io.LimitReader(uploadReader{ctx: ctx, data: data}, maxUploadBytes+1))
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	switch {
	case err != nil:
		return "", operationError(ctx, err, "wecombot: could not read upload")
	case len(content) < minUploadBytes:
		return "", errors.New("wecombot: upload requires at least 6 bytes")
	case len(content) > maxUploadBytes:
		return "", errors.New("wecombot: upload exceeds 20 MiB")
	}

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	headers := make(textproto.MIMEHeader)
	// The filename has no path separators or control characters. Escape the
	// remaining special character for a quoted multipart parameter.
	quotedFilename := strings.ReplaceAll(filename, `"`, `\"`)
	headers.Set("Content-Disposition", fmt.Sprintf(`form-data; name="media"; filename="%s"; filelength=%d`, quotedFilename, len(content)))
	headers.Set("Content-Type", "application/octet-stream")
	part, err := form.CreatePart(headers)
	if err != nil {
		return "", errors.New("wecombot: could not create upload part")
	}
	if _, err := part.Write(content); err != nil {
		return "", errors.New("wecombot: could not write upload part")
	}
	if err := form.Close(); err != nil {
		return "", errors.New("wecombot: could not complete upload form")
	}
	response, err := c.post(ctx, c.uploadURL, form.FormDataContentType(), body.Bytes())
	if err != nil {
		return "", err
	}
	var mediaID string
	if err := json.Unmarshal(response.MediaID, &mediaID); err != nil || strings.TrimSpace(mediaID) == "" {
		return "", errors.New("wecombot: invalid upload media ID")
	}
	return mediaID, nil
}

type uploadReader struct {
	ctx  context.Context
	data io.Reader
}

func (reader uploadReader) Read(p []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.data.Read(p)
}
