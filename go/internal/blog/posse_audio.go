package blog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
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

func (a *Server) telegramCover(p Post) string {
	src := strings.TrimPrefix(p.Image, a.Config.BaseURL)
	id := strings.TrimPrefix(src, "/media/")
	if !strings.HasPrefix(src, "/media/") || !mediaID.MatchString(id) {
		return ""
	}
	return id
}

func telegramFile(writer *multipart.Writer, name, ext, mime string, data []byte) error {
	part, err := writer.CreatePart(textproto.MIMEHeader{"Content-Disposition": {fmt.Sprintf(`form-data; name="%s"; filename="%s.%s"`, name, name, ext)}, "Content-Type": {mime}})
	if err != nil {
		return err
	}
	_, err = part.Write(data)
	return err
}

func attachCover(ctx context.Context, tx Transaction, writer *multipart.Writer, id string, grayscale bool) error {
	var data []byte
	var mime string
	if err := tx.QueryRow(ctx, `SELECT content_type,body FROM uploads WHERE id=$1`, id).Scan(&mime, &data); err != nil {
		return err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || mime != "image/"+format || len(data) > 10<<20 || cfg.Width+cfg.Height > 10000 || cfg.Width > 20*cfg.Height || cfg.Height > 20*cfg.Width {
		return errors.New("invalid or oversized Telegram cover")
	}
	if grayscale {
		if cfg.Width*cfg.Height > 16000000 {
			return errors.New("cover too large to convert")
		}
		src, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return err
		}
		gray := image.NewGray(src.Bounds())
		draw.Draw(gray, gray.Bounds(), src, src.Bounds().Min, draw.Src)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, gray, &jpeg.Options{Quality: 92}); err != nil {
			return err
		}
		data, format, mime = buf.Bytes(), "jpeg", "image/jpeg"
	}
	return telegramFile(writer, "cover", format, mime, data)
}

// A single rich message keeps the full note, player and original link together.
func (a *Server) richMedia(ctx context.Context, tx Transaction, cover string, grayscale bool, spans []telegramSpan, tracks []telegramTrack, messageID int64) (*bytes.Buffer, string, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	blocks := []map[string]any{}
	if cover != "" {
		if err := attachCover(ctx, tx, writer, cover, grayscale); err != nil {
			return nil, "", err
		}
		blocks = append(blocks, map[string]any{"type": "photo", "photo": map[string]string{"type": "photo", "media": "attach://cover"}})
	}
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
		if err = telegramFile(writer, name, "mp3", "audio/mpeg", data); err != nil {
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
	if messageID > 0 {
		if err = writer.WriteField("message_id", fmt.Sprint(messageID)); err != nil {
			return nil, "", err
		}
	}
	if err = writer.WriteField("rich_message", string(rich)); err != nil {
		return nil, "", err
	}
	if err = writer.Close(); err != nil {
		return nil, "", err
	}
	return &buf, writer.FormDataContentType(), nil
}
