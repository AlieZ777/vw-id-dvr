package ddpai

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Recorder files are indexed separately from still captures, per authenticated session.
type recordingCatalog struct {
	coverMode [2]string
	mu        sync.Mutex
	transfer  sync.Mutex
	token     uint64
	category  int
	name      string
	rows      map[int]map[string]RecordingEntry
}

type RecordingEntry struct {
	Name         string `json:"name"`
	Entry        string `json:"entryid"`
	CanDelete    bool   `json:"filedelete"`
	CoverFormat  string `json:"coverformat,omitempty"`
	Time         string `json:"time"`
	Size         int64  `json:"size"`
	Camera       int    `json:"cammode"`
	Lens         string `json:"filelens"`
	Type         string `json:"filetype"`
	start        int64
	cover        string
	coverOverlap bool
}

type wirePlaybackFile struct {
	Name    string          `json:"name"`
	Start   json.RawMessage `json:"starttime"`
	End     json.RawMessage `json:"endtime"`
	Size    json.RawMessage `json:"size"`
	Overlap bool            `json:"has_overlap"`
}

type wireEventFile struct {
	Image      string          `json:"imgname"`
	Small      string          `json:"svideoname"`
	SmallStart json.RawMessage `json:"sstarttime"`
	SmallEnd   json.RawMessage `json:"sendtime"`
	SmallSize  json.RawMessage `json:"svideosize"`
	Full       string          `json:"bvideoname"`
	FullStart  json.RawMessage `json:"bstarttime"`
	FullEnd    json.RawMessage `json:"bendtime"`
	FullSize   json.RawMessage `json:"bvideosize"`
}

const vyouPlaybackPageSize = 512 // Device.DEVICE_PLAYBACK_LIST_PAGE_COUNT.

var recordingName = regexp.MustCompile(`(?i)^[a-z0-9_ -][a-z0-9._ -]{0,88}\.(mp4|mov|flv)$`)
var eventName = regexp.MustCompile(`(?i)^([GUVWNHXRFI])_?(19|20)[0-9]{12}_[BST]?_?[0-9]{0,10}_?[0-9]{0,10}(_S|_A|_B|_H)?(_Y)?\.(mp4|mov|flv)$`)

func wireInt(raw json.RawMessage) int64 {
	n, err := strconv.ParseInt(strings.Trim(string(raw), "\""), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func recordingType(name string) string {
	m := eventName.FindStringSubmatch(name)
	if len(m) == 0 {
		return ""
	}
	switch strings.ToUpper(m[1]) {
	case "G", "U", "V", "W":
		return "emergency"
	case "H", "X":
		return "radar"
	case "N", "R", "F", "I":
		return "capture"
	}
	return ""
}

// VBaseFile.isRearCamFile also recognises combined front/rear catalogues.
func vyouRearRecordingName(name string) bool {
	stem := strings.ToUpper(strings.TrimSuffix(name, path.Ext(name)))
	for _, prefix := range []string{"R_", "U_", "B_", "Q_", "X_", "D_"} {
		if strings.HasPrefix(stem, prefix) {
			return true
		}
	}
	stem = strings.TrimSuffix(stem, "_Y")
	return strings.HasSuffix(stem, "_A") || strings.HasSuffix(stem, "_R")
}

func vyouAlbumFileName(name string, streamType int) string {
	// DDPDeviceRouterImpl asks for the main stream unless stream_type is 2.
	if streamType != 2 || strings.Contains(name, "_S") || strings.HasPrefix(name, "F_") || vyouRearRecordingName(name) {
		return name
	}
	ext := path.Ext(name)
	return strings.TrimSuffix(name, ext) + "_S" + ext
}

func makeRecording(name string, cam int, kind string, start, end, size int64) (RecordingEntry, bool) {
	name = strings.TrimPrefix(name, "/")
	if !recordingName.MatchString(name) || start < 1 || end <= start || !time.Unix(start, 0).UTC().Before(time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)) {
		return RecordingEntry{}, false
	}
	lens := "front"
	if vyouRearRecordingName(name) {
		cam = 1
	}
	if cam == 1 {
		lens = "rear"
	}
	return RecordingEntry{
		Name: name, Time: time.Unix(start, 0).UTC().Format("2006-01-02  15:04:05"), Size: size,
		Camera: cam, Lens: lens, Type: kind, start: start,
	}, true
}

func (l *LiveSession) readNormalFiles(ctx context.Context, cam int) ([]wirePlaybackFile, error) {
	var status struct {
		Page  string          `json:"page_status"`
		Count json.RawMessage `json:"filenum"`
	}
	// queryPlaybackList sends the capability query before it chooses the full or paged request.
	_ = l.control.call(ctx, http.MethodPost, vcam+"API_Get_PageFileListStatus", nil, &status, false)
	get := func(command string, body map[string]int) ([]wirePlaybackFile, error) {
		var reply struct {
			Files *[]wirePlaybackFile `json:"file"`
		}
		if err := l.control.call(ctx, http.MethodPost, vcam+command, body, &reply, false); err != nil {
			return nil, err
		}
		if reply.Files == nil {
			return nil, errors.New("盯盯拍未返回录像文件列表")
		}
		return *reply.Files, nil
	}
	count := wireInt(status.Count)
	if status.Page == "on" && count <= 100000 {
		var rows []wirePlaybackFile
		for i := int64(0); i < count/vyouPlaybackPageSize+1; i++ {
			first := i*vyouPlaybackPageSize + 1
			page, err := get("APP_PlaybackPageListReq", map[string]int{"startnum": int(first), "endnum": int(first) + vyouPlaybackPageSize - 1, "cam_id": cam})
			if err != nil || (len(page) == 0 && first <= count) {
				return get("APP_PlaybackListReq", map[string]int{"cam_id": cam})
			}
			rows = append(rows, page...)
		}
		return rows, nil
	}
	return get("APP_PlaybackListReq", map[string]int{"cam_id": cam})
}

// Recordings follows the vYou file list and event list separately.
// The current AP integration provides explicit camera IDs, not the older
// separate-AP rear camera route; no guessed second device is probed.
func (l *LiveSession) Recordings(ctx context.Context, category int, oldest bool) ([]RecordingEntry, error) {
	if category != 5 && category != 6 {
		return nil, errors.New("无效的录像分类")
	}
	l.recordings.mu.Lock()
	defer l.recordings.mu.Unlock()
	index := map[string]RecordingEntry{}
	rows := make([]RecordingEntry, 0)
	add := func(r RecordingEntry, ok bool) {
		if !ok {
			return
		}
		if category == 5 {
			mode := l.recordings.coverMode[r.Camera]
			if r.Camera == 1 && l.recordings.coverMode[0] == "single" {
				mode = "single"
			}
			r.cover = recorderCoverName(r, mode)
		}
		if r.cover != "" {
			r.CoverFormat = "jpeg"
		}
		r.Entry = fileEntryID(category, r.Name, r.Time, r.Size, r.Camera)
		r.CanDelete = (category == 5 && l.allowOrdinaryDelete) || (category == 6 && r.Type != "")
		if _, exists := index[r.Name]; exists {
			return
		}
		index[r.Name] = r
		rows = append(rows, r)
	}
	lenses := 1
	if l.Rear.RTSP != "" || l.Rear.Codec != "" {
		lenses = 2
	}
	if category == 5 {
		for cam := 0; cam < lenses; cam++ {
			if l.recordings.coverMode[cam] != "" || cam == 1 && l.recordings.coverMode[0] == "single" {
				continue
			}
			if fields, err := l.queryCameraParams(ctx, cam, "tar_download_mode"); err == nil {
				l.recordings.coverMode[cam] = fields["tar_download_mode"]
			}
		}
	}
	for cam := 0; cam < lenses; cam++ {
		if category == 5 {
			files, err := l.readNormalFiles(ctx, cam)
			if err != nil {
				return nil, err
			}
			for _, f := range files {
				// APK playback list sizes are reported in KiB.
				size := wireInt(f.Size)
				if size > 1<<40 {
					size = 0
				}
				r, ok := makeRecording(f.Name, cam, "normal", wireInt(f.Start), wireInt(f.End), size*1024)
				r.coverOverlap = f.Overlap
				add(r, ok)
			}
			continue
		}
		var reply struct {
			Events *[]wireEventFile `json:"event"`
		}
		if err := l.control.call(ctx, http.MethodPost, vcam+"APP_EventListReq", map[string]int{"cam_id": cam}, &reply, false); err != nil {
			return nil, err
		}
		if reply.Events == nil {
			return nil, errors.New("盯盯拍未返回事件列表")
		}
		for _, e := range *reply.Events {
			// One event becomes one card. Prefer the main stream returned by
			// the recorder, otherwise use the small stream explicitly listed.
			kind := recordingType(strings.TrimPrefix(e.Full, "/"))
			r, ok := makeRecording(e.Full, cam, kind, wireInt(e.FullStart), wireInt(e.FullEnd), wireInt(e.FullSize))
			if !ok {
				kind = recordingType(strings.TrimPrefix(e.Small, "/"))
				r, ok = makeRecording(e.Small, cam, kind, wireInt(e.SmallStart), wireInt(e.SmallEnd), wireInt(e.SmallSize))
			}
			if cover := strings.TrimPrefix(e.Image, "/"); photoName.MatchString(cover) {
				r.cover = cover
			}
			add(r, ok)
		}
	}
	if ctx.Err() != nil || !l.control.live() {
		return nil, ErrLink
	}
	if l.recordings.rows == nil {
		l.recordings.rows = make(map[int]map[string]RecordingEntry)
	}
	l.recordings.rows[category] = index
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].start == rows[j].start {
			return rows[i].Name < rows[j].Name
		}
		if oldest {
			return rows[i].start < rows[j].start
		}
		return rows[i].start > rows[j].start
	})
	return rows, nil
}

func (l *LiveSession) listedRecording(category int, name string) (RecordingEntry, bool) {
	l.recordings.mu.Lock()
	defer l.recordings.mu.Unlock()
	f, ok := l.recordings.rows[category][name]
	return f, ok
}

func recorderMP4(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".mp4" || ext == ".mov"
}

var recordingRange = regexp.MustCompile(`^bytes=([0-9]{0,14})-([0-9]{0,14})$`)
var responseRange = regexp.MustCompile(`^bytes ([0-9]{1,14})-([0-9]{1,14})/([0-9]{1,14})$`)

// OpenRecording reads an APK catalogue member from the bound vYou connection.
// The returned body belongs to the caller. UI-specific buffering is above this layer.
func (l *LiveSession) OpenRecording(ctx context.Context, category int, name, requestedRange string) (*http.Response, error) {
	entry, ok := l.listedRecording(category, name)
	if !ok || !recorderMP4(name) {
		return nil, errors.New("录像未在当前记录仪列表或格式未接入")
	}
	m := recordingRange.FindStringSubmatch(requestedRange)
	if requestedRange != "" && (len(m) != 3 || (m[1] == "" && m[2] == "")) {
		return nil, errors.New("无效的录像读取范围")
	}
	c := l.control
	if ctx.Err() != nil || !c.live() {
		return nil, ErrLink
	}
	streamType := l.frontStreamType
	if entry.Camera == 1 {
		streamType = l.rearStreamType
	}
	src := url.URL{Scheme: "http", Host: net.JoinHostPort(c.target.String(), "80"), Path: "/" + vyouAlbumFileName(name, streamType)}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	if requestedRange != "" {
		req.Header.Set("Range", requestedRange)
	}
	boundHTTP := *c.http
	boundHTTP.Timeout = 2 * time.Minute
	res, err := boundHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	accept := ctx.Err() == nil && c.live() && res.ContentLength > 0 && res.ContentLength <= 1<<40
	if content := res.Header.Get("Content-Type"); strings.Contains(strings.ToLower(content), "text/") || strings.Contains(strings.ToLower(content), "json") {
		accept = false
	}
	if requestedRange == "" {
		accept = accept && res.StatusCode == http.StatusOK
	} else {
		cm := responseRange.FindStringSubmatch(res.Header.Get("Content-Range"))
		if res.StatusCode != http.StatusPartialContent || len(cm) != 4 {
			accept = false
		} else {
			start, end, total := wireRangeInt(cm[1]), wireRangeInt(cm[2]), wireRangeInt(cm[3])
			expectStart, expectEnd := wireRangeInt(m[1]), wireRangeInt(m[2])
			if m[1] == "" {
				expectStart = max(0, total-expectEnd)
				expectEnd = total - 1
			} else if m[2] == "" || expectEnd >= total {
				expectEnd = total - 1
			}
			accept = accept && start >= 0 && end >= start && end < total && total <= 1<<40 &&
				start == expectStart && end == expectEnd && end-start+1 == res.ContentLength
		}
	}
	if !accept {
		res.Body.Close()
		return nil, errors.New("记录仪未返回匹配的录像数据")
	}
	return res, nil
}

func wireRangeInt(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// The album detail opens and restores the vYou high-speed transfer session.
// Multiple HTTP range requests for one playback do not toggle it repeatedly.
func (l *LiveSession) BeginAlbumPlayback(ctx context.Context, token uint64, category int, name string) error {
	if _, ok := l.listedRecording(category, name); !ok || !recorderMP4(name) {
		return errors.New("录像未在当前记录仪列表或格式未接入")
	}
	l.recordings.transfer.Lock()
	defer l.recordings.transfer.Unlock()
	if token != 0 && token == l.recordings.token {
		if name == l.recordings.name && category == l.recordings.category {
			return nil
		}
		return errors.New("回放会话与录像不一致")
	}
	if token == 0 {
		return errors.New("无效的回放会话")
	}
	if err := l.control.call(ctx, http.MethodPost, vcam+"API_SuperDownload", map[string]string{"switch": "on"}, nil, true); err != nil {
		return err
	}
	l.recordings.token, l.recordings.category, l.recordings.name = token, category, name
	return nil
}

func (l *LiveSession) EndAlbumPlayback(ctx context.Context, token uint64) {
	l.recordings.transfer.Lock()
	defer l.recordings.transfer.Unlock()
	if token == 0 || token != l.recordings.token {
		return
	}
	l.recordings.token, l.recordings.category, l.recordings.name = 0, 0, ""
	_ = l.control.call(ctx, http.MethodPost, vcam+"API_SuperDownload", map[string]string{"switch": "off"}, nil, true)
}

func (l *LiveSession) RecordingCover(ctx context.Context, category int, name string) ([]byte, error) {
	r, ok := l.listedRecording(category, name)
	if !ok || r.cover == "" {
		return nil, errors.New("记录仪未返回事件封面")
	}
	if strings.HasSuffix(r.cover, ".tar") {
		return l.control.getRecordingCoverArchive(ctx, r)
	}
	return l.control.getPhoto(ctx, r.cover, false)
}
