package ddpai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

type clockTestTransport func(*http.Request) (*http.Response, error)

func (f clockTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestVYouClockCheck(t *testing.T) {
	zone := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 22, 8, 0, 0, 900000000, zone)
	for _, x := range []struct {
		label, reply  string
		fail, confirm bool
		delta         int64
	}{
		{"boundary", `{"errcode":0,"data":{"date":"20261222080030"}}`, false, false, -30},
		{"ahead", `{"data":"{\"date\":\"20261222080031\"}"}`, false, true, -31},
		{"behind", `{"date":"20261222075920"}`, false, false, 40},
		{"month", `{"date":"20261322080000"}`, true, false, 0},
		{"missing", `{}`, true, false, 0},
		{"rejected", `{"errcode":2,"date":"20261222080000"}`, true, false, 0},
	} {
		t.Run(x.label, func(t *testing.T) {
			calls := 0
			transport := clockTestTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				body, err := io.ReadAll(r.Body)
				if err != nil || string(body) != "{}" || r.Method != "POST" || r.URL.RequestURI() != vcam+"API_EquipGetTime" || r.Header.Get("Cookie") != "SessionID=fixture" {
					t.Fatalf("unexpected request %s %s %s", r.Method, r.URL, body)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(x.reply))}, nil
			})
			session := LiveSession{control: &client{target: netip.MustParseAddr("192.0.2.1"), http: &http.Client{Transport: transport}, session: "fixture", live: func() bool { return true }}}
			check, err := session.checkClock(context.Background(), func() time.Time { return now })
			if calls != 1 || (err != nil) != x.fail || check.RequiresConfirmation != x.confirm || check.DifferenceSeconds != x.delta {
				t.Fatalf("calls=%d; check=%+v; err=%v", calls, check, err)
			}
		})
	}
}

func TestVYouClockSyncGuard(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ahead      int
		confirm    bool
		advance    time.Duration
		change     int
		reject     bool
		readback   int
		wantWrites int
		wantErr    bool
	}{
		{"forward", -31, false, 0, 0, false, 0, 1, false},
		{"exact-boundary", 30, false, 0, 0, false, 0, 1, false},
		{"rewind-confirmed", 31, true, 0, 0, false, 0, 1, false},
		{"rewind-unconfirmed", 31, false, 0, 0, false, 0, 0, true},
		{"expired", 31, true, 31 * time.Second, 0, false, 0, 0, true},
		{"condition-changed", 30, false, 0, 3, false, 0, 0, true},
		{"device-rejected", 31, true, 0, 0, true, 0, 1, true},
		{"readback-not-confirmed", -10, false, 0, 0, false, 10, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			zone := time.FixedZone("GMT+08:00", 28800)
			now := time.Date(2026, 12, 23, 12, 30, 00, 321000000, zone)
			reads, writes := 0, 0
			transport := clockTestTransport(func(r *http.Request) (*http.Response, error) {
				var result string
				switch r.URL.RequestURI() {
				case vcam + "API_EquipGetTime":
					reads++
					delta := tc.ahead
					if reads == 2 {
						delta += tc.change
					}
					if writes > 0 {
						delta = tc.readback
					}
					result = `{"errcode":0,"data":{"date":"` + now.Add(time.Duration(delta)*time.Second).Format(clockLayout) + `"}}`
				case vcam + "API_SyncDate":
					writes++
					var payload clockPayload
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Fatal(err)
					}
					if payload.Date != now.Format(clockLayout) || payload.MS != 321 || payload.IMEI != "configured-client" ||
						payload.TimeZone != 28800 || payload.BaseOffset != 480 || payload.TZID != "GMT+08:00" ||
						payload.Format != "yyyy-MM-dd HH:mm:ss" || payload.Lang != "zh_CN" || payload.Location != "CN" ||
						payload.DSTSchedule == nil || len(payload.DSTSchedule) != 0 || payload.ValidUntil != 0 {
						t.Fatalf("wrong payload %+v", payload)
					}
					result = `{"errcode":0}`
					if tc.reject {
						result = `{"errcode":2}`
					}
				default:
					t.Fatalf("unexpected request %s", r.URL)
				}
				if r.Header.Get("sessionid") != "fixture" || r.Header.Get("Cookie") != "SessionID=fixture" {
					t.Fatal("session lost")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
			})
			l := LiveSession{clockIdentity: "configured-client", control: &client{target: netip.MustParseAddr("192.0.2.1"), http: &http.Client{Transport: transport}, session: "fixture", live: func() bool { return true }}}
			plan, err := l.prepareClock(context.Background(), "GMT+08:00", func() time.Time { return now })
			if err != nil || len(plan.Token) != 32 {
				t.Fatalf("plan: %+v %v", plan, err)
			}
			now = now.Add(tc.advance)
			err = l.syncClock(context.Background(), "GMT+08:00", plan.Token, tc.confirm, func() time.Time { return now })
			if (err != nil) != tc.wantErr || writes != tc.wantWrites {
				t.Fatalf("writes=%d err=%v", writes, err)
			}
			if !errors.Is(l.syncClock(context.Background(), "GMT+08:00", plan.Token, tc.confirm, func() time.Time { return now }), ErrClockReview) || writes != tc.wantWrites {
				t.Fatal("replayed token")
			}
		})
	}
}

func TestVYouClockUnknownProfileFailsClosed(t *testing.T) {
	l := LiveSession{control: &client{session: "fixture"}, clockIdentity: "configured-client"}
	for _, zone := range []string{"", "UTC", "Europe/Berlin", "../../etc/passwd", "Local"} {
		if _, err := l.PrepareClock(context.Background(), zone); err == nil {
			t.Fatal("unexpected profile", zone)
		}
	}
	l.clockIdentity = ""
	if l.ClockWritable() {
		t.Fatal("unverified client identity")
	}
}
