package blog

import (
	"context"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestEditorTelegramPublish(t *testing.T) {
	a := posseApp(t)
	owner := newBrowser(a)
	owner.login(t, "owner")
	ctx := context.Background()
	const path = "/godmode/posts/new/"
	const box = `name="send_telegram"`
	if w := posseBrowserRequest(owner, "GET", path, nil); !strings.Contains(w.Body.String(), box+">") {
		t.Fatal("missing unchecked Telegram option", w.Code)
	}
	form := url.Values{"title": {"Title"}, "body": {"Some text"}, "slug": {"publish-test"}, "lang": {"ru"}, "kind": {"notes"}, "published_at": {"2020-01-01T10:00"}, "visible": {"on"}, "send_telegram": {"on"}}
	for key, value := range map[string]string{"visible": "", "members_only": "on", "published_at": "2099-01-01T10:00", "external_url": "https://example.org/", "slug": "??"} {
		old := form.Get(key)
		form.Set(key, value)
		w := posseBrowserRequest(owner, "POST", path, form)
		if w.Code != 200 || !strings.Contains(w.Body.String(), box+" checked") {
			t.Fatal(key, w.Code)
		}
		form.Set(key, old)
	}
	var calls atomic.Int32
	fakeTelegram(a, telegramSuccess, &calls)
	for _, slug := range []string{"publish-test", "draft-test", "unchecked-test"} {
		form.Set("slug", slug)
		form.Set("visible", "on")
		form.Set("send_telegram", "on")
		if slug != "publish-test" {
			form.Del("send_telegram")
		}
		if slug == "draft-test" {
			form.Del("visible")
		}
		if w := posseBrowserRequest(owner, "POST", path, form); w.Code != 303 {
			t.Fatal(slug, w.Code)
		}
		p, err := a.Store.Post(ctx, slug, "ru")
		if err != nil {
			t.Fatal(err)
		}
		edit := "/godmode/posts/" + p.ID + "/"
		if slug != "publish-test" {
			if jobs, err := a.syndications(ctx, p.ID); err != nil || len(jobs) != 0 {
				t.Fatal(jobs, err)
			}
			if slug == "unchecked-test" {
				continue
			}
			form.Set("visible", "on")
			form.Set("send_telegram", "on")
			if w := posseBrowserRequest(owner, "POST", edit, form); w.Code != 303 {
				t.Fatal(w.Code)
			}
		}
		if j := jobPOSSE(t, a, p); j.State != "queued" {
			t.Fatal(j)
		}
		if w := posseBrowserRequest(owner, "GET", edit, nil); strings.Contains(w.Body.String(), box) || !strings.Contains(w.Body.String(), "Статус в Telegram") {
			t.Fatal(w.Code)
		}
		runPOSSE(t, a)
		if j := jobPOSSE(t, a, p); j.State != "sent" {
			t.Fatal(j)
		}
		if w := posseBrowserRequest(owner, "POST", edit, form); w.Code != 200 {
			t.Fatal("stale form", w.Code)
		}
		runPOSSE(t, a)
	}
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
}

func TestEditorTelegramTrashAndDisconnected(t *testing.T) {
	a := posseApp(t)
	ctx := context.Background()
	p := possePost(t, a, "trashed")
	if err := a.Store.SetPostDeleted(ctx, p.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := a.saveAndQueueTelegram(ctx, &p); err == nil {
		t.Fatal("sent deleted post")
	}
	a.Config.TelegramBotToken = ""
	owner := newBrowser(a)
	owner.login(t, "owner")
	if w := posseBrowserRequest(owner, "GET", "/godmode/posts/new/", nil); w.Code != 200 || strings.Contains(w.Body.String(), `name="send_telegram"`) {
		t.Fatal(w.Code)
	}
}
