package ddpai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

func TestVYouRecordingCatalogAndPlayback(t *testing.T) {
	const front = "20261221220000_001.mp4"
	const rear = "R_20261221220010_001_A.mp4"
	const mainEvent = "G_20261221220100_001.mp4"
	const smallEvent = "G_20261221220100_001_S.mp4"
	var calls []string
	transport := transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "193.168.0.1:80" {
			t.Fatalf("off-device route: %s", req.URL)
		}
		if req.Method == http.MethodGet {
			calls = append(calls, "GET "+req.URL.Path)
			if req.URL.Path != "/"+front || req.Header.Get("Range") != "bytes=0-3" || req.Header.Get("Cookie") != "" {
				t.Fatalf("wrong file request: %v %v", req.URL, req.Header)
			}
			return &http.Response{StatusCode: 206, ContentLength: 4, Header: http.Header{"Content-Range": {"bytes 0-3/20"}}, Body: io.NopCloser(strings.NewReader("abcd"))}, nil
		}
		body, _ := io.ReadAll(req.Body)
		cmd := req.URL.Query().Get("cmd")
		calls = append(calls, cmd)
		if req.Header.Get("Cookie") != "SessionID=fixture" {
			t.Fatal("missing session")
		}
		data := `{"errcode":0}`
		switch cmd {
		case "API_GeneralQuery":
			data = `{"errcode":0,"string_params":[{"key":"tar_download_mode","value":"unsupported"}]}`
		case "API_Get_PageFileListStatus":
			if len(body) != 0 {
				t.Fatal(string(body))
			}
			data = `{"errcode":0,"page_status":"on","filenum":1}`
		case "APP_PlaybackPageListReq":
			var args map[string]int
			if json.Unmarshal(body, &args) != nil || args["startnum"] != 1 || args["endnum"] != 512 {
				t.Fatal(string(body))
			}
			name := front
			if args["cam_id"] == 1 {
				name = rear
			}
			data = fmt.Sprintf(`{"errcode":0,"file":[{"name":%q,"starttime":"1766354400","endtime":"1766354410","size":8}]}`, name)
		case "APP_EventListReq":
			data = fmt.Sprintf(`{"errcode":0,"event":[{"imgname":"G_20261221220100.jpg","bvideoname":%q,"bstarttime":1766354460,"bendtime":1766354470,"bvideosize":400,"svideoname":%q,"sstarttime":1766354460,"sendtime":1766354470,"svideosize":40},{"imgname":"A_20261221220000.jpg"}]}`, mainEvent, smallEvent)
		case "API_SuperDownload":
			if string(body) != `{"switch":"on"}` && string(body) != `{"switch":"off"}` {
				t.Fatal(string(body))
			}
		default:
			t.Fatal(cmd)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})
	l := &LiveSession{Rear: Preview{Codec: "avc"}, control: &client{target: netip.MustParseAddr("193.168.0.1"), live: func() bool { return true }, http: &http.Client{Transport: transport}, session: "fixture"}}
	ctx := context.Background()
	rows, err := l.Recordings(ctx, 5, false)
	if err != nil || len(rows) != 2 || rows[0].Lens != "front" || rows[0].Size != 8192 || rows[1].Lens != "rear" {
		t.Fatalf("%#v %v", rows, err)
	}
	events, err := l.Recordings(ctx, 6, false)
	if err != nil || len(events) != 1 || events[0].Name != mainEvent || events[0].Type != "emergency" || events[0].cover != "G_20261221220100.jpg" {
		t.Fatalf("%#v %v", events, err)
	}
	if _, err = l.OpenRecording(ctx, 6, front, "bytes=0-3"); err == nil {
		t.Fatal("accepted unlisted category file")
	}
	for i := 0; i < 2; i++ {
		if err = l.BeginAlbumPlayback(ctx, 8, 5, front); err != nil {
			t.Fatal(err)
		}
	}
	res, err := l.OpenRecording(ctx, 5, front, "bytes=0-3")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	l.EndAlbumPlayback(ctx, 9)
	l.EndAlbumPlayback(ctx, 8)
	want := []string{"API_GeneralQuery", "API_GeneralQuery", "API_Get_PageFileListStatus", "APP_PlaybackPageListReq", "API_Get_PageFileListStatus", "APP_PlaybackPageListReq", "APP_EventListReq", "APP_EventListReq", "API_SuperDownload", "GET /" + front, "API_SuperDownload"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls %v", calls)
	}
}

func TestVYouNormalPageFailureUsesOfficialFullList(t *testing.T) {
	var calls []string
	l := &LiveSession{control: &client{target: netip.MustParseAddr("193.168.0.1"), live: func() bool { return true }, http: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		cmd := r.URL.Query().Get("cmd")
		calls = append(calls, cmd)
		data := map[string]string{"API_GeneralQuery": `{"string_params":[{"key":"tar_download_mode","value":"unsupported"}]}`, "API_Get_PageFileListStatus": `{"page_status":"on","filenum":"1"}`, "APP_PlaybackPageListReq": `{"errcode":2}`, "APP_PlaybackListReq": `{"file":[]}`}[cmd]
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}}}
	if rows, err := l.Recordings(context.Background(), 5, true); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if !reflect.DeepEqual(calls, []string{"API_GeneralQuery", "API_Get_PageFileListStatus", "APP_PlaybackPageListReq", "APP_PlaybackListReq"}) {
		t.Fatal(calls)
	}
}

func TestVYouAlbumVariantNames(t *testing.T) {
	for _, tt := range []struct {
		name string
		mode int
		want string
	}{
		{"20261221220000_1.mp4", 2, "20261221220000_1_S.mp4"},
		{"20261221220000_1_S.mp4", 2, "20261221220000_1_S.mp4"},
		{"F_20261221220000_1.mp4", 2, "F_20261221220000_1.mp4"},
		{"X_20261221220000_1.mp4", 2, "X_20261221220000_1.mp4"},
		{"20261221220000_1_A_Y.mp4", 2, "20261221220000_1_A_Y.mp4"},
		{"20261221220000_1.mp4", 1, "20261221220000_1.mp4"},
	} {
		if got := vyouAlbumFileName(tt.name, tt.mode); got != tt.want {
			t.Errorf("%s != %s", got, tt.want)
		}
	}
}
