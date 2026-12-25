package blog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"golang.org/x/net/html"
)

type SyndicationTarget struct {
	UID  string `json:"uid"`
	Name string `json:"name"`
}
type Syndication struct {
	ID, PostID, Target, State, Body, URL, Detail, Revision string
	Attempts                                               int
}

func (s Syndication) StateLabel() string {
	if s.URL != "" {
		switch s.State {
		case "queued":
			return "Обновление в очереди"
		case "sending":
			return "Обновляется"
		case "failed":
			return "Не удалось обновить"
		case "cancelled":
			return "Обновление отменено"
		}
	}
	return map[string]string{"queued": "В очереди", "sending": "Отправляется", "sent": "Опубликовано", "failed": "Не отправлено", "uncertain": "Нужно проверить канал", "cancelled": "Отменено"}[s.State]
}
func (s Syndication) Retryable() bool { return s.State == "failed" || s.State == "cancelled" }

var telegramChannelPattern = regexp.MustCompile(`^@[A-Za-z][A-Za-z0-9_]{4,31}$`)
var telegramTokenPattern = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)

func (a *Server) initPOSSE() error {
	if a.Config.TelegramChannel != "" && !telegramChannelPattern.MatchString(a.Config.TelegramChannel) {
		return errors.New("TELEGRAM_CHANNEL must be a public @username")
	}
	if a.Config.TelegramBotToken != "" && (!telegramTokenPattern.MatchString(a.Config.TelegramBotToken) || a.Config.TelegramChannel == "") {
		return errors.New("invalid Telegram configuration")
	}
	a.posseHTTP = publicPreviewClient()
	a.posseHTTP.Timeout = 20 * time.Second
	a.posseHTTP.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return nil
}
func (a *Server) telegramTarget() SyndicationTarget {
	if a.Config.TelegramChannel == "" {
		return SyndicationTarget{}
	}
	return SyndicationTarget{"https://t.me/" + strings.ToLower(strings.TrimPrefix(a.Config.TelegramChannel, "@")), "Telegram · " + a.Config.TelegramChannel}
}
func (a *Server) posseReady() string {
	if a.Config.TelegramBotToken == "" || a.Config.TelegramChannel == "" {
		return "Telegram-канал ещё не подключён."
	}
	u, e := publicURL(a.Config.BaseURL)
	if e != nil || u.Scheme != "https" {
		return "Для отправки нужна публичная HTTPS-ссылка на блог."
	}
	return ""
}
func (a *Server) syndicationTargets() []SyndicationTarget {
	targets := []SyndicationTarget{}
	if a.posseReady() == "" {
		targets = append(targets, a.telegramTarget())
	}
	return targets
}
func possePublic(p Post) bool { return p.Public(time.Now()) && !p.MembersOnly && p.ExternalURL == "" }

type telegramSpan struct {
	Text, URL   string
	translation bool
}
type telegramLink struct {
	start, end int
	url        string
}

// Keep paragraph boundaries, but never copy script, embed or hidden spoiler contents.
func posseContent(raw, origin, permalink string) (string, []telegramTrack, []telegramLink) {
	var links []telegramLink
	var tracks []telegramTrack
	seen := map[string]bool{}
	captions := map[*html.Node]bool{}
	doc, e := html.Parse(strings.NewReader(raw))
	if e != nil {
		return "", nil, nil
	}
	var out strings.Builder
	pending := ""
	write := func(text, href string) {
		for _, r := range text {
			if unicode.IsSpace(r) {
				if r == '\n' {
					pending = "\n\n"
				} else if pending == "" {
					pending = " "
				}
				continue
			}
			beforeSpace := out.Len()
			if out.Len() > 0 {
				out.WriteString(pending)
			}
			pending = ""
			start := out.Len()
			out.WriteRune(r)
			if href != "" {
				if len(links) > 0 && links[len(links)-1].url == href && links[len(links)-1].end == beforeSpace {
					links[len(links)-1].end = out.Len()
				} else {
					links = append(links, telegramLink{start, out.Len(), href})
				}
			}
		}
	}
	var walk func(*html.Node, string)
	walk = func(n *html.Node, href string) {
		if n.Type == html.ElementNode {
			if captions[n] || posseHidden(n) {
				return
			}
			if strings.Contains(attr(n, "class"), "spoiler") {
				write("[спойлер]", "")
				return
			}
			switch n.Data {
			case "a":
				ref := strings.TrimSpace(attr(n, "href"))
				if u, err := url.Parse(ref); err == nil && ref != "" {
					if resolved := absoluteURL(permalink, u.String()); mpURL(resolved) {
						href = resolved
					}
				}
			case "audio":
				tr, caption := localTrack(n, origin)
				if tr.ID != "" {
					if !seen[tr.ID] {
						tracks = append(tracks, tr)
						seen[tr.ID] = true
					}
					if caption != nil {
						captions[caption] = true
					}
				}
			case "p", "div", "br", "li", "h1", "h2", "h3", "blockquote", "pre":
				pending = "\n\n"
			}
		}
		if n.Type == html.TextNode {
			write(n.Data, href)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, href)
		}
		if n.Type == html.ElementNode {
			switch n.Data {
			case "p", "div", "li", "h1", "h2", "h3", "blockquote", "pre":
				pending = "\n\n"
			}
		}
	}
	walk(doc, "")
	return out.String(), tracks, links
}
func utf16Length(s string) int { return len(utf16.Encode([]rune(s))) }
func truncateTelegram(s string, limit int) string {
	if utf16Length(s) <= limit {
		return s
	}
	var out strings.Builder
	used := 0
	for _, r := range s {
		n := 1
		if r > 0xffff {
			n = 2
		}
		if used+n > limit-1 {
			break
		}
		out.WriteRune(r)
		used += n
	}
	return strings.TrimSpace(out.String()) + "…"
}

type telegramMessage struct {
	body   string
	tracks []telegramTrack
	spans  []telegramSpan
}

func (a *Server) telegramMessageFor(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) Row
}, p Post) (telegramMessage, error) {
	var english bool
	if p.Lang == "ru" {
		err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM posts WHERE slug=$1 AND kind=$2 AND lang='en' AND visible AND NOT deleted AND NOT members_only AND external_url='' AND published_at<=now())`, p.Slug, p.Kind).Scan(&english)
		if err != nil {
			return telegramMessage{}, err
		}
	}
	body, tracks, spans := a.telegramContent(p, english)
	return telegramMessage{body, tracks, spans}, nil
}

func (a *Server) telegramContent(p Post, english bool) (string, []telegramTrack, []telegramSpan) {
	permalink := a.Config.BaseURL + p.URL()
	body, tracks, links := posseContent(string(a.md.Render(p.Body, p.RawHTML)), a.Config.BaseURL, permalink)
	if p.Kind == "blog" {
		switch {
		case p.Summary != "":
			body = p.Summary
			links = nil
		case p.Subtitle != "":
			body = p.Subtitle
			links = nil
		}
		body = truncateTelegram(body, 700)
	}
	prefix := ""
	if p.Kind == "blog" && strings.TrimSpace(p.Title) != "" {
		prefix = strings.TrimSpace(p.Title) + "\n\n"
	}
	suffix := "\n\n" + permalink
	var translation string
	if english {
		en := p
		en.Lang = "en"
		translation = a.Config.BaseURL + en.URL()
		suffix += " · " + translation
	}
	plain := strings.TrimSpace(truncateTelegram(prefix+body, 4096-utf16Length(suffix)))
	var spans []telegramSpan
	last := 0
	for _, l := range links {
		start, end := len(prefix)+l.start, len(prefix)+l.end
		if end > len(plain) || plain[start:end] != body[l.start:l.end] {
			break
		}
		if start > last {
			spans = append(spans, telegramSpan{Text: plain[last:start]})
		}
		spans = append(spans, telegramSpan{Text: plain[start:end], URL: l.url})
		last = end
	}
	if plain != "" {
		spans = append(spans, telegramSpan{Text: plain[last:] + "\n\n"})
	}
	label := "Оригинал"
	if p.Lang == "en" {
		label = "Original"
	}
	spans = append(spans, telegramSpan{Text: label, URL: permalink})
	if english {
		spans = append(spans, telegramSpan{Text: " · "}, telegramSpan{Text: "English", URL: translation, translation: true})
	}
	return strings.TrimSpace(plain + suffix), tracks, spans
}
func telegramPayload(channel string, spans []telegramSpan, messageID int64) []byte {
	var out strings.Builder
	var entities []map[string]any
	offset := 0
	for _, span := range spans {
		size := utf16Length(span.Text)
		if span.URL != "" {
			entities = append(entities, map[string]any{"type": "text_link", "url": span.URL, "offset": offset, "length": size})
		}
		out.WriteString(span.Text)
		offset += size
	}
	original := len(spans) - 1
	if original >= 2 && spans[original].translation {
		original -= 2
	}
	params := map[string]any{"chat_id": channel, "text": out.String(), "entities": entities, "link_preview_options": map[string]any{"url": spans[original].URL, "prefer_large_media": true}}
	if messageID > 0 {
		params["message_id"] = messageID
	}
	payload, _ := json.Marshal(params)
	return payload
}
func posseRevision(p Post, body, target string) string {
	return hash(p.Image + "\n" + p.Body + "\n" + p.Kind + "\n" + p.UpdatedAt.Format(time.RFC3339Nano) + "\n" + body + "\n" + target)
}

const syndicationCols = `id,post_id,target,state,body,url,detail,revision,attempts`

func scanSyndication(row interface{ Scan(...any) error }) (Syndication, error) {
	var s Syndication
	e := row.Scan(&s.ID, &s.PostID, &s.Target, &s.State, &s.Body, &s.URL, &s.Detail, &s.Revision, &s.Attempts)
	return s, e
}
func (a *Server) syndications(ctx context.Context, id string) ([]Syndication, error) {
	rows, e := a.Store.DB.Query(ctx, `SELECT `+syndicationCols+` FROM syndications WHERE post_id=$1 ORDER BY created_at`, id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	result := []Syndication{}
	for rows.Next() {
		s, e := scanSyndication(rows)
		if e != nil {
			return nil, e
		}
		result = append(result, s)
	}
	return result, rows.Err()
}
func enqueueSyndication(ctx context.Context, db executor, p Post, target, body string) error {
	_, e := db.Exec(ctx, `INSERT INTO syndications(id,post_id,target,body,revision) VALUES($1,$2,$3,$4,$5) ON CONFLICT(post_id,target) DO NOTHING`, randomToken(), p.ID, target, body, posseRevision(p, body, target))
	return e
}

// Save and coalesce edits under the same post lock used by the delivery worker.
// Only a previous delivery with a confirmed message URL can become an edit.
func (a *Server) saveEditedPost(ctx context.Context, tx Transaction, old Post, p *Post) error {
	if err := savePost(ctx, tx, p); err != nil {
		return err
	}
	target := a.telegramTarget().UID
	if target == "" {
		return nil
	}
	job, err := scanSyndication(tx.QueryRow(ctx, `SELECT `+syndicationCols+` FROM syndications WHERE post_id=$1 AND target=$2 AND url<>'' FOR UPDATE`, p.ID, target))
	if errors.Is(err, ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !telegramMessageURL(job.URL, target) {
		return nil
	}
	if !possePublic(*p) {
		_, err = tx.Exec(ctx, `UPDATE syndications SET state='cancelled',detail='',updated_at=now() WHERE id=$1 AND state IN ('queued','sending')`, job.ID)
		return err
	}
	// Read the stored timestamp at database precision before computing the revision.
	stored, err := scanPost(tx.QueryRow(ctx, `SELECT `+postCols+` FROM posts WHERE id=$1`, p.ID))
	if err != nil {
		return err
	}
	msg, err := a.telegramMessageFor(ctx, tx, stored)
	if err != nil {
		return err
	}
	body, tracks, spans := msg.body, msg.tracks, msg.spans
	if job.State == "sent" && possePublic(old) && a.telegramCover(old) == a.telegramCover(stored) && old.CoverInfo().Grayscale == stored.CoverInfo().Grayscale {
		_, priorTracks, priorSpans := a.telegramContent(old, spans[len(spans)-1].translation)
		if job.Body == body && slices.Equal(tracks, priorTracks) && slices.Equal(spans, priorSpans) {
			return nil
		}
	}
	_, err = tx.Exec(ctx, `UPDATE syndications SET state='queued',body=$1,revision=$2,detail='',attempts=0,available_at=CASE WHEN state='queued' AND available_at>now() THEN available_at ELSE now() END,updated_at=now() WHERE id=$3`, body, posseRevision(stored, body, target), job.ID)
	return err
}

func (a *Server) possePage(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}
	p, e := a.Store.PostID(r.Context(), r.PathValue("id"))
	if e != nil {
		http.NotFound(w, r)
		return
	}
	target := a.telegramTarget()
	if r.Method == "POST" {
		tx, e := a.Store.DB.Begin(r.Context())
		if e != nil {
			a.fail(w, e)
			return
		}
		defer tx.Rollback(r.Context())
		p, e = scanPost(tx.QueryRow(r.Context(), `SELECT `+postCols+` FROM posts WHERE id=$1 FOR UPDATE`, p.ID))
		if e != nil {
			a.fail(w, e)
			return
		}
		switch r.PostForm.Get("action") {
		case "send", "retry", "retry-checked":
			if reason := a.posseReady(); reason != "" {
				http.Error(w, reason, 409)
				return
			}
			if !possePublic(p) {
				http.Error(w, a.text(r, "Можно отправить только опубликованную открытую запись."), 409)
				return
			}
			msg, err := a.telegramMessageFor(r.Context(), tx, p)
			if err != nil {
				a.fail(w, err)
				return
			}
			body := msg.body
			if r.PostForm.Get("revision") != posseRevision(p, body, target.UID) {
				http.Error(w, a.text(r, "Запись или канал изменились. Обновите предпросмотр."), 409)
				return
			}
			if r.PostForm.Get("action") == "retry-checked" {
				if r.PostForm.Get("checked") != "yes" {
					http.Error(w, a.text(r, "Проверьте канал и подтвердите отсутствие сообщения."), 400)
					return
				}
				_, e = tx.Exec(r.Context(), `UPDATE syndications SET state='queued',body=$1,revision=$2,detail='',attempts=0,available_at=now(),updated_at=now() WHERE post_id=$3 AND target=$4 AND state='uncertain'`, body, posseRevision(p, body, target.UID), p.ID, target.UID)
			} else if r.PostForm.Get("action") == "retry" {
				_, e = tx.Exec(r.Context(), `UPDATE syndications SET state='queued',body=$1,revision=$2,detail='',attempts=0,available_at=now(),updated_at=now() WHERE post_id=$3 AND target=$4 AND state IN ('failed','cancelled')`, body, posseRevision(p, body, target.UID), p.ID, target.UID)
			} else {
				e = enqueueSyndication(r.Context(), tx, p, target.UID, body)
			}
		case "resolve":
			s, err := scanSyndication(tx.QueryRow(r.Context(), `SELECT `+syndicationCols+` FROM syndications WHERE id=$1 AND post_id=$2 AND state='uncertain' AND url='' FOR UPDATE`, r.PostForm.Get("job"), p.ID))
			if err != nil {
				http.Error(w, a.text(r, "Отправка уже обработана."), 409)
				return
			}
			link := strings.TrimSpace(r.PostForm.Get("url"))
			if !telegramMessageURL(link, s.Target) {
				http.Error(w, a.text(r, "Нужна ссылка на сообщение в этом канале."), 400)
				return
			}
			if !possePublic(p) {
				http.Error(w, a.text(r, "Сначала восстановите публичную запись."), 409)
				return
			}
			e = saveSyndicationLink(r.Context(), tx, p, link)
			if e == nil {
				_, e = tx.Exec(r.Context(), `UPDATE syndications SET state='sent',url=$1,detail='',updated_at=now() WHERE id=$2`, link, s.ID)
			}
		case "cancel":
			_, e = tx.Exec(r.Context(), `UPDATE syndications SET state='cancelled',detail='',updated_at=now() WHERE post_id=$1 AND id=$2 AND state='queued'`, p.ID, r.PostForm.Get("job"))
		default:
			http.Error(w, a.text(r, "Неизвестное действие"), 400)
			return
		}
		if e != nil {
			a.fail(w, e)
			return
		}
		if e = tx.Commit(r.Context()); e != nil {
			a.fail(w, e)
			return
		}
		http.Redirect(w, r, r.URL.Path, 303)
		return
	}
	jobs, e := a.syndications(r.Context(), p.ID)
	if e != nil {
		a.fail(w, e)
		return
	}
	reason := a.posseReady()
	if !possePublic(p) {
		reason = "Сначала опубликуйте запись с открытым доступом."
	}
	canSend := true
	for _, job := range jobs {
		if job.Target == target.UID {
			canSend = false
		}
	}
	msg, err := a.telegramMessageFor(r.Context(), a.Store.DB, p)
	if err != nil {
		a.fail(w, err)
		return
	}
	body, tracks, spans := msg.body, msg.tracks, msg.spans
	a.render(w, r, page{Mode: "posse", Title: a.text(r, "Отправить в Telegram"), Post: p, Syndications: jobs, POSSETarget: target, POSSEPreview: spans, POSSETracks: tracks, POSSECover: a.telegramCover(p), POSSERevision: posseRevision(p, body, target.UID), POSSEReason: reason, POSSECanSend: canSend})
}
func telegramMessageURL(raw, target string) bool {
	if !strings.HasPrefix(raw, target+"/") {
		return false
	}
	id, e := strconv.ParseInt(strings.TrimPrefix(raw, target+"/"), 10, 64)
	return e == nil && id > 0 && raw == target+"/"+strconv.FormatInt(id, 10)
}
func (p Post) posseLinks() []string {
	var d struct {
		Links []string `json:"posse"`
	}
	_ = json.Unmarshal(p.Data, &d)
	return d.Links
}
func saveSyndicationLink(ctx context.Context, db executor, p Post, link string) error {
	links := p.posseLinks()
	if !slices.Contains(links, link) {
		links = append(links, link)
	}
	raw, _ := json.Marshal(links)
	_, e := db.Exec(ctx, `UPDATE posts SET data=jsonb_set(data,'{posse}',$2::jsonb),updated_at=now() WHERE id=$1`, p.ID, raw)
	return e
}

// New sends have no idempotency key. Only edits can safely retry an ambiguous result.
func (a *Server) sendTelegram(ctx context.Context, tx Transaction, p Post, spans []telegramSpan, tracks []telegramTrack, existing string) (state, link, detail string, retry int) {
	cover := a.telegramCover(p)
	var messageID int64
	if existing != "" {
		target := a.telegramTarget().UID
		if !telegramMessageURL(existing, target) {
			return "failed", "", "Некорректная ссылка на сообщение.", 0
		}
		messageID, _ = strconv.ParseInt(strings.TrimPrefix(existing, target+"/"), 10, 64)
	}
	payload := telegramPayload(a.Config.TelegramChannel, spans, messageID)
	method, contentType := "sendMessage", "application/json"
	var data io.Reader = bytes.NewReader(payload)
	if len(tracks) > 0 || cover != "" {
		method = "sendRichMessage"
		var err error
		data, contentType, err = a.richMedia(ctx, tx, cover, p.CoverInfo().Grayscale, spans, tracks, messageID)
		if err != nil {
			return "failed", "", "Проверьте обложку и MP3. Общий размер аудио — до 30 МБ.", 0
		}
	}
	if messageID > 0 {
		method = "editMessageText"
	}
	req, e := http.NewRequestWithContext(ctx, "POST", "https://api.telegram.org/bot"+a.Config.TelegramBotToken+"/"+method, data)
	if e != nil {
		return "failed", "", "Не удалось подготовить отправку.", 0
	}
	req.Header.Set("Content-Type", contentType)
	res, e := a.posseHTTP.Do(req)
	if e != nil {
		return "uncertain", "", "Нет подтверждения Telegram. Проверьте канал перед следующей отправкой.", 0
	}
	defer res.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	var reply struct {
		OK          bool   `json:"ok"`
		ErrorCode   int    `json:"error_code"`
		Description string `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
		Result struct {
			ID   int64 `json:"message_id"`
			Rich struct {
				Blocks []struct {
					Type  string `json:"type"`
					Photo []struct {
						FileID string `json:"file_id"`
					} `json:"photo"`
					Audio struct {
						FileID string `json:"file_id"`
					} `json:"audio"`
				} `json:"blocks"`
			} `json:"rich_message"`
			Chat struct{ Type, Username string } `json:"chat"`
		} `json:"result"`
	}
	if e != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &reply) != nil {
		return "uncertain", "", "Не удалось прочитать подтверждение Telegram. Проверьте канал.", 0
	}
	if messageID > 0 && !reply.OK && reply.ErrorCode == 400 && strings.HasPrefix(strings.ToLower(reply.Description), "bad request: message is not modified") {
		return "sent", existing, "", 0
	}
	if reply.OK && (messageID == 0 || reply.Result.ID == messageID) && reply.Result.ID > 0 && reply.Result.Chat.Type == "channel" && strings.EqualFold(reply.Result.Chat.Username, strings.TrimPrefix(a.Config.TelegramChannel, "@")) {
		if len(tracks) > 0 || cover != "" {
			count := 0
			blocks := reply.Result.Rich.Blocks
			if cover != "" && (len(blocks) == 0 || blocks[0].Type != "photo" || len(blocks[0].Photo) == 0 || blocks[0].Photo[0].FileID == "") {
				return "uncertain", "", "Проверьте обложку в опубликованном сообщении.", 0
			}
			for _, block := range blocks {
				if block.Type == "audio" && block.Audio.FileID != "" {
					count++
				}
			}
			if count != len(tracks) {
				return "uncertain", "", "Проверьте аудио в опубликованном сообщении.", 0
			}
		}
		return "sent", a.telegramTarget().UID + "/" + strconv.FormatInt(reply.Result.ID, 10), "", 0
	}
	if !reply.OK && reply.ErrorCode == 429 && reply.Parameters.RetryAfter > 0 {
		if reply.Parameters.RetryAfter > 86400 {
			return "failed", "", "Telegram временно ограничил отправку. Повторите позже.", 0
		}
		return "queued", "", "Telegram попросил подождать.", reply.Parameters.RetryAfter
	}
	if !reply.OK && reply.ErrorCode >= 400 && reply.ErrorCode < 500 {
		return "failed", "", fmt.Sprintf("Telegram отклонил отправку (%d). Проверьте подключение бота и права публикации.", reply.ErrorCode), 0
	}
	return "uncertain", "", "Telegram не подтвердил результат. Проверьте канал.", 0
}
func (a *Server) RunPOSSEWorker(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if e := a.processSyndication(ctx); e != nil && ctx.Err() == nil {
				slog.Error("POSSE worker failed", "type", fmt.Sprintf("%T", e))
			}
		}
	}
}
func (a *Server) processSyndication(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	// An interrupted first send needs review. A known message ID permits an in-place retry.
	_, e := a.Store.DB.Exec(ctx, `UPDATE syndications SET state=CASE WHEN url='' THEN 'uncertain' WHEN attempts>=5 THEN 'failed' ELSE 'queued' END,detail='Отправка прервалась. Проверьте канал.',updated_at=now() WHERE state='sending' AND updated_at<now()-interval '2 minutes'`)
	if e != nil {
		return e
	}
	if a.posseReady() != "" {
		return nil
	}
	job, e := scanSyndication(a.Store.DB.QueryRow(ctx, `UPDATE syndications SET state='sending',attempts=attempts+1,updated_at=now() WHERE id=(SELECT id FROM syndications WHERE state='queued' AND available_at<=now() ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING `+syndicationCols))
	if errors.Is(e, ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	tx, e := a.Store.DB.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	// Hold the post lock through the request: a concurrent edit cannot make it private mid-send.
	p, e := scanPost(tx.QueryRow(ctx, `SELECT `+postCols+` FROM posts WHERE id=$1 FOR UPDATE`, job.PostID))
	if e != nil {
		return e
	}
	// A save may have replaced the job between the claim and the post lock.
	var stillSending, revision string
	if e = tx.QueryRow(ctx, `SELECT state,revision FROM syndications WHERE id=$1 FOR UPDATE`, job.ID).Scan(&stillSending, &revision); e != nil {
		return e
	}
	if stillSending != "sending" || revision != job.Revision {
		return nil
	}
	msg, err := a.telegramMessageFor(ctx, tx, p)
	if err != nil {
		return err
	}
	body, tracks, spans := msg.body, msg.tracks, msg.spans
	state, link, detail, retry := "cancelled", "", "Запись или канал изменились. Обновите предпросмотр перед отправкой.", 0
	if job.Body == body && possePublic(p) && job.Target == a.telegramTarget().UID && job.Revision == posseRevision(p, body, job.Target) {
		state, link, detail, retry = a.sendTelegram(ctx, tx, p, spans, tracks, job.URL)
	}
	if job.URL != "" {
		// Even a failed edit must never turn into a fresh send on retry.
		link = job.URL
		if state == "uncertain" {
			state = "queued"
			retry = 5 * job.Attempts
			detail = "Telegram не подтвердил обновление. Повторяем правку того же сообщения."
		}
	}
	if state == "queued" && job.Attempts >= 5 {
		state = "failed"
		detail = "Telegram не подтвердил отправку. Повторите позже."
	}
	if state == "sent" && job.URL == "" {
		if e = saveSyndicationLink(ctx, tx, p, link); e != nil {
			return e
		}
	}
	_, e = tx.Exec(ctx, `UPDATE syndications SET state=$1,url=$2,detail=$3,available_at=now()+($4 * interval '1 second'),updated_at=now() WHERE id=$5 AND state='sending'`, state, link, detail, retry, job.ID)
	if e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// Atomically save a Micropub-created post and its explicitly requested syndication jobs.
func (a *Server) saveMicropubPOSSE(ctx context.Context, p *Post, requested []any) error {
	if len(requested) == 0 {
		return a.Store.SavePost(ctx, p)
	}
	target := a.telegramTarget()
	for _, v := range requested {
		s, ok := v.(string)
		if !ok || s != target.UID {
			return errors.New("Unknown syndication target")
		}
	}
	return a.saveAndQueueTelegram(ctx, p)
}

var errTelegramExists = errors.New("Telegram delivery already exists")

// The editor can publish an existing draft. Serialize with trash and delivery
// actions and reject stale forms instead of replacing a previous delivery.
func (a *Server) saveAndQueueTelegram(ctx context.Context, p *Post) error {
	target := a.telegramTarget()
	tx, e := a.Store.DB.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if p.ID != "" {
		if e = tx.QueryRow(ctx, `SELECT deleted FROM posts WHERE id=$1 FOR UPDATE`, p.ID).Scan(&p.Deleted); e != nil {
			return e
		}
		var exists bool
		if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM syndications WHERE post_id=$1 AND target=$2)`, p.ID, target.UID).Scan(&exists); e != nil {
			return e
		}
		if exists {
			return errTelegramExists
		}
	}
	if a.posseReady() != "" || !possePublic(*p) {
		return errors.New("Telegram delivery unavailable")
	}
	if e = savePost(ctx, tx, p); e != nil {
		return e
	}
	// Build the revision from the stored representation, including database timestamp precision.
	stored, e := scanPost(tx.QueryRow(ctx, `SELECT `+postCols+` FROM posts WHERE id=$1`, p.ID))
	if e != nil {
		return e
	}
	msg, e := a.telegramMessageFor(ctx, tx, stored)
	if e != nil {
		return e
	}
	if e = enqueueSyndication(ctx, tx, stored, target.UID, msg.body); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// Keep the imported Micropub links and successful POSSE links in one public view.
func (p Post) syndicationLinks(props mpProperties) []any {
	result := append([]any{}, props["syndication"]...)
	for _, link := range p.posseLinks() {
		if !slices.ContainsFunc(result, func(v any) bool { return v == link }) {
			result = append(result, link)
		}
	}
	return result
}
