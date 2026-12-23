package ddpai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const maxPhotoBytes = 24 << 20

type deviceFeatures struct {
	settings            sync.Mutex
	lastResolutionWrite time.Time
	mic                 string
	photos              sync.Mutex
	album               map[string]PhotoEntry
	lastShot            string
}

type PhotoEntry struct {
	Name      string `json:"name"`
	Entry     string `json:"entryid"`
	Size      int64  `json:"size"`
	CanDelete bool   `json:"filedelete"`
	Time      string `json:"time"`
	Camera    int    `json:"cammode"`
	Lens      string `json:"filelens,omitempty"`
	Type      string `json:"filetype"`
}

var photoName = regexp.MustCompile(`^[A-Za-z0-9_ -][A-Za-z0-9._ -]{0,90}\.[Jj][Pp]([Ee])?[Gg]$`)
var photoDate = regexp.MustCompile(`[0-9]{14}`)

type parameter struct {
	Key   string `json:"key"`
	Value string `json:"value,omitempty"`
}

func (l *LiveSession) queryParams(ctx context.Context, keys ...string) (map[string]string, error) {
	return l.queryCameraParams(ctx, 0, keys...)
}

func (l *LiveSession) queryCameraParams(ctx context.Context, camera int, keys ...string) (map[string]string, error) {
	list := make([]parameter, len(keys))
	for i, key := range keys {
		list[i].Key = key
	}
	req := struct {
		Keys   []parameter `json:"keys"`
		Camera int         `json:"cam_id"`
	}{list, camera}
	var reply struct {
		Strings []parameter `json:"string_params"`
	}
	if err := l.control.call(ctx, http.MethodPost, vcam+"API_GeneralQuery", req, &reply, false); err != nil {
		return nil, err
	}
	fields := make(map[string]string, len(reply.Strings))
	for _, p := range reply.Strings {
		fields[p.Key] = p.Value
	}
	return fields, nil
}

func onOff(v string) string {
	if v == "on" || v == "off" {
		return v
	}
	return ""
}

func (l *LiveSession) ReadRecording(ctx context.Context) (string, error) {
	values, err := l.queryParams(ctx, "record_status", "ifcan_set_eventTime")
	return onOff(values["record_status"]), err
}

func (l *LiveSession) ReadMicrophone(ctx context.Context) (string, error) {
	l.features.settings.Lock()
	defer l.features.settings.Unlock()
	fields, err := l.queryParams(ctx, "mic_switch")
	if err != nil {
		l.features.mic = ""
		return "", err
	}
	l.features.mic = onOff(fields["mic_switch"])
	return l.features.mic, nil
}

func (l *LiveSession) SetMicrophone(ctx context.Context, value string) error {
	l.features.settings.Lock()
	defer l.features.settings.Unlock()
	if onOff(value) == "" || l.features.mic == "" {
		return ErrUnsupported
	}
	req := struct {
		Ints    []parameter `json:"int_params"`
		Strings []parameter `json:"string_params"`
		Camera  int         `json:"cam_id"`
	}{[]parameter{}, []parameter{{"mic_switch", value}}, 0}
	if err := l.control.call(ctx, http.MethodPost, vcam+"API_GeneralSave", req, nil, true); err != nil {
		return err
	}
	l.features.mic = value
	return nil
}

// VImage classifies vYou device album filenames separately from the JPEG format.
var deviceEventPhotoName = regexp.MustCompile(`(?i)^([GNUVABJRCDHXI])_(19|20)[0-9]{12}_?[0-9]{0,5}_?[0-9]{0,5}_?[LXD]?\.jpe?g$`)

func devicePhotoType(name string) string {
	match := deviceEventPhotoName.FindStringSubmatch(name)
	if len(match) == 0 {
		return "photo"
	}
	switch strings.ToUpper(match[1]) {
	case "G", "U", "V":
		return "emergency"
	case "H", "X":
		return "radar"
	case "A", "B", "J", "N", "R", "C", "D", "I":
		return "capture"
	default:
		return "photo"
	}
}

func (l *LiveSession) CameraPhotos(ctx context.Context, oldest bool) ([]PhotoEntry, error) {
	l.features.photos.Lock()
	defer l.features.photos.Unlock()
	out := []PhotoEntry{}
	found := map[string]PhotoEntry{}
	query := func(cam int) error {
		var reply struct {
			Events *[]struct {
				Image string          `json:"imgname"`
				Size  json.RawMessage `json:"imgsize"`
				Small string          `json:"svideoname"`
				Full  string          `json:"bvideoname"`
			} `json:"event"`
		}
		if err := l.control.call(ctx, http.MethodPost, vcam+"APP_EventListReq", map[string]int{"cam_id": cam}, &reply, false); err != nil {
			return err
		}
		if reply.Events == nil {
			return errors.New("记录仪没有返回照片事件列表")
		}
		for _, item := range *reply.Events {
			name := strings.TrimPrefix(item.Image, "/")
			if !photoName.MatchString(name) {
				continue
			}
			if previous, ok := found[name]; ok {
				if item.Small != "" || item.Full != "" {
					previous.CanDelete = false
					found[name] = previous
				}
				continue
			}
			entry := PhotoEntry{Name: name, Time: photoDate.FindString(name), Camera: cam, Type: devicePhotoType(name)}
			if strings.HasPrefix(name, "B_") {
				entry.Camera = 1
			}
			if strings.HasPrefix(name, "J_") {
				entry.Camera = -1 // Cabin camera is not the front or rear camera.
			}
			switch entry.Camera {
			case 0:
				entry.Lens = "front"
			case 1:
				entry.Lens = "rear"
			}
			entry.Size = wireInt(item.Size)
			entry.Entry = fileEntryID(7, name, entry.Time, entry.Size, entry.Camera)
			// An event image may be part of an associated video. Expose stand-alone photo deletion only.
			entry.CanDelete = entry.Camera >= 0 && entry.Camera <= 1 && item.Small == "" && item.Full == ""
			found[name] = entry
			out = append(out, entry)
		}
		return nil
	}
	if err := query(0); err != nil {
		return nil, err
	}
	if p := l.Rear; p.RTSP != "" || p.Codec != "" {
		_ = query(1)
	}
	if ctx.Err() != nil || !l.control.live() {
		return nil, ErrLink
	}
	for i := range out {
		out[i] = found[out[i].Name]
	}
	l.features.album = found
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Time, out[j].Time
		if a == b {
			return false
		}
		if a == "" {
			return false
		}
		if b == "" {
			return true
		}
		if oldest {
			return a < b
		}
		return a > b
	})
	return out, nil
}

// ReadPhoto only accepts a name that was previously returned by this
// recorder's album API during this AP session.
func (l *LiveSession) ReadPhoto(ctx context.Context, name string) ([]byte, error) {
	l.features.photos.Lock()
	defer l.features.photos.Unlock()
	if _, ok := l.features.album[name]; !ok {
		return nil, ErrUnsupported
	}
	return l.control.getPhoto(ctx, name, false)
}

// CapturePhoto mirrors the vYou app: a regular GET for its timestamped JPG.
// The validated bytes are discarded after success, never inserted in the album.
func (l *LiveSession) CapturePhoto(ctx context.Context, rear bool, now time.Time) error {
	l.features.photos.Lock()
	defer l.features.photos.Unlock()
	l.state.Lock()
	active := l.showing && l.rear == rear
	l.state.Unlock()
	if !active {
		return ErrUnsupported
	}
	prefix := "A_"
	if rear {
		prefix = "B_"
	}
	name := prefix + now.Format("20060102150405") + ".jpg"
	if name == l.features.lastShot {
		return errors.New("同一秒内不能重复拍照")
	}
	l.features.lastShot = name
	_, err := l.control.getPhoto(ctx, name, true)
	return err
}

func (c *client) getPhoto(ctx context.Context, name string, capture bool) ([]byte, error) {
	if !photoName.MatchString(name) || !c.live() || ctx.Err() != nil {
		return nil, ErrLink
	}
	dest := url.URL{Scheme: "http", Host: net.JoinHostPort(c.target.String(), "80"), Path: "/" + name}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dest.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Connection", "close")
	req.Header.Set("Accept-Encoding", "identity")
	response, err := c.http.Do(req)
	if err != nil {
		return nil, errors.New("记录仪未返回照片")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.ContentLength > maxPhotoBytes ||
		(capture && response.ContentLength < 1000) {
		return nil, errors.New("记录仪照片不可用")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxPhotoBytes+1))
	if err != nil || len(data) < 4 || len(data) > maxPhotoBytes ||
		(response.ContentLength >= 0 && int64(len(data)) != response.ContentLength) {
		return nil, errors.New("记录仪照片不完整")
	}
	if data[len(data)-2] != 0xff || data[len(data)-1] != 0xd9 {
		return nil, errors.New("记录仪照片缺少结束标记")
	}
	info, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || info.Width < 1 || info.Height < 1 || info.Width > 8192 || info.Height > 8192 || int64(info.Width)*int64(info.Height) > 32_000_000 {
		return nil, errors.New("记录仪未返回有效 JPEG")
	}
	if !c.live() || ctx.Err() != nil {
		return nil, ErrLink
	}
	return data, nil
}
