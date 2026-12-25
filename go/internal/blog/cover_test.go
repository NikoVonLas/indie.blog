package blog

import (
	"encoding/json"
	"testing"
)

func TestEditorCover(t *testing.T) {
	p := Post{Data: json.RawMessage(`{"cover":{"panorama":true},"custom":42}`)}
	if p.CoverInfo().Layout() != "original" {
		t.Fatal("legacy panorama")
	}
	for _, format := range []string{"fit", "wide", "original", "classic"} {
		if !p.setCover(CoverInfo{Format: format, Placement: &CoverPlacement{TitleY: 90}, Credit: "Photo"}) {
			t.Fatal(format)
		}
		c := p.CoverInfo()
		if c.Layout() != format || c.Credit != "Photo" || c.Placement.TitleY != 90 {
			t.Fatal(c)
		}
		var data map[string]json.RawMessage
		if json.Unmarshal(p.Data, &data) != nil || string(data["custom"]) != "42" {
			t.Fatal("lost unrelated metadata")
		}
	}
	if p.setCover(CoverInfo{Format: "wide", URL: "javascript:alert(1)"}) {
		t.Fatal("unsafe link")
	}
}
