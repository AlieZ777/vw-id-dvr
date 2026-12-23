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

func TestRecordingDurationUsesReportedOptions(t *testing.T) {
	current, options, writes, refusal := "1m", "1m_na_2m_5m", 0, false
	ctx := context.Background()
	c := &client{target: netip.MustParseAddr("193.168.0.1"), session: "fixture", live: func() bool { return true }}
	c.http = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.Header.Get("sessionid") != "fixture" || r.Header.Get("Cookie") != "SessionID=fixture" {
			t.Fatal("wrong scope")
		}
		data, _ := io.ReadAll(r.Body)
		response := ""
		switch cmd := r.URL.Query().Get("cmd"); cmd {
		case "API_GetConfigOp":
			if string(data) != `{"keys":["recSplitTimeOp"],"cam_id":0}` {
				t.Fatal(string(data))
			}
			payload := fmt.Sprintf(`[{"recSplitTimeOp":%q}]`, options)
			response = fmt.Sprintf(`{"errcode":0,"data":%q}`, payload)
		case "API_GeneralQuery":
			if string(data) != `{"keys":[{"key":"recSplitTime"}],"cam_id":0}` {
				t.Fatal(string(data))
			}
			response = fmt.Sprintf(`{"errcode":0,"data":{"string_params":[{"key":"recSplitTime","value":%q}]}}`, current)
		case "API_GeneralSave":
			if string(data) != `{"int_params":[],"string_params":[{"key":"recSplitTime","value":"2m"}],"cam_id":0}` {
				t.Fatal(string(data))
			}
			writes++
			if refusal {
				response = `{"errcode":3}`
			} else {
				current = "2m"
				response = `{"errcode":0}`
			}
		default:
			t.Fatalf("different command: %q", cmd)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
	})}
	l := &LiveSession{control: c}
	st, err := l.ReadRecordingDuration(ctx)
	if err != nil || st.Current != "1m" || strings.Join(st.Options, "|") != "1m|2m|5m" {
		t.Fatal(st, err)
	}
	if err := l.SetRecordingDuration(ctx, "3m"); !errors.Is(err, ErrUnsupported) || writes != 0 {
		t.Fatal(err, writes)
	}
	if err := l.SetRecordingDuration(ctx, "1m"); err != nil || writes != 0 {
		t.Fatal(err, writes)
	}
	refusal = true
	if err := l.SetRecordingDuration(ctx, "2m"); err == nil || writes != 1 || current != "1m" {
		t.Fatal(err, writes, current)
	}
	refusal = false
	if err := l.SetRecordingDuration(ctx, "2m"); err != nil || writes != 2 {
		t.Fatal(err, writes)
	}
	st, err = l.ReadRecordingDuration(ctx)
	if err != nil || st.Current != "2m" {
		t.Fatal(st, err)
	}
	options = "1m_3m"
	if err := l.SetRecordingDuration(ctx, "2m"); !errors.Is(err, ErrUnsupported) || writes != 2 {
		t.Fatal(err, writes)
	}
	for _, bad := range []string{"", "na", "1m_1m", "1m_hello", "1m__2m", "1m_2m_3m_4m_5m_6m_7m"} {
		if got := parseRecordingDurationOptions([]map[string]string{{durationOptionKey: bad}}); len(got) != 0 {
			t.Fatal(bad, got)
		}
	}
}
