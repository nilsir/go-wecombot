# go-wecombot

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
	if err := bot.Send(context.Background(), wecombot.Text{Content: "构建完成"}); err != nil {
		log.Fatal(err)
	}
}
```

| 消息 | 可用字段与限制 |
| --- | --- |
| `Text` | `Content` 最多 2048 字节。可通过 `MentionedList` 或 `MentionedMobileList` 提醒成员，使用 `@all` 提醒全员。 |
| `Markdown` | `Content` 最多 4096 字节。与文本一样支持内联 `<@userid>`。 |
| `MarkdownV2` | `Content` 最多 4096 字节。企微客户端不支持内联提醒语法。 |
| `Image` | `Data` 为原始 JPEG 或 PNG 字节，最多 2 MiB。库生成 Base64 和 MD5。 |
| `File` | `MediaID` 为同一 Webhook 上传时取得的 ID。 |

## 发送文件

先上传，再发送。上传接受 6 字节至 20 MiB 的文件，在内存中读取并构建表单。传入文件名时使用单个文件名，例如 `report.csv`。调用方管理并关闭 reader。媒体 ID 仅三天内有效，只能在上传时使用的 Webhook 下发送。 [企业微信官方文档](https://developer.work.weixin.qq.com/document/path/99110)

```go
package notify

import (
	"context"
	"io"

	"github.com/nilsir/go-wecombot"
)

func SendReport(ctx context.Context, bot *wecombot.Client, report io.Reader) error {
	mediaID, err := bot.UploadFile(ctx, "report.csv", report)
	if err != nil {
		return err
	}
	return bot.Send(ctx, wecombot.File{MediaID: mediaID})
}
```

## 超时与错误

一个 `Client` 绑定一个机器人 key，可以跨 goroutine 复用。客户端根据 key 构造官方发送和上传地址。调用返回前应保持消息数据不变。默认 HTTP 超时 10 秒，也可以用 `WithHTTPClient` 提供自己的传输和超时。请求遵循调用方的 `context.Context`。上传会在读取之间检查取消，阻塞中的 `io.Reader` 需要由调用方中止。

用 `errors.As` 区分 `*wecombot.APIError` 的企微业务错误码和 `*wecombot.HTTPError` 的 HTTP 状态码。业务错误只保留 `errcode`，避免上游回显的凭据或消息内容进入日志。用 `errors.Is` 判断 `context.Canceled` 或 `context.DeadlineExceeded`。调用方负责限流与重试。发送超时后，群里可能已收到消息，重试前应考虑重复通知的影响。
