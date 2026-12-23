package ddpai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (fn transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestVYouHandshakeFixtures(t *testing.T) {
	for _, tc := range []struct {
		name, ssid   string
		refused, car bool
	}{
		{"direct", "DDPAI_Registry", false, false},
		{"iov", "IOV_DDPAI_Registry", false, false},
		{"refused", "DDPAI_Registry", true, false},
		{"car", "DDPAI_Registry", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var commands []string
			ip := netip.MustParseAddr("192.168.43.17")
			stub := transportFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "192.168.43.17:80" {
					t.Error(r.URL.Host)
				}
				cmd := r.URL.Query().Get("cmd")
				if r.URL.RawQuery == "query_devinfo" {
					cmd = "query_devinfo"
				}
				commands = append(commands, cmd)
				var bod []byte
				if r.Body != nil {
					bod, _ = io.ReadAll(r.Body)
				}
				var data string
				noSession := cmd == "query_devinfo" || cmd == "API_RequestSessionID" || cmd == "API_GetBaseInfo" && r.Method == "GET"
				wantSession := "mockSession"
				if noSession {
					wantSession = ""
				}
				if r.Header.Get("Cookie") != "SessionID="+wantSession || r.Header.Get("sessionid") != wantSession {
					t.Errorf("wrong session for %s", cmd)
				}
				switch cmd {
				case "API_GetBaseInfo":
					if r.Method == "POST" && string(bod) != `{"cam_id":0}` {
						t.Error(string(bod))
					}
					data = `{"errcode":0,"data":{"uuid":"test-uuid","model":"Fixture"}}`
				case "query_devinfo":
					if r.Method != "POST" || len(bod) != 0 {
						t.Errorf("bad type request")
					}
					manufacturer := "vYou Technology"
					if tc.car {
						manufacturer = "VM"
					}
					data = fmt.Sprintf(`{"errcode":0,"mfr":%q,"model":"Fixture"}`, manufacturer)
				case "API_RequestSessionID":
					if r.Method != "POST" || len(bod) != 0 {
						t.Errorf("bad session request")
					}
					data = `{"errcode":0,"data":"{\"acSessionId\":\"mockSession\"}"}`
				case "API_RequestCertificate":
					var fields map[string]any
					if json.Unmarshal(bod, &fields) != nil || fields["user"] != "fixture" || fields["password"] != "test-password" || fields["uid"] != "test-client"+dvrClientNamespace {
						t.Error("owner authorization was not sent")
					}
					data = `{"errcode":0}`
					if tc.refused {
						data = `{"errcode":7}`
					}
				case "API_QueryCameraAbility ":
					data = `{"errcode":0,"data":{"sensor_num":1}}`
				case "API_AuthQuery ":
					data = `{"errcode":0}`
				case "APP_AvCapReq":
					data = `{"errcode":0,"data":{"bs_frmrate":24}}`
				case "APP_AvCapSet":
					if string(bod) != `{"frmrate":30,"stream_type":0}` {
						t.Error(string(bod))
					}
					data = `{"errcode":0}`
				default:
					t.Errorf("unexpected request %q", cmd)
					data = `{"errcode":-1}`
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
			})
			c := &client{target: ip, http: &http.Client{Transport: stub}, live: func() bool { return true }}
			res, err := c.connect(context.Background(), AP{SSID: tc.ssid}, Credentials{User: "fixture", Password: "test-password", ClientID: "test-client" + dvrClientNamespace, ClockClientID: "test-client"})
			want := "API_GetBaseInfo,query_devinfo,API_RequestSessionID,API_RequestCertificate,API_QueryCameraAbility ,API_GetBaseInfo,APP_AvCapReq,APP_AvCapSet"
			if tc.ssid == "IOV_DDPAI_Registry" {
				want = "query_devinfo,API_RequestSessionID,API_RequestCertificate,API_QueryCameraAbility ,API_GetBaseInfo,API_AuthQuery ,APP_AvCapReq,APP_AvCapSet"
			}
			if tc.car {
				want = "API_GetBaseInfo,query_devinfo"
			}
			if tc.refused {
				want = "API_GetBaseInfo,query_devinfo,API_RequestSessionID,API_RequestCertificate"
			}
			if got := strings.Join(commands, ","); got != want {
				t.Errorf("got %s, want %s", got, want)
			}
			if tc.car && !errors.Is(err, ErrUnsupported) {
				t.Errorf("expected unsupported: %v", err)
			}
			if tc.car || tc.refused {
				if err == nil || res.Address.IsValid() {
					t.Errorf("published rejected device: %v", res)
				}
				return
			}
			if err != nil || res.Address != ip || res.UUID != "test-uuid" {
				t.Errorf("identity %v, error %v", res, err)
			} else if res.Live.ClockWritable() != !isIOV(tc.ssid) {
				t.Fatal("clock identity published outside authorized AP")
			}
		})
	}
}

func TestDiscoveryTargetAndAuthorization(t *testing.T) {
	for ssid, ip := range map[string]string{"hc_ddpai_1": "192.168.43.1", "DDPAI_HC_2": "192.168.43.1", "DDPAI_REG": "193.168.0.1"} {
		if got := discoveryTarget(ssid).String(); got != ip {
			t.Fatalf("%s: %s", ssid, got)
		}
	}
	ap := AP{"wlan0", "DDPAI_REG", "02:00:00:00:01:01", netip.MustParsePrefix("193.168.0.8/24")}
	if !ap.allows(netip.MustParseAddr("193.168.0.1")) || ap.allows(netip.MustParseAddr("193.168.0.255")) || ap.allows(netip.MustParseAddr("192.168.43.1")) {
		t.Fatal("AP route not confined to attached IPv4 network")
	}
	creds := Credentials{SSID: "DDPAI_REG", BSSID: "02:00:00:00:01:02", User: "test", Password: "test", ClientID: "test"}
	if validCredentials(ap, creds) {
		t.Fatal("wrong AP accepted")
	}
	if _, err := Connect(context.Background(), ap, creds, func() bool { return true }); !errors.Is(err, ErrLink) {
		t.Fatal(err)
	}
}

func TestClockClientIdentifierSeparatesCertificateUID(t *testing.T) {
	for _, tc := range []struct{ uid, id, want string }{
		{"install123" + dvrClientNamespace, "install123", "install123"},
		{"install123" + dvrClientNamespace, "", ""},
		{"install123", "install123", ""},
		{"install123com.vyou.vcameraclient", "install123", ""},
		{"other" + dvrClientNamespace, "install123", ""},
		{"bad value" + dvrClientNamespace, "bad value", ""},
	} {
		if got := clockIdentityForCredentials(Credentials{ClientID: tc.uid, ClockClientID: tc.id}); got != tc.want {
			t.Fatalf("unexpected clock identity for %+v", tc)
		}
	}
}
