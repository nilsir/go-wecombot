package wecombot

import (
	"bytes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode/utf8"
)

const imageLimit = 2 * 1024 * 1024

// Message is a supported robot message. The concrete types and their non-nil
// pointers can be passed to Client.Send.
type Message interface {
	encode() ([]byte, error)
}

// Text sends a plain-text message and optional WeCom member or mobile mentions.
type Text struct {
	Content             string   `json:"content"`
	MentionedList       []string `json:"mentioned_list,omitempty"`
	MentionedMobileList []string `json:"mentioned_mobile_list,omitempty"`
}

// Markdown sends content in WeCom's original Markdown format.
type Markdown struct {
	Content string `json:"content"`
}

// MarkdownV2 sends content in WeCom's Markdown V2 format.
type MarkdownV2 struct {
	Content string `json:"content"`
}

// Image sends raw JPEG or PNG bytes.
type Image struct{ Data []byte }

// File sends a file that has already been uploaded for this robot.
type File struct {
	MediaID string `json:"media_id"`
}

func encodeMessage(msg Message) ([]byte, error) {
	switch msg.(type) {
	case Text, *Text, Markdown, *Markdown, MarkdownV2, *MarkdownV2, Image, *Image, File, *File:
	default:
		return nil, errors.New("wecombot: unsupported or nil message")
	}
	if isNil(msg) {
		return nil, errors.New("wecombot: nil message")
	}
	return msg.encode()
}

func (m Text) encode() ([]byte, error) {
	if err := validateContent(m.Content, 2048); err != nil {
		return nil, err
	}
	return marshalMessage("text", m)
}

func (m Markdown) encode() ([]byte, error) {
	if err := validateContent(m.Content, 4096); err != nil {
		return nil, err
	}
	return marshalMessage("markdown", m)
}

func (m MarkdownV2) encode() ([]byte, error) {
	if err := validateContent(m.Content, 4096); err != nil {
		return nil, err
	}
	return marshalMessage("markdown_v2", m)
}

func (m Image) encode() ([]byte, error) {
	if len(m.Data) == 0 || len(m.Data) > imageLimit {
		return nil, errors.New("wecombot: image must be between 1 byte and 2 MiB")
	}
	jpeg := []byte{0xff, 0xd8, 0xff}
	png := []byte("\x89PNG\r\n\x1a\n")
	if !bytes.HasPrefix(m.Data, jpeg) && !bytes.HasPrefix(m.Data, png) {
		return nil, errors.New("wecombot: image must be JPEG or PNG")
	}

	// WeCom requires MD5 as a checksum of the original image bytes.
	checksum := md5.Sum(m.Data)
	return marshalMessage("image", struct {
		Base64 string `json:"base64"`
		MD5    string `json:"md5"`
	}{Base64: base64.StdEncoding.EncodeToString(m.Data), MD5: hex.EncodeToString(checksum[:])})
}

func (m File) encode() ([]byte, error) {
	if strings.TrimSpace(m.MediaID) == "" {
		return nil, errors.New("wecombot: file message requires a media ID")
	}
	return marshalMessage("file", m)
}

func validateContent(content string, limit int) error {
	if !utf8.ValidString(content) || len(content) == 0 || len(content) > limit {
		return fmt.Errorf("wecombot: message content must be valid UTF-8 and between 1 and %d bytes", limit)
	}
	return nil
}

func marshalMessage(kind string, payload any) ([]byte, error) {
	body, err := json.Marshal(map[string]any{"msgtype": kind, kind: payload})
	if err != nil {
		return nil, errors.New("wecombot: could not encode message")
	}
	return body, nil
}

func isNil(value any) bool {
	switch v := reflect.ValueOf(value); v.Kind() {
	case reflect.Invalid:
		return true
	case reflect.Chan, reflect.Func, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	default:
		return false
	}
}
