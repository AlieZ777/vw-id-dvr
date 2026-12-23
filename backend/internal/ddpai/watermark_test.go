package ddpai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestVYouWatermarksFollowAPKVisibilityAndCommands(t *testing.T) {
	date, speed := "off", "on"
	writes := 0
	l := &LiveSession{control: &client{target: netip.MustParseAddr("193.168.0.1"), session: "fixture", live: func() bool { return true }}}
	l.control.http = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.Header.Get("Cookie") != "SessionID=fixture" {
			t.Fatal("watermark left session")
		}
		raw, _ := io.ReadAll(r.Body)
		reply := `{"errcode":0}`
		switch r.URL.Query().Get("cmd") {
		case "API_GeneralQuery":
			if string(raw) != `{"keys":[{"key":"osd_switch"},{"key":"osd_speedswitch"}],"cam_id":0}` {
				t.Fatal(string(raw))
			}
			reply = fmt.Sprintf(`{"errcode":0,"string_params":[{"key":"osd_switch","value":%q},{"key":"osd_speedswitch","value":%q}]}`, date, speed)
		case "API_GeneralSave":
			var fields struct {
				Values []parameter `json:"string_params"`
			}
			if json.Unmarshal(raw, &fields) != nil || len(fields.Values) != 1 {
				t.Fatal(string(raw))
			}
			k, v := fields.Values[0].Key, fields.Values[0].Value
			switch k {
			case "osd_switch":
				date = v
			case "osd_speedswitch":
				speed = v
			default:
				t.Fatal(k)
			}
			writes++
		default:
			t.Fatal(r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})}
	ctx := context.Background()
	if items, err := l.ReadWatermarkOptions(ctx); err != nil || items != "date:off" {
		t.Fatal(items, err)
	}
	if l.SetWatermark(ctx, "speed", false) == nil || writes != 0 {
		t.Fatal("speed may not be changed with date off")
	}
	if err := l.SetWatermark(ctx, "date", true); err != nil {
		t.Fatal(err)
	}
	if items, err := l.ReadWatermarkOptions(ctx); err != nil || items != "date:on|speed:on" {
		t.Fatal(items, err)
	}
	if err := l.SetWatermark(ctx, "speed", false); err != nil {
		t.Fatal(err)
	}
	if writes != 2 || date != "on" || speed != "off" {
		t.Fatal("watermark toggles were not independent")
	}
	speed = "unsupported"
	if items, err := l.ReadWatermarkOptions(ctx); err != nil || items != "date:on" {
		t.Fatal(items, err)
	}
	date = "unsupported"
	if items, err := l.ReadWatermarkOptions(ctx); err != nil || items != "" {
		t.Fatal(items, err)
	}
}
