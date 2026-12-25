package blog

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPOSSEAudio(t *testing.T) {
	a := posseApp(t)
	p := possePost(t, a, "listen")
	ctx := context.Background()
	id := randomToken()
	track := append([]byte{0xff, 0xfb, 0x90}, make([]byte, 100)...)
	_, err := a.Store.DB.Exec(ctx, `INSERT INTO uploads(id,user_id,content_type,body) SELECT $1,id,'audio/mpeg',$2 FROM users WHERE name='owner'`, id, track)
	if err != nil {
		t.Fatal(err)
	}
	p.Kind = "notes"
	p.Body = "![Artist — Track](/media/" + id + ".mp3)\n\n" + strings.Repeat("Long ", 310) + "end.\n\nNext paragraph. [xkcd](https://xkcd.com/3338/)"
	if err = a.Store.SavePost(ctx, &p); err != nil {
		t.Fatal(err)
	}
	p, err = a.Store.PostID(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	editing := false
	a.posseHTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		method, id := "/sendRichMessage", ""
		if editing {
			method, id = "/editMessageText", "42"
		}
		if !strings.HasSuffix(r.URL.Path, method) || r.FormValue("message_id") != id || r.FormValue("chat_id") != "@testchannel" {
			t.Fatal("wrong request")
		}
		file, h, err := r.FormFile("track0")
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		raw, _ := io.ReadAll(file)
		if !bytes.Equal(raw, track) || h.Header.Get("Content-Type") != "audio/mpeg" {
			t.Fatal("bad audio")
		}
		rich := r.FormValue("rich_message")
		if strings.Contains(rich, "Artist — Track") || !json.Valid([]byte(rich)) {
			t.Fatal("invalid JSON")
		}
		for _, want := range []string{"attach://track0", `"performer":"Artist"`, `"title":"Track"`, `end.\n\nNext paragraph.`, "https://xkcd.com/3338/", "Оригинал", a.Config.BaseURL + p.URL()} {
			if !strings.Contains(rich, want) {
				t.Fatalf("missing %s", want)
			}
		}
		reply := strings.Replace(telegramSuccess, `"message_id":42`, `"message_id":42,"rich_message":{"blocks":[{"type":"audio","audio":{"file_id":"abc"}}]}`, 1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply)), Header: http.Header{}}, nil
	})}
	queuePOSSE(t, a, p)
	runPOSSE(t, a)
	if j := jobPOSSE(t, a, p); j.State != "sent" {
		t.Fatal(j.State, j.Detail)
	}
	editing = true
	p.Body += "\n\nAudio edit."
	if err = a.SavePostEdit(ctx, &p); err != nil {
		t.Fatal(err)
	}
	if j := jobPOSSE(t, a, p); j.State != "queued" {
		t.Fatal(j.State)
	}
	runPOSSE(t, a)
	if j := jobPOSSE(t, a, p); j.State != "sent" || j.URL != "https://t.me/testchannel/42" {
		t.Fatal(j.State, j.URL)
	}
	page := newBrowser(a).request("GET", p.URL(), nil).Body.String()
	if strings.Contains(page, "Также опубликовано") || !strings.Contains(page, "В Telegram ↗") || strings.Count(page, `class="u-syndication"`) != 1 {
		t.Error("wrong syndication label or location")
	}
}

func TestPOSSEAudioSources(t *testing.T) {
	a := posseApp(t)
	src := "/media/" + randomToken() + ".mp3"
	p := Post{RawHTML: true, Body: `<details><audio src="` + src + `"></audio></details><audio src="https://elsewhere.test` + src + `"></audio>`}
	if _, tracks, _ := a.telegramContent(p, false); len(tracks) != 0 {
		t.Fatal("private or external source")
	}
	p.Body = `<audio src="` + src + `"></audio><audio src="` + a.Config.BaseURL + src + `"></audio>`
	if _, tracks, _ := a.telegramContent(p, false); len(tracks) != 1 {
		t.Fatal("deduplication")
	}
}

func TestPOSSELinkOffsets(t *testing.T) {
	a := posseApp(t)
	p := Post{Title: "Skip", Kind: "notes", Lang: "ru", Slug: "links", Body: "😀 [два слова](/about/)\n\n[сайт](https://example.org/)"}
	_, _, spans := a.telegramContent(p, false)
	var msg struct {
		Text     string
		Entities []struct {
			URL            string
			Offset, Length int
		}
	}
	if err := json.Unmarshal(telegramPayload(a.Config.TelegramChannel, spans, 0), &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Text != "😀 два слова\n\nсайт\n\nОригинал" || len(msg.Entities) != 3 || msg.Entities[0].Offset != 3 || msg.Entities[0].Length != 9 || msg.Entities[0].URL != a.Config.BaseURL+"/about/" || msg.Entities[1].URL != "https://example.org/" || msg.Entities[2].URL != a.Config.BaseURL+p.URL() {
		t.Fatal(msg)
	}
}

func TestPOSSECover(t *testing.T) {
	a := posseApp(t)
	p := possePost(t, a, "illustrated")
	id := randomToken()
	p.Image = "https://elsewhere.test/media/" + id
	if a.telegramCover(p) != "" {
		t.Fatal("remote cover")
	}
	p.Image = "/media/" + id
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 96, 64))); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := a.Store.DB.Exec(ctx, `INSERT INTO uploads(id,user_id,content_type,body) SELECT $1,id,'image/png',$2 FROM users WHERE name='owner'`, id, buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SavePost(ctx, &p); err != nil {
		t.Fatal(err)
	}
	p, err := a.Store.PostID(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	a.posseHTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		f, h, err := r.FormFile("cover")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		data, _ := io.ReadAll(f)
		if !bytes.Equal(data, buf.Bytes()) || h.Header.Get("Content-Type") != "image/png" {
			t.Fatal("wrong cover")
		}
		var msg struct {
			Blocks []struct {
				Type  string
				Photo struct{ Media string }
			}
		}
		if json.Unmarshal([]byte(r.FormValue("rich_message")), &msg) != nil || len(msg.Blocks) != 2 || msg.Blocks[0].Type != "photo" || msg.Blocks[0].Photo.Media != "attach://cover" || msg.Blocks[1].Type != "paragraph" {
			t.Fatal("cover must precede text")
		}
		reply := strings.Replace(telegramSuccess, `"message_id":42`, `"message_id":42,"rich_message":{"blocks":[{"type":"photo","photo":[{"file_id":"xyz"}]}]}`, 1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply)), Header: http.Header{}}, nil
	})}
	queuePOSSE(t, a, p)
	runPOSSE(t, a)
	if j := jobPOSSE(t, a, p); j.State != "sent" {
		t.Fatal(j.State, j.Detail)
	}
}
