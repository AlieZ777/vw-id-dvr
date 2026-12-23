package ddpai

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Preview is the connection method selected by the vYou APK for one camera.
type Preview struct {
	RTSP    string
	Codec   string
	tcpPort uint16
}

type LiveSession struct {
	features                        deviceFeatures
	recordings                      recordingCatalog
	allowOrdinaryDelete             bool
	fileMutation                    sync.Mutex
	clockMutation                   sync.Mutex
	clockIdentity                   string
	clockPending                    clockReview
	frontStreamType, rearStreamType int
	Front, Rear                     Preview
	control                         *client
	open                            func(context.Context, uint16) (net.Conn, error)
	preview                         sync.Mutex
	state                           sync.Mutex
	epoch                           uint64
	showing                         bool
	rear                            bool
}

var validRTSPPath = regexp.MustCompile(`^/?[A-Za-z0-9_%+.-]+(/[A-Za-z0-9_%+.-]+)*(\?[A-Za-z0-9_%&+=.-]+)?$`)

func normalModel(model string) string {
	model = strings.ReplaceAll(model, "_Overseas", "")
	for _, s := range modelSpecial {
		if s == model {
			return model
		}
	}
	best := ""
	for _, s := range modelSeries {
		if s == model {
			return s
		}
		if len(s) > len(best) && strings.HasPrefix(model, s) {
			best = s
		}
	}
	if best != "" {
		return best
	}
	return model
}

func supportsRTSP(model string, mode *int) bool {
	if mode != nil && *mode != -1 {
		return *mode == 1 || *mode == 5
	}
	normal := normalModel(model)
	for _, name := range rtspModels {
		if name == normal || name == model {
			return true
		}
	}
	return false
}

func makePreview(ip netip.Addr, rtsp bool, rear bool, path string, encode int) Preview {
	if !rtsp {
		port := uint16(6200)
		if rear {
			port = 6202
		}
		switch encode {
		case 0:
			return Preview{Codec: "h264", tcpPort: port}
		case 1, 5:
			return Preview{Codec: "h265", tcpPort: port}
		default:
			return Preview{}
		}
	}
	if path == "" {
		path = "liveRTSP/av4"
		if rear {
			path = "liveRTSP/av5"
		}
	}
	path = strings.TrimPrefix(path, "/")
	if !validRTSPPath.MatchString(path) || len(path) > 350 {
		return Preview{}
	}
	return Preview{RTSP: "rtsp://" + ip.String() + "/" + path}
}

func (l *LiveSession) Lens(rear bool) Preview {
	if l == nil {
		return Preview{}
	}
	if rear {
		return l.Rear
	}
	return l.Front
}

func (l *LiveSession) switchLive(ctx context.Context) error {
	return l.control.call(ctx, http.MethodPost, vcam+"APP_PlaybackLiveSwitch",
		map[string]string{"switch": "live", "playtime": "", "isShow": "on"}, nil, true)
}

// SetPreview follows the APK's live switch and page visibility notifications.
func (l *LiveSession) SetPreview(ctx context.Context, epoch uint64, on, rear bool) error {
	if l == nil || epoch == 0 {
		return ErrLink
	}
	l.state.Lock()
	defer l.state.Unlock()
	if epoch <= l.epoch || ctx.Err() != nil {
		return ErrLink
	}
	l.epoch = epoch
	if !on {
		if !l.showing {
			return nil
		}
		l.showing = false
		return l.control.call(ctx, http.MethodPost, vcam+"API_SetAppLiveState", map[string]string{"switch": "off"}, nil, true)
	}
	p := l.Lens(rear)
	if p.RTSP == "" && p.Codec == "" {
		return ErrUnsupported
	}
	if err := l.switchLive(ctx); err != nil {
		return err
	}
	if !l.showing {
		// Android sends this asynchronously; a failed status notification does
		// not turn it into a different transport or stop a working stream.
		_ = l.control.call(ctx, http.MethodPost, vcam+"API_SetAppLiveState", map[string]string{"switch": "on"}, nil, true)
	}
	if !l.control.live() || ctx.Err() != nil {
		return ErrLink
	}
	l.showing, l.rear = true, rear
	return nil
}

func (l *LiveSession) streamCurrent(rear bool, epoch uint64) bool {
	l.state.Lock()
	defer l.state.Unlock()
	return l.showing && l.epoch == epoch && l.rear == rear
}

// Stream opens the APK's default non-RTSP AP transport. UDP mode in the
// Android player is disabled by default; it is not attempted as a fallback.
func (l *LiveSession) Stream(ctx context.Context, rear bool, begin func(), out io.Writer) error {
	port := l.Lens(rear).tcpPort
	if port == 0 || l.open == nil {
		return ErrUnsupported
	}
	if !l.preview.TryLock() {
		return errors.New("盯盯拍实时流已打开")
	}
	defer l.preview.Unlock()
	l.state.Lock()
	epoch := l.epoch
	l.state.Unlock()
	if !l.streamCurrent(rear, epoch) {
		return ErrLink
	}
	conn, err := l.open(ctx, port)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	return streamFrames(ctx, bufio.NewReaderSize(previewReader{conn}, 32<<10), func() bool { return l.control.live() && l.streamCurrent(rear, epoch) }, begin, out)
}

type previewReader struct{ net.Conn }

func (r previewReader) Read(p []byte) (int, error) {
	if err := r.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return 0, err
	}
	return r.Conn.Read(p)
}

// The APK finds 0A 0B 0C, reads a flag byte and a big-endian length, and
// starts decoding at the first I-frame. TCP reads are not frame boundaries.
func streamFrames(ctx context.Context, in *bufio.Reader, live LinkCheck, begin func(), out io.Writer) error {
	started := false
	var header [8]byte
	var data []byte
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !live() {
			return ErrLink
		}
		synced := false
		for skipped := 0; skipped < 64<<10; skipped++ {
			p, err := in.Peek(3)
			if err != nil {
				return err
			}
			if p[0] == 10 && p[1] == 11 && p[2] == 12 {
				synced = true
				break
			}
			_, _ = in.Discard(1)
		}
		if !synced {
			return errors.New("盯盯拍实时帧头无效")
		}
		if _, err := io.ReadFull(in, header[:]); err != nil {
			return err
		}
		n := binary.BigEndian.Uint32(header[4:])
		if n == 0 || n > 16<<20 {
			return errors.New("盯盯拍实时帧长度无效")
		}
		if cap(data) < int(n) {
			data = make([]byte, n)
		} else {
			data = data[:n]
		}
		if _, err := io.ReadFull(in, data); err != nil {
			return err
		}
		if !live() {
			return ErrLink
		}
		if !started {
			if header[3] != 0 {
				continue
			}
			begin()
			started = true
		}
		if _, err := out.Write(data); err != nil {
			return err
		}
	}
}
