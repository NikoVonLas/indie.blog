package blog

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type Post struct {
	ID          string          `json:"id"`
	Slug        string          `json:"slug"`
	Kind        string          `json:"kind"`
	Lang        string          `json:"lang"`
	Title       string          `json:"title"`
	Subtitle    string          `json:"subtitle"`
	Body        string          `json:"body"`
	Summary     string          `json:"summary"`
	Image       string          `json:"image"`
	Author      string          `json:"author"`
	ExternalURL string          `json:"external_url"`
	CSS         string          `json:"css"`
	RawHTML     bool            `json:"raw_html"`
	Deleted     bool            `json:"deleted"`
	Visible     bool            `json:"visible"`
	MembersOnly bool            `json:"members_only"`
	Commentable bool            `json:"commentable"`
	OnHome      bool            `json:"on_home"`
	PublishedAt time.Time       `json:"published_at"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	Views       int64           `json:"views"`
	Data        json.RawMessage `json:"data"`
}

var Kinds = []string{"blog", "notes", "world", "gallery", "inside", "365", "reply", "bookmark", "repost"}
var slugPattern = regexp.MustCompile(`^[\p{L}\p{N}_-]{1,128}$`)
var langPattern = regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z0-9]{2,8})?$`)

type CoverPlacement struct {
	DateX  float64 `json:"date_x"`
	DateY  float64 `json:"date_y"`
	TitleX float64 `json:"title_x"`
	TitleY float64 `json:"title_y"`
}

func (v CoverPlacement) valid() bool {
	for _, n := range []float64{v.DateX, v.DateY, v.TitleX, v.TitleY} {
		if !(n >= 0 && n <= 100) {
			return false
		}
	}
	return true
}

type CoverInfo struct {
	Format    string          `json:"format,omitempty"`
	Placement *CoverPlacement `json:"placement,omitempty"`
	Grayscale bool            `json:"grayscale,omitempty"`
	CropRight float64         `json:"crop_right,omitempty"`
	Panorama  bool            `json:"panorama"`
	Alt       string          `json:"alt"`
	Credit    string          `json:"credit"`
	URL       string          `json:"url"`
}

func (c CoverInfo) Layout() string {
	switch c.Format {
	case "wide", "fit":
		return c.Format
	}
	if c.Panorama {
		return "original"
	}
	return "classic"
}

func (p *Post) setCover(c CoverInfo) bool {
	if !safeURL(c.URL) || (c.Placement != nil && !c.Placement.valid()) || !(c.CropRight >= 0 && c.CropRight <= 50) {
		return false
	}
	switch c.Format {
	case "classic":
		c.Format = ""
	case "original":
		c.Format = ""
		c.Panorama = true
	case "wide", "fit":
		c.Panorama = true
	default:
		return false
	}
	var data map[string]json.RawMessage
	if len(p.Data) > 0 && json.Unmarshal(p.Data, &data) != nil {
		return false
	}
	if data == nil {
		data = make(map[string]json.RawMessage)
	}
	data["cover"], _ = json.Marshal(c)
	p.Data, _ = json.Marshal(data)
	return true
}

func (p Post) CoverInfo() CoverInfo {
	var data struct {
		Cover CoverInfo `json:"cover"`
	}
	if json.Unmarshal(p.Data, &data) != nil {
		return CoverInfo{}
	}
	if data.Cover.Placement != nil && !data.Cover.Placement.valid() {
		data.Cover.Placement = nil
	}
	if data.Cover.CropRight < 0 || data.Cover.CropRight > 50 {
		data.Cover.CropRight = 0
	}
	if !safeURL(data.Cover.URL) {
		data.Cover.URL = ""
	}
	return data.Cover
}

func (p Post) URL() string {
	return "/" + p.Kind + "/" + url.PathEscape(p.Slug) + "/?lang=" + url.QueryEscape(p.Lang)
}
func (p Post) Public(now time.Time) bool { return !p.Deleted && p.Visible && !p.PublishedAt.After(now) }
func (p Post) Readable(u *User) bool {
	if p.Deleted {
		return false
	}
	if u != nil && u.Admin {
		return true
	}
	return p.Public(time.Now()) && (!p.MembersOnly || u != nil && (u.Member || u.Admin))
}
func (p Post) Valid() bool {
	validKind := false
	for _, k := range Kinds {
		if p.Kind == k {
			validKind = true
		}
	}
	return validKind && slugPattern.MatchString(p.Slug) && langPattern.MatchString(p.Lang) &&
		len(p.Title) <= 2048 && len(p.Body) <= 1000000 && p.PublishedAt.Year() >= 1970 && p.PublishedAt.Year() < 10000 &&
		safeURL(p.Image) && safeURL(p.ExternalURL)
}
func safeURL(s string) bool {
	if s == "" {
		return true
	}
	u, e := url.Parse(s)
	return e == nil && u.User == nil && ((u.Scheme == "https" || u.Scheme == "http") && u.Host != "" || u.Scheme == "" && strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//"))
}

type User struct {
	ID, Email, Name, PasswordHash, Avatar, ProfileURL string
	Admin, Banned, Member                             bool
}
type Comment struct {
	ID, PostID, UserID, Author, AuthorURL, Body, Block, ReplyTo string
	Deleted, Pinned                                             bool
	CreatedAt                                                   time.Time
	Votes                                                       int
}

func randomToken() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func hash(s string) string { v := sha256.Sum256([]byte(s)); return hex.EncodeToString(v[:]) }
