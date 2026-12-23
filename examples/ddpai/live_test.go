package ddpai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

func TestAPKPreviewDecision(t *testing.T) {
	mode1, mode2, mode5, notReported := 1, 2, 5, -1
	for _, tc := range []struct {
		model string
		mode  *int
		rtsp  bool
	}{
		{"unknown", &mode1, true}, {"unknown", &mode5, true}, {"DDPai Q5", &mode2, false},
		{"DDPai Q5", &notReported, true}, {"DDPai Q5_Overseas", nil, true}, {"DDPai Mini5_V2_DDR_TRC", nil, true}, {"unknown", nil, false},
	} {
		if got := supportsRTSP(tc.model, tc.mode); got != tc.rtsp {
			t.Fatalf("RTSP %s: %v", tc.model, got)
		}
	}
	ip := netip.MustParseAddr("192.168.43.1")
	if front := makePreview(ip, true, false, "", 0); front.RTSP != "rtsp://192.168.43.1/liveRTSP/av4" {
		t.Fatal(front)
	}
	if rear := makePreview(ip, true, true, "stream/camera?index=1", 0); rear.RTSP != "rtsp://192.168.43.1/stream/camera?index=1" {
		t.Fatal(rear)
	}
	if p := makePreview(ip, true, true, "rtsp://192.168.1.3/live", 0); p != (Preview{}) {
		t.Fatal("accepted a recorder-supplied destination", p)
	}
	if p := makePreview(ip, false, false, "", 0); p.Codec != "h264" || p.tcpPort != 6200 {
		t.Fatal(p)
	}
	if p := makePreview(ip, false, true, "", 5); p.Codec != "h265" || p.tcpPort != 6202 {
		t.Fatal(p)
	}
	if p := makePreview(ip, false, true, "", 8); p != (Preview{}) {
		t.Fatal(p)
	}
}

func frame(kind byte, payload string) []byte {
	h := []byte{10, 11, 12, kind, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(h[4:], uint32(len(payload)))
	return append(h, []byte(payload)...)
}

type singleByteReader struct{ io.Reader }

func (b singleByteReader) Read(p []byte) (int, error) { return b.Reader.Read(p[:1]) }

func TestAPKFramedPreview(t *testing.T) {
	wire := append([]byte{15, 22, 3}, frame(1, "skip me")...)
	wire = append(wire, frame(0, "keyframe")...)
	wire = append(wire, frame(2, "picture")...)
	started := 0
	var out bytes.Buffer
	err := streamFrames(context.Background(), bufio.NewReader(singleByteReader{bytes.NewReader(wire)}), func() bool { return true }, func() { started++ }, &out)
	if !errors.Is(err, io.EOF) || started != 1 || out.String() != "keyframepicture" {
		t.Fatal(started, out.String(), err)
	}
	bad := []byte{10, 11, 12, 0, 255, 255, 255, 255}
	err = streamFrames(context.Background(), bufio.NewReader(bytes.NewReader(bad)), func() bool { return true }, func() { t.Fatal("bad frame published") }, io.Discard)
	if err == nil {
		t.Fatal("unbounded frame accepted")
	}
}

func TestAuthenticatedLiveControlAndTCP(t *testing.T) {
	type sent struct{ command, value string }
	var commands []sent
	stub := transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "SessionID=fixture" {
			t.Fatal("camera session missing")
		}
		var msg map[string]string
		if json.NewDecoder(r.Body).Decode(&msg) != nil {
			t.Fatal("body")
		}
		cmd := r.URL.Query().Get("cmd")
		if cmd == "APP_PlaybackLiveSwitch" && (msg["playtime"] != "" || msg["isShow"] != "on") {
			t.Fatal(msg)
		}
		commands = append(commands, sent{cmd, msg["switch"]})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"errcode":0}`))}, nil
	})
	ip := netip.MustParseAddr("192.168.43.1")
	client := &client{target: ip, http: &http.Client{Transport: stub}, live: func() bool { return true }, session: "fixture"}
	l := &LiveSession{control: client, Front: makePreview(ip, true, false, "", 0), Rear: makePreview(ip, false, true, "", 5)}
	l.open = func(ctx context.Context, port uint16) (net.Conn, error) {
		if port != 6202 {
			t.Fatal(port)
		}
		a, b := net.Pipe()
		go func() { defer b.Close(); _, _ = b.Write(frame(0, "rear payload")) }()
		return a, nil
	}
	ctx := context.Background()
	if err := l.SetPreview(ctx, 1, true, false); err != nil {
		t.Fatal(err)
	}
	if err := l.SetPreview(ctx, 3, true, true); err != nil {
		t.Fatal(err)
	}
	if err := l.SetPreview(ctx, 2, false, false); !errors.Is(err, ErrLink) {
		t.Fatal("stale stop was accepted", err)
	}
	var out bytes.Buffer
	if err := l.Stream(ctx, true, func() {}, &out); (!errors.Is(err, io.EOF) && !errors.Is(err, io.ErrClosedPipe)) || out.String() != "rear payload" {
		t.Fatal(out.String(), err)
	}
	if err := l.SetPreview(ctx, 4, false, false); err != nil {
		t.Fatal(err)
	}
	if err := l.Stream(ctx, true, func() { t.Fatal("closed page opened a stream") }, io.Discard); !errors.Is(err, ErrLink) {
		t.Fatal(err)
	}
	want := []sent{{"APP_PlaybackLiveSwitch", "live"}, {"API_SetAppLiveState", "on"}, {"APP_PlaybackLiveSwitch", "live"}, {"API_SetAppLiveState", "off"}}
	if !reflect.DeepEqual(commands, want) {
		t.Fatalf("%#v", commands)
	}
}
