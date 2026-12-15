# go-wecombot

[![Go Reference](https://pkg.go.dev/badge/github.com/nilsir/go-wecombot.svg)](https://pkg.go.dev/github.com/nilsir/go-wecombot)

企业微信群机器人 Webhook 的 Go 客户端。支持文本、Markdown、Markdown V2、图片和文件。要求 Go 1.22 或更高版本，仅使用标准库。

## 安装

```sh
go get github.com/nilsir/go-wecombot
```

## 发送消息

从企业微信复制的 Webhook 地址中取出 `key=` 后面的值，将这个 key 放入应用的密钥配置。下例从 `WECOM_WEBHOOK_KEY` 读取 key 并向对应群发送一条消息。

```go
package main

import (
	"context"
	"log"
	"os"

	"github.com/nilsir/go-wecombot"
)

func main() {
	bot, err := wecombot.New(os.Getenv("WECOM_WEBHOOK_KEY"))
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	if err := bot.Send(ctx, wecombot.Text{Content: "构建完成"}); err != nil {
		log.Fatal(err)
	}
}
```

## 消息示例

下面的辅助函数可以放在同一个 `notify` 包里，复用初始化好的 `bot`，并传入调用方的 `ctx`。

| 消息 | 可用字段与限制 |
| --- | --- |
| `Text` | `Content` 最多 2048 字节。可通过 `MentionedList` 或 `MentionedMobileList` 提醒成员，使用 `@all` 提醒全员。 |
| `Markdown` | `Content` 最多 4096 字节。与文本一样支持内联 `<@userid>`。 |
| `MarkdownV2` | `Content` 最多 4096 字节。企微客户端不支持内联提醒语法。 |
| `Image` | `Data` 为原始 JPEG 或 PNG 字节，最多 2 MiB。库生成 Base64 和 MD5。 |
| `File` | `MediaID` 为同一 Webhook 上传时取得的 ID。 |

### 文本提醒与 Markdown

`SendTextWithMentions` 用 `userID` 或手机号提醒成员。传入 `@all` 作为 `userID` 可以提醒全员。普通 Markdown 示例使用内联提醒，Markdown V2 示例使用表格。

```go
package notify

import (
	"context"
	"fmt"

	"github.com/nilsir/go-wecombot"
)

func SendTextWithMentions(ctx context.Context, bot *wecombot.Client, userID, mobile string) error {
	message := wecombot.Text{Content: "构建完成，请核对结果。"}
	if userID != "" {
		message.MentionedList = []string{userID}
	}
	if mobile != "" {
		message.MentionedMobileList = []string{mobile}
	}
	return bot.Send(ctx, message)
}

func SendMarkdown(ctx context.Context, bot *wecombot.Client, userID string) error {
	return bot.Send(ctx, wecombot.Markdown{
		Content: fmt.Sprintf("**构建完成**\n> 请 <@%s> 核对结果。", userID),
	})
}

func SendMarkdownV2(ctx context.Context, bot *wecombot.Client) error {
	return bot.Send(ctx, wecombot.MarkdownV2{
		Content: "## 构建结果\n\n| 项目 | 状态 |\n| --- | --- |\n| 单元测试 | 通过 |",
	})
}
```

### 图片

直接读取本地图片的原始字节。

```go
package notify

import (
	"context"
	"os"

	"github.com/nilsir/go-wecombot"
)

func SendImage(ctx context.Context, bot *wecombot.Client, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return bot.Send(ctx, wecombot.Image{Data: data})
}
```

### 文件

先上传，再发送。上传接受 6 字节至 20 MiB 的文件，在内存中读取并构建表单。`UploadFile` 接受 `io.Reader`，由调用方关闭文件。已取得的媒体 ID 可直接传给 `wecombot.File{MediaID: mediaID}`，在三天内通过同一个机器人发送。 [企业微信官方文档](https://developer.work.weixin.qq.com/document/path/99110)

```go
package notify

import (
	"context"
	"os"
	"path/filepath"

	"github.com/nilsir/go-wecombot"
)

func SendFile(ctx context.Context, bot *wecombot.Client, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	mediaID, err := bot.UploadFile(ctx, filepath.Base(path), file)
	if err != nil {
		return err
	}
	return bot.Send(ctx, wecombot.File{MediaID: mediaID})
}
```

## 超时与错误

一个 `Client` 绑定一个机器人 key，可以跨 goroutine 复用。客户端根据 key 构造官方发送和上传地址。调用返回前应保持消息数据不变。默认 HTTP 超时 10 秒，也可以用 `WithHTTPClient` 提供自己的传输和超时。请求遵循调用方的 `context.Context`。上传会在读取之间检查取消，阻塞中的 `io.Reader` 需要由调用方中止。

用 `errors.As` 区分 `*wecombot.APIError` 的企微业务错误码和 `*wecombot.HTTPError` 的 HTTP 状态码。业务错误只保留 `errcode`，避免上游回显的凭据或消息内容进入日志。用 `errors.Is` 判断 `context.Canceled` 或 `context.DeadlineExceeded`。调用方负责限流与重试。发送超时后，群里可能已收到消息，重试前应考虑重复通知的影响。

```go
package notify

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/nilsir/go-wecombot"
)

func NewClient(key string) (*wecombot.Client, error) {
	return wecombot.New(key, wecombot.WithHTTPClient(&http.Client{Timeout: 5 * time.Second}))
}

func LogSendError(err error) {
	if err == nil {
		return
	}
	var apiErr *wecombot.APIError
	var httpErr *wecombot.HTTPError
	switch {
	case errors.As(err, &apiErr):
		log.Printf("企微错误码 %d", apiErr.Code)
	case errors.As(err, &httpErr):
		log.Printf("HTTP 状态码 %d", httpErr.StatusCode)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		log.Printf("发送已取消或超时：%v", err)
	default:
		log.Printf("发送失败：%v", err)
	}
}
```

## TODO

- [ ] 支持图文消息（`news`）。
- [ ] 支持语音上传和发送（`voice`）。
- [ ] 支持文本通知型和图文展示型模板卡片（`template_card`）。
- [ ] 在测试群核对已支持消息的实际呈现、`@` 提醒和附件显示。
- [ ] 根据实际告警场景补充调用方的限流和去重示例。
