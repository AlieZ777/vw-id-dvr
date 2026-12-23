package ddpai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestVYouCameraFeaturesFollowAPK(t *testing.T) {
	const prev = "A_20261221220000.jpg"
	const recent = "A_20261221223000.jpg"
	var jpg bytes.Buffer
	pattern := image.NewRGBA(image.Rect(0, 0, 72, 72))
	for y := 0; y < 72; y++ {
		for x := 0; x < 72; x++ {
			pattern.SetRGBA(x, y, color.RGBA{uint8(x * y), uint8(x*37 + y), uint8(x + 19*y), 255})
		}
	}
	if err := jpeg.Encode(&jpg, pattern, nil); err != nil || jpg.Len() < 1000 {
		t.Fatal("bad JPEG fixture", err)
	}
	mic, record := "off", "on"
	saves, captures, reads := 0, 0, 0
	reportNew := false
	var cmds []string
	stub := transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "193.168.0.1:80" {
			t.Fatal("device destination changed")
		}
		if req.Method == http.MethodGet {
			if req.Header.Get("Cookie") != "" || req.Header.Get("sessionid") != "" || req.Header.Get("Range") != "" {
				t.Fatal("JPEG should use the APK's ordinary GET")
			}
			switch req.URL.Path {
			case "/" + recent:
				captures++
			case "/" + prev:
				reads++
			default:
				t.Fatalf("unlisted photo request: %v", req.URL)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(jpg.Bytes())), ContentLength: int64(jpg.Len())}, nil
		}
		b, _ := io.ReadAll(req.Body)
		cmd := req.URL.Query().Get("cmd")
		cmds = append(cmds, cmd)
		if req.Header.Get("Cookie") != "SessionID=fixture" {
			t.Fatal("camera command has no session")
		}
		reply := `{"errcode":0}`
		switch cmd {
		case "API_GeneralQuery":
			q := struct {
				Keys []parameter `json:"keys"`
				Cam  int         `json:"cam_id"`
			}{}
			if json.Unmarshal(b, &q) != nil || q.Cam != 0 {
				t.Fatal(string(b))
			}
			switch {
			case len(q.Keys) == 1 && q.Keys[0].Key == "mic_switch":
				reply = `{"errcode":0,"data":{"string_params":[{"key":"mic_switch","value":"` + mic + `"}]}}`
			case len(q.Keys) == 2 && q.Keys[0].Key == "record_status" && q.Keys[1].Key == "ifcan_set_eventTime":
				reply = `{"errcode":0,"data":{"string_params":[{"key":"record_status","value":"` + record + `"}]}}`
			default:
				t.Fatal(string(b))
			}
		case "API_GeneralSave":
			if string(b) != `{"int_params":[],"string_params":[{"key":"mic_switch","value":"on"}],"cam_id":0}` {
				t.Fatal(string(b))
			}
			mic = "on"
			saves++
		case "APP_EventListReq":
			if string(b) != `{"cam_id":0}` {
				t.Fatal(string(b))
			}
			row := `{"imgname":"` + prev + `","imgsize":1200},{"imgname":"../untrusted.jpg"},{"imgname":"` + prev + `"},{"svideoname":"video.mp4"}`
			if reportNew {
				row += `,{"imgname":"` + recent + `"}`
			}
			reply = `{"errcode":0,"data":{"event":[` + row + `]}}`
		default:
			t.Fatalf("unexpected command %s", cmd)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	l := &LiveSession{control: &client{target: netip.MustParseAddr("193.168.0.1"), http: &http.Client{Transport: stub}, live: func() bool { return true }, session: "fixture"}, showing: true}
	ctx := context.Background()
	if err := l.SetMicrophone(ctx, "on"); !errors.Is(err, ErrUnsupported) {
		t.Fatal("unknown microphone enabled")
	}
	if v, err := l.ReadMicrophone(ctx); err != nil || v != "off" {
		t.Fatal(v, err)
	}
	if err := l.SetMicrophone(ctx, "on"); err != nil || saves != 1 {
		t.Fatal(saves, err)
	}
	if got := strings.Join(cmds, ","); got != "API_GeneralQuery,API_GeneralSave" {
		t.Fatal("unexpected readback", got)
	}
	if v, err := l.ReadRecording(ctx); err != nil || v != "on" {
		t.Fatal(v, err)
	}
	record = "off"
	if v, err := l.ReadRecording(ctx); err != nil || v != "off" {
		t.Fatal(v, err)
	}
	record = "unknown"
	if v, err := l.ReadRecording(ctx); err != nil || v != "" {
		t.Fatal(v, err)
	}
	now := time.Date(2026, time.December, 21, 22, 30, 0, 0, time.FixedZone("fixture", 8*3600))
	if err := l.CapturePhoto(ctx, false, now); err != nil {
		t.Fatal(err)
	}
	if err := l.CapturePhoto(ctx, false, now); err == nil || captures != 1 {
		t.Fatal("duplicate capture", captures, err)
	}
	if list, err := l.CameraPhotos(ctx, false); err != nil || len(list) != 1 || list[0].Name != prev || list[0].Lens != "front" || list[0].Type != "capture" {
		t.Fatal(list, err)
	}
	if _, err := l.ReadPhoto(ctx, recent); !errors.Is(err, ErrUnsupported) {
		t.Fatal("capture injected into album", err)
	}
	if data, err := l.ReadPhoto(ctx, prev); err != nil || !bytes.Equal(data, jpg.Bytes()) || reads != 1 {
		t.Fatal(reads, err)
	}
	reportNew = true
	if list, err := l.CameraPhotos(ctx, false); err != nil || len(list) != 2 || list[0].Name != recent || list[1].Name != prev {
		t.Fatal(list, err)
	}
}

func TestVYouPhotoBadgeUsesKnownNames(t *testing.T) {
	for filename, want := range map[string]string{
		"A_20261215220001.jpg":    "capture",
		"B_20261215220002.jpg":    "capture",
		"J_20261215220003.jpg":    "capture",
		"G_20261215220004.jpg":    "emergency",
		"X_20261215220005_L.JPG":  "radar",
		"misc_20261215220006.jpg": "photo",
	} {
		if got := devicePhotoType(filename); got != want {
			t.Errorf("%s: %s != %s", filename, got, want)
		}
	}
}
