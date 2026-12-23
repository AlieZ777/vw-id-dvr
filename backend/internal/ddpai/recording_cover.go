package ddpai

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

const maxCoverArchive = 16 << 20
const maxCoverMember = 4 << 20

var errRecordingCover = errors.New("记录仪未返回有效录像封面")

func recorderCoverName(r RecordingEntry, mode string) string {
	switch mode {
	case "single":
		name := strings.TrimSuffix(r.Name, path.Ext(r.Name)) + "_T.jpg"
		if photoName.MatchString(name) {
			return name
		}
	case "tgz":
		name := time.Unix(r.start, 0).UTC().Format("20060102150405")
		if r.Camera == 1 {
			name += "_A"
		}
		return name + ".tar"
	}
	return ""
}

func (c *client) getRecordingCoverArchive(ctx context.Context, r RecordingEntry) ([]byte, error) {
	if !c.live() || ctx.Err() != nil {
		return nil, ErrLink
	}
	dest := url.URL{Scheme: "http", Host: net.JoinHostPort(c.target.String(), "80"), Path: "/" + r.cover}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dest.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Connection", "close")
	req.Header.Set("Accept-Encoding", "identity")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, errRecordingCover
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength > maxCoverArchive {
		return nil, errRecordingCover
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxCoverArchive+1))
	if err != nil || len(raw) > maxCoverArchive || (res.ContentLength >= 0 && int64(len(raw)) != res.ContentLength) {
		return nil, errRecordingCover
	}
	p, err := selectRecordingCover(raw, r.start, r.coverOverlap || hasCoverOverlap(r.Name))
	if !c.live() || ctx.Err() != nil {
		return nil, ErrLink
	}
	return p, err
}

func hasCoverOverlap(s string) bool {
	s = strings.ToUpper(strings.TrimSuffix(path.Base(s), path.Ext(s)))
	_, ok := coverOverlapIndex(s)
	return ok
}

func coverOverlapIndex(stem string) (int, bool) {
	for i := 1; i+1 < len(stem); i++ {
		if stem[i:i+2] == "_Y" && (i+2 == len(stem) || stem[i+2] == '_') {
			return i, true
		}
	}
	return 0, false
}

func selectRecordingCover(raw []byte, start int64, overlap bool) ([]byte, error) {
	archive := tar.NewReader(bytes.NewReader(raw))
	var best []byte
	var bestDist, bestTime int64
	for i := 0; i < 512; i++ {
		h, err := archive.Next()
		if err == io.EOF {
			if best == nil {
				return nil, errRecordingCover
			}
			return best, nil
		}
		if err != nil {
			return nil, errRecordingCover
		}
		if h.Typeflag != tar.TypeReg || h.Size < 4 || h.Size > maxCoverMember {
			continue
		}
		safe := path.Clean(h.Name)
		if safe == ".." || strings.HasPrefix(safe, "../") || strings.HasPrefix(safe, "/") || strings.Contains(safe, "\\") {
			continue
		}
		ext := path.Ext(safe)
		if !strings.EqualFold(ext, ".jpg") && !strings.EqualFold(ext, ".jpeg") {
			continue
		}
		stem := strings.ToUpper(strings.TrimSuffix(path.Base(safe), ext))
		marker, memberOverlap := coverOverlapIndex(stem)
		if (memberOverlap || hasCoverOverlap(path.Dir(safe))) != overlap {
			continue
		}
		if memberOverlap {
			stem = stem[:marker]
		}
		when, err := time.Parse("20060102150405", strings.TrimSuffix(stem, "_A"))
		if err != nil {
			continue
		}
		at := when.Unix()
		dist := at - start
		if dist < 0 {
			dist = -dist
		}
		if best != nil && (dist > bestDist || (dist == bestDist && at >= bestTime)) {
			continue
		}
		read, err := io.ReadAll(io.LimitReader(archive, h.Size))
		if err != nil || int64(len(read)) != h.Size {
			return nil, errRecordingCover
		}
		if len(read) < 4 || read[len(read)-2] != 0xff || read[len(read)-1] != 0xd9 {
			continue
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(read))
		if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > 32000000 {
			continue
		}
		best, bestDist, bestTime = read, dist, at
	}
	return nil, errRecordingCover
}
