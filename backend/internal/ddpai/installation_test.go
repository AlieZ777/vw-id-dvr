package ddpai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOrdinaryAPInstallationIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ddpai-client-id")
	id, err := InstallationID(path)
	if err != nil || id == "" {
		t.Fatalf("first install id: %v", err)
	}
	reopened, err := InstallationID(path)
	if err != nil || reopened != id {
		t.Fatal("installation ID not persistent")
	}
	if file, err := os.Stat(path); err != nil || file.Mode().Perm() != 0600 {
		t.Fatal("private ID file not created")
	}
	ap := AP{Interface: "wlan1", SSID: "DDPAI_MINI3S_TEST", BSSID: "02:00:00:00:00:11", Local: netip.MustParsePrefix("193.168.0.44/24")}
	c := APDefaultCredentials(ap, id)
	if !OrdinaryAP(ap.SSID) || !validCredentials(ap, c) || clockIdentityForCredentials(c) != id || c.ClientID == id || c.ClientID == "" {
		t.Fatal("automatic AP credentials not complete")
	}
	if OrdinaryAP("hc_ddpai_test") || OrdinaryAP("IOV_DDPAI_test") || OrdinaryAP("FAW_test") {
		t.Fatal("ordinary AP scope exceeded")
	}
}

// Full ordinary wire handshake from verified initial identity through session,
// certificate, capability and preview source, with a simulated device, not
// an invented model-specific media path.
func TestOrdinaryAPFirstConnect(t *testing.T) {
	for _, tc := range []struct {
		name, manufacturer string
		noType, denied     bool
		wantErr            error
	}{
		{"vyou", "vYou Technology", false, false, nil},
		{"type-query-unavailable", "", true, false, nil},
		{"unknown-default", "other", false, false, nil},
		{"known-other", "nvt", false, false, ErrUnsupported},
		{"rejected-certificate", "vYou Technology", false, true, ErrAuth},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ap := AP{Interface: "wlan1", SSID: "DDPAI_MINI3S_TEST", BSSID: "02:00:00:00:00:11", Local: netip.MustParsePrefix("193.168.0.44/24")}
			id, e := InstallationID(filepath.Join(t.TempDir(), "ddpai-client-id"))
			if e != nil {
				t.Fatal(e)
			}
			creds := APDefaultCredentials(ap, id)
			var commands []string
			wire := transportFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "193.168.0.1:80" {
					t.Fatal("wrong target")
				}
				cmd := r.URL.Query().Get("cmd")
				if r.URL.RawQuery == "query_devinfo" {
					cmd = "type"
				}
				commands = append(commands, r.Method+" "+cmd)
				body := ""
				switch cmd {
				case "API_GetBaseInfo":
					body = `{"errcode":0,"data":{"uuid":"demo-id","model":"MINI3S","preview_mode":1,"preview_enc_type":0}}`
				case "type":
					if tc.noType {
						return nil, errors.New("unsupported query")
					}
					body = fmt.Sprintf(`{"errcode":0,"mfr":%q,"model":"MINI3S"}`, tc.manufacturer)
				case "API_RequestSessionID":
					if r.Header.Get("sessionid") != "" {
						t.Fatal("first session should be empty")
					}
					body = `{"errcode":0,"data":{"acSessionId":"recorders-session"}}`
				case "API_RequestCertificate":
					if r.Header.Get("sessionid") != "recorders-session" {
						t.Fatal("certificate missing session")
					}
					b, _ := io.ReadAll(r.Body)
					if !strings.Contains(string(b), creds.ClientID) {
						t.Fatal("DVR-owned ID missing")
					}
					body = `{"errcode":0}`
					if tc.denied {
						body = `{"errcode":7}`
					}
				case "API_QueryCameraAbility ":
					body = `{"errcode":0,"data":{"sensor_num":1}}`
				case "APP_AvCapReq", "APP_AvCapSet":
					body = `{"errcode":0}`
				default:
					t.Fatalf("unexpected command %s", cmd)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			receiver := &client{target: netip.MustParseAddr("193.168.0.1"), http: &http.Client{Transport: wire}, live: func() bool { return true }}
			got, err := receiver.connect(context.Background(), ap, creds)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) || got.Address.IsValid() {
					t.Fatalf("expected refusal: %v", err)
				}
				if tc.denied && commands[len(commands)-1] != "POST API_RequestCertificate" {
					t.Fatal("requests after refusal")
				}
				return
			}
			if err != nil || !got.Address.IsValid() || got.Live.Lens(false).RTSP != "rtsp://193.168.0.1/liveRTSP/av4" {
				t.Fatalf("mock first connect: %v %v", got.Address, err)
			}
			want := "GET API_GetBaseInfo,POST type,POST API_RequestSessionID,POST API_RequestCertificate,POST API_QueryCameraAbility ,POST API_GetBaseInfo,POST APP_AvCapReq,POST APP_AvCapSet"
			if strings.Join(commands, ",") != want {
				t.Fatalf("unexpected handshake %v", commands)
			}
		})
	}
}
