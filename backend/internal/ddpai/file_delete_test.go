package ddpai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestVYouDeleteUsesRefreshedFilenameAndSeparateCapability(t *testing.T) {
	const photo = "A_20261221220000.jpg"
	const cover = "G_20261221220010.jpg"
	const loop = "20261221220100_1.mp4"
	stale := false
	writes := 0
	c := &client{target: netip.MustParseAddr("193.168.0.1"), live: func() bool { return true }, session: "fixture"}
	c.http = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		data := ""
		switch r.URL.Query().Get("cmd") {
		case "APP_DeleteEvent":
			payload, _ := io.ReadAll(r.Body)
			if string(payload) != `{"file":["A_20261221220000.jpg"]}` || r.Header.Get("Cookie") != "SessionID=fixture" {
				t.Fatalf("unexpected delete payload or session %s", payload)
			}
			writes++
			data = `{"errcode":0}`
		case "APP_EventListReq":
			data = `{"errcode":0,"event":[{"imgname":"A_20261221220000.jpg","imgsize":100},{"imgname":"G_20261221220010.jpg","bvideoname":"G_20261221220010_001.mp4"}]}`
			if stale {
				data = strings.Replace(data, `"imgsize":100`, `"imgsize":200`, 1)
			}
		case "API_GeneralQuery":
			data = `{"errcode":0,"string_params":[{"key":"tar_download_mode","value":"unsupported"}]}`
		case "API_Get_PageFileListStatus":
			data = `{"errcode":0,"page_status":"off","filenum":1}`
		case "APP_PlaybackListReq":
			data = `{"errcode":0,"file":[{"name":"20261221220100_1.mp4","starttime":"1766354460","endtime":"1766354470","size":8}]}`
		default:
			t.Fatal("wrong command", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	l := &LiveSession{control: c}
	ctx := context.Background()
	photos, err := l.CameraPhotos(ctx, false)
	if err != nil || len(photos) != 2 || l.features.album[photo].CanDelete != true || l.features.album[cover].CanDelete != false {
		t.Fatalf("%#v %v", photos, err)
	}
	grouped := l.features.album[cover]
	target := l.features.album[photo]
	if err = l.DeleteListedFile(ctx, 7, grouped.Entry, 0); !errors.Is(err, ErrFileDeleteUnavailable) {
		t.Fatal(err)
	}
	if err = l.DeleteListedFile(ctx, 7, target.Entry, 1); !errors.Is(err, ErrFileDeleteUnavailable) {
		t.Fatal(err)
	}
	stale = true
	if err = l.DeleteListedFile(ctx, 7, target.Entry, 0); !errors.Is(err, ErrFileDeleteUnavailable) {
		t.Fatal(err)
	}
	if writes != 0 {
		t.Fatal("a stale or linked row sent a delete")
	}
	stale = false
	if _, err = l.CameraPhotos(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err = l.DeleteListedFile(ctx, 7, target.Entry, 0); err != nil {
		t.Fatal(err)
	}
	if writes != 1 {
		t.Fatal("confirmed delete not sent once")
	}
	if err = l.DeleteListedFile(ctx, 7, target.Entry, 0); !errors.Is(err, ErrFileDeleteUnavailable) {
		t.Fatal("duplicate delete accepted", err)
	}
	rows, err := l.Recordings(ctx, 5, false)
	if err != nil || len(rows) != 1 || rows[0].Name != loop || rows[0].CanDelete {
		t.Fatalf("%#v %v", rows, err)
	}
	if err = l.DeleteListedFile(ctx, 5, rows[0].Entry, 0); !errors.Is(err, ErrFileDeleteUnavailable) {
		t.Fatal("unadvertised normal deletion accepted", err)
	}
	l.allowOrdinaryDelete = true
	rows, err = l.Recordings(ctx, 5, false)
	if err != nil || len(rows) != 1 || !rows[0].CanDelete {
		t.Fatalf("%#v %v", rows, err)
	}
}
