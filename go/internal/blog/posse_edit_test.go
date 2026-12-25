package blog

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func confirmedPost(t *testing.T, a *Server) Post {
	t.Helper()
	p := possePost(t, a, "sync")
	var calls atomic.Int32
	fakeTelegram(a, telegramSuccess, &calls)
	queuePOSSE(t, a, p)
	runPOSSE(t, a)
	if j := jobPOSSE(t, a, p); j.State != "sent" || j.URL != "https://t.me/testchannel/42" {
		t.Fatal(j)
	}
	return p
}

func TestPOSSEEditorUpdate(t *testing.T) {
	a := posseApp(t)
	p := confirmedPost(t, a)
	owner := newBrowser(a)
	owner.login(t, "owner")
	path := "/godmode/posts/" + p.ID + "/"
	if w := posseBrowserRequest(owner, "GET", path, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Статус в Telegram") {
		t.Fatal(w.Code)
	}
	for _, body := range []string{"First", "Final [link](https://example.org/)"} {
		form := url.Values{"title": {p.Title}, "slug": {p.Slug}, "kind": {p.Kind}, "lang": {p.Lang}, "body": {body}, "published_at": {p.PublishedAt.UTC().Format("2006-01-02T15:04")}, "visible": {"on"}}
		if w := posseBrowserRequest(owner, "POST", path, form); w.Code != 303 {
			t.Fatal(w.Code)
		}
	}
	ctx := context.Background()
	before, err := a.Store.PostID(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	a.posseHTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		var payload map[string]any
		if json.NewDecoder(r.Body).Decode(&payload) != nil || !strings.HasSuffix(r.URL.Path, "/editMessageText") || payload["message_id"] != float64(42) || payload["chat_id"] != "@testchannel" || payload["text"] != "Final link\n\nОригинал" {
			t.Fatal("wrong edit request", payload)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(telegramSuccess)), Header: http.Header{}}, nil
	})}
	runPOSSE(t, a)
	runPOSSE(t, a)
	after, err := a.Store.PostID(ctx, p.ID)
	if err != nil || calls != 1 || !after.UpdatedAt.Equal(before.UpdatedAt) || len(after.posseLinks()) != 1 || jobPOSSE(t, a, p).State != "sent" {
		t.Fatal("duplicate or missing edit", calls, err)
	}
	after.Title = "Notes have no title in Telegram"
	if err = a.SavePostEdit(ctx, &after); err != nil || jobPOSSE(t, a, p).State != "sent" {
		t.Fatal("unnecessary edit", err)
	}
}

func TestPOSSEEditSafety(t *testing.T) {
	a := posseApp(t)
	ctx := context.Background()
	p := confirmedPost(t, a)
	save := func() {
		t.Helper()
		if err := a.SavePostEdit(ctx, &p); err != nil {
			t.Fatal(err)
		}
	}
	p.Body = "new"
	save()
	p.MembersOnly = true
	p.Body = "members"
	save()
	var calls atomic.Int32
	fakeTelegram(a, telegramSuccess, &calls)
	runPOSSE(t, a)
	if calls.Load() != 0 || jobPOSSE(t, a, p).State != "cancelled" {
		t.Fatal("private edit")
	}
	p.MembersOnly = false
	p.Body = "public"
	save()
	fakeTelegram(a, `{"ok":false,"error_code":400,"description":"Bad Request: message to edit not found"}`, &calls)
	runPOSSE(t, a)
	runPOSSE(t, a)
	j := jobPOSSE(t, a, p)
	if calls.Load() != 1 || j.State != "failed" || j.URL != "https://t.me/testchannel/42" {
		t.Fatal("missing message was reposted", j)
	}
	save()
	fakeTelegram(a, `{"ok":false,"error_code":400,"description":"Bad Request: message is not modified"}`, &calls)
	runPOSSE(t, a)
	if jobPOSSE(t, a, p).State != "sent" {
		t.Fatal("idempotent retry")
	}
	p.Body = "edited again"
	save()
	fakeTelegram(a, "invalid", &calls)
	runPOSSE(t, a)
	j = jobPOSSE(t, a, p)
	if j.State != "queued" || j.URL != "https://t.me/testchannel/42" {
		t.Fatal("lost edit destination", j)
	}
	other := possePost(t, a, "unlinked")
	other.Body = "no posting"
	other.Data = []byte(`{"posse":["https://t.me/testchannel/5"]}`)
	if err := a.SavePostEdit(ctx, &other); err != nil {
		t.Fatal(err)
	}
	if jobs, err := a.syndications(ctx, other.ID); err != nil || len(jobs) != 0 {
		t.Fatal("unconfirmed link used")
	}
}

func TestMicropubPOSSEEdit(t *testing.T) {
	a := testApp(t)
	token := issueTestToken(t, a, "update read")
	a.Config.TelegramChannel = "@testchannel"
	a.Config.TelegramBotToken = "12345:test-token"
	a.Config.BaseURL = "https://blog.example"
	if err := a.initPOSSE(); err != nil {
		t.Fatal(err)
	}
	p := confirmedPost(t, a)
	if _, err := a.Store.DB.Exec(context.Background(), `UPDATE indieauth_tokens SET me=$1`, a.Config.BaseURL+"/"); err != nil {
		t.Fatal(err)
	}
	w := mpJSON(a, token, map[string]any{"action": "update", "url": a.Config.BaseURL + p.URL(), "replace": mpProperties{"content": {"Updated from Micropub"}}})
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	if j := jobPOSSE(t, a, p); j.State != "queued" || !strings.Contains(j.Body, "Updated from Micropub") || j.URL != "https://t.me/testchannel/42" {
		t.Fatal(j)
	}
}

func TestPOSSEEditRecovery(t *testing.T) {
	a := posseApp(t)
	p := confirmedPost(t, a)
	ctx := context.Background()
	p.Body = "Edited before a restart"
	if err := a.SavePostEdit(ctx, &p); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.DB.Exec(ctx, `UPDATE syndications SET state='sending',attempts=1,updated_at=now()-interval '3 minutes' WHERE post_id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	calls := 0
	a.posseHTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if !strings.HasSuffix(r.URL.Path, "/editMessageText") {
			t.Fatal("crash recovery tried a new send")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(telegramSuccess)), Header: http.Header{}}, nil
	})}
	runPOSSE(t, a)
	if j := jobPOSSE(t, a, p); calls != 1 || j.State != "sent" || j.URL != "https://t.me/testchannel/42" {
		t.Fatal(calls, j)
	}
	p.Body = "Queued before channel switch"
	if err := a.SavePostEdit(ctx, &p); err != nil {
		t.Fatal(err)
	}
	a.Config.TelegramChannel = "@different"
	runPOSSE(t, a)
	if j := jobPOSSE(t, a, p); calls != 1 || j.State != "cancelled" || j.URL != "https://t.me/testchannel/42" {
		t.Fatal(calls, j)
	}
}
