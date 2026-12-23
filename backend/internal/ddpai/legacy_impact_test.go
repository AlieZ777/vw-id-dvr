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

func TestLegacyImpactRequiresItsOwnCapability(t *testing.T) {
	current, precise, writes, rejected := 1, -1, 0, false
	ctx := context.Background()
	cl := &client{target: netip.MustParseAddr("193.168.0.1"), session: "fixture", live: func() bool { return true }}
	cl.http = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.Header.Get("sessionid") != "fixture" {
			t.Fatal("wrong scope")
		}
		b, _ := io.ReadAll(r.Body)
		var body string
		switch r.URL.Query().Get("cmd") {
		case "API_GeneralQuery":
			if string(b) != `{"keys":[{"key":"gsensor_mode"},{"key":"gsensor_mode_100level"}],"cam_id":0}` {
				t.Fatal(string(b))
			}
			body = fmt.Sprintf(`{"errcode":0,"data":{"int_params":[{"key":"gsensor_mode","value":%d},{"key":"gsensor_mode_100level","value":%d}]}}`, current, precise)
		case "API_GeneralSave":
			if string(b) != `{"int_params":[{"key":"gsensor_mode","value":3}],"string_params":[],"cam_id":0}` {
				t.Fatal(string(b))
			}
			writes++
			if rejected {
				body = `{"errcode":2}`
			} else {
				body = `{"errcode":0}`
				current = 3
			}
		default:
			t.Fatal("unexpected command")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	l := &LiveSession{control: cl}
	if val, err := l.ReadLegacyImpact(ctx); err != nil || val != 1 {
		t.Fatal(val, err)
	}
	if err := l.SetLegacyImpact(ctx, 1); err != nil || writes != 0 {
		t.Fatal(err, writes)
	}
	rejected = true
	if err := l.SetLegacyImpact(ctx, 3); err == nil || writes != 1 || current != 1 {
		t.Fatal(err, writes, current)
	}
	rejected = false
	if err := l.SetLegacyImpact(ctx, 3); err != nil || writes != 2 || current != 3 {
		t.Fatal(err, writes, current)
	}
	precise = 50
	if val, err := l.ReadLegacyImpact(ctx); err != nil || val != -1 {
		t.Fatal(val, err)
	}
	if err := l.SetLegacyImpact(ctx, 0); !errors.Is(err, ErrUnsupported) || writes != 2 {
		t.Fatal(err, writes)
	}
	precise = -1
	current = 40
	if err := l.SetLegacyImpact(ctx, 1); !errors.Is(err, ErrUnsupported) || writes != 2 {
		t.Fatal(err, writes)
	}
}
