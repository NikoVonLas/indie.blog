package blog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/textproto"
	"strings"

	"golang.org/x/net/html"
)

type telegramTrack struct{ ID, Caption string }

// Only attach blog uploads. Never fetch an author's arbitrary URL or pass it to Telegram.
func localTrack(n *html.Node, origin string) (telegramTrack, *html.Node) {
	src := strings.TrimPrefix(attr(n, "src"), origin)
	id := strings.TrimSuffix(strings.TrimPrefix(src, "/media/"), ".mp3")
	if !mediaID.MatchString(id) || src != "/media/"+id+".mp3" {
		return telegramTrack{}, nil
	}
	tr := telegramTrack{ID: id}
	if n.Parent != nil && n.Parent.Data == "figure" {
		for c := n.Parent.FirstChild; c != nil; c = c.NextSibling {
			if c.Data == "figcaption" && !posseHidden(c) && !strings.Contains(attr(c, "class"), "spoiler") && c.FirstChild != nil && c.FirstChild == c.LastChild && c.FirstChild.Type == html.TextNode {
				tr.Caption = strings.TrimSpace(c.FirstChild.Data)
				return tr, c
			}
		}
	}
	return tr, nil
}

func posseHidden(n *html.Node) bool {
	switch n.Data {
	case "script", "style", "iframe", "template", "details":
		return true
	}
	for _, a := range n.Attr {
		if a.Key == "hidden" || a.Key == "aria-hidden" && a.Val == "true" {
			return true
		}
	}
	return false
}

// A single rich message keeps the full note, player and original link together.
func (a *Server) richAudio(ctx context.Context, tx Transaction, spans []telegramSpan, tracks []telegramTrack) (*bytes.Buffer, string, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	blocks := []map[string]any{}
	var size int
	for i, tr := range tracks {
		var data []byte
		err := tx.QueryRow(ctx, `SELECT body FROM uploads WHERE id=$1 AND content_type='audio/mpeg'`, tr.ID).Scan(&data)
		if err != nil || !mp3Header(data) {
			return nil, "", errors.New("invalid or missing audio")
		}
		size += len(data)
		if size > 30<<20 {
			return nil, "", errors.New("audio too large")
		}
		name := fmt.Sprintf("track%d", i)
		part, err := writer.CreatePart(textproto.MIMEHeader{"Content-Disposition": {fmt.Sprintf(`form-data; name="%s"; filename="%s.mp3"`, name, name)}, "Content-Type": {"audio/mpeg"}})
		if err != nil {
			return nil, "", err
		}
		if _, err = part.Write(data); err != nil {
			return nil, "", err
		}
		media := map[string]string{"type": "audio", "media": "attach://" + name}
		if tr.Caption != "" {
			artist, title, ok := strings.Cut(tr.Caption, " — ")
			if ok {
				media["performer"] = artist
				media["title"] = title
			} else {
				media["title"] = tr.Caption
			}
		}
		blocks = append(blocks, map[string]any{"type": "audio", "audio": media})
	}
	// Telegram clients collapse spacing between adjacent paragraph blocks.
	var text []any
	for _, span := range spans {
		if span.URL == "" {
			text = append(text, span.Text)
		} else {
			text = append(text, map[string]string{"type": "url", "url": span.URL, "text": span.Text})
		}
	}
	blocks = append(blocks, map[string]any{"type": "paragraph", "text": text})
	rich, err := json.Marshal(map[string]any{"blocks": blocks})
	if err != nil {
		return nil, "", err
	}
	if err = writer.WriteField("chat_id", a.Config.TelegramChannel); err != nil {
		return nil, "", err
	}
	if err = writer.WriteField("rich_message", string(rich)); err != nil {
		return nil, "", err
	}
	if err = writer.Close(); err != nil {
		return nil, "", err
	}
	return &buf, writer.FormDataContentType(), nil
}
