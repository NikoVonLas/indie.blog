package blog

import (
	"bytes"
	"context"
	"encoding/json"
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
	a.posseHTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/sendRichMessage") || r.FormValue("chat_id") != "@testchannel" {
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
	page := newBrowser(a).request("GET", p.URL(), nil).Body.String()
	if strings.Contains(page, "Также опубликовано") || !strings.Contains(page, "В Telegram ↗") || strings.Count(page, `class="u-syndication"`) != 1 {
		t.Error("wrong syndication label or location")
	}
}

func TestPOSSEAudioSources(t *testing.T) {
	a := posseApp(t)
	src := "/media/" + randomToken() + ".mp3"
	p := Post{RawHTML: true, Body: `<details><audio src="` + src + `"></audio></details><audio src="https://elsewhere.test` + src + `"></audio>`}
	if _, tracks, _ := a.telegramContent(p); len(tracks) != 0 {
		t.Fatal("private or external source")
	}
	p.Body = `<audio src="` + src + `"></audio><audio src="` + a.Config.BaseURL + src + `"></audio>`
	if _, tracks, _ := a.telegramContent(p); len(tracks) != 1 {
		t.Fatal("deduplication")
	}
}

func TestPOSSELinkOffsets(t *testing.T) {
	a := posseApp(t)
	p := Post{Title: "Skip", Kind: "notes", Lang: "ru", Slug: "links", Body: "😀 [два слова](/about/)\n\n[сайт](https://example.org/)"}
	_, _, spans := a.telegramContent(p)
	var msg struct {
		Text     string
		Entities []struct {
			URL            string
			Offset, Length int
		}
	}
	if err := json.Unmarshal(telegramPayload(a.Config.TelegramChannel, spans), &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Text != "😀 два слова\n\nсайт\n\nОригинал" || len(msg.Entities) != 3 || msg.Entities[0].Offset != 3 || msg.Entities[0].Length != 9 || msg.Entities[0].URL != a.Config.BaseURL+"/about/" || msg.Entities[1].URL != "https://example.org/" || msg.Entities[2].URL != a.Config.BaseURL+p.URL() {
		t.Fatal(msg)
	}
}
