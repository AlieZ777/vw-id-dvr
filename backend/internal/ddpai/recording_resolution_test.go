package ddpai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestRecordingResolutionDeviceChoices(t *testing.T) {
	const currentMode = "W1440P30_16:9"
	const nextMode = "N2.7K60_16:9"
	current, ability, writes := currentMode, currentMode+","+nextMode, 0
	ctx := context.Background()
	c := &client{target: netip.MustParseAddr("193.168.0.1"), session: "fixture", live: func() bool { return true }}
	c.http = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.Header.Get("sessionid") != "fixture" || r.Header.Get("Cookie") != "SessionID=fixture" {
			t.Fatal("wrong session")
		}
		b, _ := io.ReadAll(r.Body)
		var data string
		switch r.URL.Query().Get("cmd") {
		case "API_GeneralQuery":
			if string(b) != `{"keys":[{"key":"api_query_ability"},{"key":"res_cur_lvl"}],"cam_id":0}` {
				t.Fatal(string(b))
			}
			data = fmt.Sprintf(`{"errcode":0,"data":{"string_params":[{"key":"api_query_ability","value":%q},{"key":"res_cur_lvl","value":%q}]}}`, ability, current)
		case "API_CtrlState":
			if string(b) != `{"key":"res","value":"N2.7K60_16:9"}` {
				t.Fatal(string(b))
			}
			current = nextMode
			writes++
			data = `{"errcode":0}`
		default:
			t.Fatal("unexpected device command")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	l := &LiveSession{control: c}
	got, err := l.ReadRecordingResolution(ctx)
	if err != nil || got.Current != 1 || strings.Join(got.Options, ",") != nextMode+","+currentMode {
		t.Fatal(got, err)
	}
	if label := RidingResolutionLabel(nextMode); label != "N 2.7K 60 fps 16:9" {
		t.Fatal(label)
	}
	for _, invalid := range []string{"high", "W1080P30_16:9"} {
		if err := l.SetRecordingResolution(ctx, invalid); !errors.Is(err, ErrUnsupported) || writes != 0 {
			t.Fatal(err, writes)
		}
	}
	if err := l.SetRecordingResolution(ctx, currentMode); err != nil || writes != 0 {
		t.Fatal(err, writes)
	}
	if err := l.SetRecordingResolution(ctx, nextMode); err != nil || writes != 1 {
		t.Fatal(err, writes)
	}
	got, err = l.ReadRecordingResolution(ctx)
	if err != nil || got.Current != 0 || got.Options[got.Current] != nextMode {
		t.Fatal(got, err)
	}
	if err := l.SetRecordingResolution(ctx, currentMode); !errors.Is(err, ErrResolutionCooldown) || writes != 1 {
		t.Fatal(err, writes)
	}
	l.features.lastResolutionWrite = time.Now().Add(-ridingSwitchInterval)
	ability = currentMode
	if err := l.SetRecordingResolution(ctx, currentMode); !errors.Is(err, ErrUnsupported) || writes != 1 {
		t.Fatal(err, writes)
	}
	ability = "unsupport"
	got, err = l.ReadRecordingResolution(ctx)
	if err != nil || len(got.Options) != 0 || got.Current != -1 {
		t.Fatal(got, err)
	}
}
