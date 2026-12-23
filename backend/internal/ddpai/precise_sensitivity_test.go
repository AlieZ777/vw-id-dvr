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
)

func TestPreciseSensitivityScopesAndPresets(t *testing.T) {
	ctx := context.Background()
	driving, parking, writes := 37, 50, 0
	scope := ""
	c := &client{target: netip.MustParseAddr("193.168.0.1"), session: "fixture", live: func() bool { return true }}
	c.http = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.Header.Get("sessionid") != "fixture" {
			t.Fatal("wrong request")
		}
		b, _ := io.ReadAll(r.Body)
		var data string
		switch r.URL.Query().Get("cmd") {
		case "API_GeneralQuery":
			if string(b) != `{"keys":[{"key":"gsensor_mode_100level"},{"key":"gsensor_mode_parking_100level"}],"cam_id":0}` {
				t.Fatal(string(b))
			}
			data = fmt.Sprintf(`{"errcode":0,"data":{"int_params":[{"key":"gsensor_mode_100level","value":%d},{"key":"gsensor_mode_parking_100level","value":%d}]}}`, driving, parking)
		case "API_GeneralSave":
			if scope == "driving" {
				if string(b) != `{"int_params":[{"key":"gsensor_mode_100level","value":75}],"string_params":[],"cam_id":0}` {
					t.Fatal(string(b))
				}
				driving = 75
			} else if scope == "parking" {
				if string(b) != `{"int_params":[{"key":"gsensor_mode_parking_100level","value":0}],"string_params":[],"cam_id":0}` {
					t.Fatal(string(b))
				}
				parking = 0
			} else {
				t.Fatal("unexpected write")
			}
			writes++
			data = `{"errcode":0}`
		default:
			t.Fatal("unexpected command")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	l := &LiveSession{control: c}
	if got, err := l.ReadPreciseSensitivity(ctx); err != nil || got.Driving != 37 || got.Parking != 50 {
		t.Fatal(got, err)
	}
	if err := l.SetPreciseSensitivity(ctx, "parking", 37); !errors.Is(err, ErrUnsupported) || writes != 0 {
		t.Fatal(err, writes)
	}
	scope = "driving"
	if err := l.SetPreciseSensitivity(ctx, scope, 75); err != nil || writes != 1 || parking != 50 {
		t.Fatal(writes, err)
	}
	scope = "parking"
	if err := l.SetPreciseSensitivity(ctx, scope, 0); err != nil || writes != 2 || driving != 75 {
		t.Fatal(writes, err)
	}
	if got, err := l.ReadPreciseSensitivity(ctx); err != nil || got.Driving != 75 || got.Parking != 0 {
		t.Fatal(got, err)
	}
	driving = -1
	if err := l.SetPreciseSensitivity(ctx, "parking", 1); !errors.Is(err, ErrUnsupported) || writes != 2 {
		t.Fatal(err, writes)
	}
}
