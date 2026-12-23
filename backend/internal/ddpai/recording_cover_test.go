package ddpai

import (
	"archive/tar"
	"bytes"
	"image"
	"image/jpeg"
	"testing"
	"time"
)

func TestVYouRecordingCoverModeAndArchive(t *testing.T) {
	at := time.Date(2026, 12, 21, 22, 0, 0, 0, time.UTC).Unix()
	row := RecordingEntry{Name: "R_20261221220000_1_A.MP4", Camera: 1, start: at}
	if recorderCoverName(row, "single") != "R_20261221220000_1_A_T.jpg" ||
		recorderCoverName(row, "tgz") != "20261221220000_A.tar" ||
		recorderCoverName(row, "privateformat") != "" || recorderCoverName(row, "") != "" {
		t.Fatal("incorrect cover method")
	}
	img := func(w int) []byte {
		var out bytes.Buffer
		if err := jpeg.Encode(&out, image.NewRGBA(image.Rect(0, 0, w, 16)), nil); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	earlier, later, overlap := img(16), img(40), img(80)
	var dst bytes.Buffer
	tw := tar.NewWriter(&dst)
	for _, f := range []struct {
		name string
		data []byte
	}{
		{"folder/20261221220001.jpg", later},
		{"folder/20261221215959_A.jpg", earlier},
		{"folder/20261221220000_A_Y.jpg", overlap},
		{"../20261221220000.jpg", overlap},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0600, Size: int64(len(f.data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(f.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if b, e := selectRecordingCover(dst.Bytes(), at, false); e != nil || !bytes.Equal(b, earlier) {
		t.Fatal("nonoverlap nearest / tie must pick earlier", e)
	}
	if b, e := selectRecordingCover(dst.Bytes(), at, true); e != nil || !bytes.Equal(b, overlap) {
		t.Fatal("overlap filter", e)
	}
}
