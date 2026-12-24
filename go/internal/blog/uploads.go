package blog

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	_ "golang.org/x/image/webp"
)

var mediaID = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (a *Server) upload(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if u == nil {
		http.Error(w, a.text(r, "Войдите, чтобы загрузить изображение"), 401)
		return
	}
	purpose := r.URL.Query().Get("purpose")
	if purpose != "avatar" && !u.Admin {
		http.Error(w, a.text(r, "Недостаточно прав"), 403)
		return
	}
	if a.limited(w, r, "upload:"+u.ID, 60, time.Hour) {
		return
	}
	sizeError := "Размер изображения — не больше 10 МБ"
	fileError := "Выберите изображение"
	if purpose == "audio" {
		sizeError = "Размер MP3 — не больше 10 МБ"
		fileError = "Выберите файл MP3"
	}
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		http.Error(w, a.text(r, sizeError), 413)
		return
	}
	defer r.MultipartForm.RemoveAll()
	file, _, err := r.FormFile("image")
	if err != nil {
		http.Error(w, a.text(r, fileError), 400)
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, (10<<20)+1))
	if err != nil || len(data) > 10<<20 {
		http.Error(w, a.text(r, sizeError), 413)
		return
	}
	if purpose == "audio" {
		if !mp3Header(data) {
			http.Error(w, a.text(r, "Выберите файл MP3"), 400)
			return
		}
		a.saveUpload(w, r, u.ID, "audio/mpeg", data, 0, 0)
		return
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 24_000_000 {
		http.Error(w, a.text(r, "Нужен JPEG, PNG, GIF или WebP, не больше 24 мегапикселей"), 400)
		return
	}
	mime := map[string]string{"jpeg": "image/jpeg", "png": "image/png", "gif": "image/gif", "webp": "image/webp"}[format]
	if mime == "" {
		http.Error(w, a.text(r, "Этот формат изображения не поддерживается"), 400)
		return
	}
	if _, _, err = image.Decode(bytes.NewReader(data)); err != nil {
		http.Error(w, a.text(r, "Не удалось прочитать изображение"), 400)
		return
	}
	a.saveUpload(w, r, u.ID, mime, data, cfg.Width, cfg.Height)
}

// Skip an optional ID3v2 tag before checking the MPEG Layer III frame header.
func mp3Header(b []byte) bool {
	if bytes.HasPrefix(b, []byte("ID3")) {
		if len(b) < 10 || b[3] < 2 || b[3] > 4 {
			return false
		}
		size := 0
		for _, v := range b[6:10] {
			if v >= 128 {
				return false
			}
			size = size*128 + int(v)
		}
		if size > len(b)-10 {
			return false
		}
		b = b[10+size:]
	}
	return len(b) >= 24 && b[0] == 0xff && b[1]&0xe6 == 0xe2 && b[1]&0x18 != 8 &&
		b[2]>>4 != 0 && b[2]>>4 != 15 && b[2]&12 != 12
}

func (a *Server) saveUpload(w http.ResponseWriter, r *http.Request, userID, mime string, data []byte, width, height int) {
	id := randomToken()
	if _, err := a.Store.DB.Exec(r.Context(), `INSERT INTO uploads(id,user_id,content_type,body) VALUES($1,$2,$3,$4)`, id, userID, mime, data); err != nil {
		a.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	if mime == "audio/mpeg" {
		_ = json.NewEncoder(w).Encode(map[string]string{"url": "/media/" + id + ".mp3"})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"url": "/media/" + id, "width": width, "height": height})
}

func (a *Server) media(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSuffix(r.PathValue("id"), ".mp3")
	if !mediaID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	var mime string
	var data []byte
	err := a.Store.DB.QueryRow(r.Context(), `SELECT content_type,body FROM uploads WHERE id=$1`, id).Scan(&mime, &data)
	if errors.Is(err, ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		a.fail(w, err)
		return
	}
	if (mime == "audio/mpeg") != strings.HasSuffix(r.PathValue("id"), ".mp3") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("ETag", `"`+id+`"`)
	if r.Header.Get("If-None-Match") == `"`+id+`"` {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if mime == "audio/mpeg" {
		http.ServeContent(w, r, id+".mp3", time.Time{}, bytes.NewReader(data))
		return
	}
	_, _ = w.Write(data)
}
