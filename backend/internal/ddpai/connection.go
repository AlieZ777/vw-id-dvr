// Package ddpai implements the DDPAI vYou AP handshake.
package ddpai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
)

var ErrUnsupported = errors.New("盯盯拍 AP 设备未识别为 vYou")
var ErrLink = errors.New("盯盯拍 AP 连接已失效或未授权")
var ErrAuth = errors.New("盯盯拍设备认证未通过")

type AP struct {
	Interface, SSID, BSSID string
	Local                  netip.Prefix
}

type Credentials struct {
	SSID          string `json:"ssid"`
	BSSID         string `json:"bssid"`
	User          string `json:"user"`
	Password      string `json:"password"`
	ClientID      string `json:"clientId"`
	ClockClientID string `json:"clockClientId,omitempty"`
}

type Identity struct {
	Address                         netip.Addr
	UUID, MAC, Model, Version, Name string
	Live                            *LiveSession
}

type LinkCheck func() bool

var interfaceName = regexp.MustCompile(`^[[:alnum:]_.-]{1,15}$`)

const dvrClientNamespace = "net.iddvr.menu.refactor"

var clockInstallationID = regexp.MustCompile(`^[A-Za-z0-9_-]{3,96}$`)

// The APK certificate UID concatenates its App installation identifier and
// package name. SyncDate uses the installation identifier alone. Only accept
// an explicitly authorized, internally consistent DVR-owned identity pair.
func clockIdentityForCredentials(c Credentials) string {
	if !clockInstallationID.MatchString(c.ClockClientID) || c.ClientID != c.ClockClientID+dvrClientNamespace {
		return ""
	}
	return c.ClockClientID
}

var sessionFormat = regexp.MustCompile(`^[[:alnum:]_.~+/=-]{1,192}$`)

func isIOV(name string) bool {
	for _, p := range []string{"IOV_", "Cloudrive-", "Cloudrive_", "TM-"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func discoveryTarget(ssid string) netip.Addr {
	name := strings.ToLower(ssid)
	if strings.HasPrefix(name, "hc_ddpai_") || strings.HasPrefix(name, "ddpai_hc_") {
		return netip.MustParseAddr("192.168.43.1")
	}
	return netip.MustParseAddr("193.168.0.1")
}

// OrdinaryAP identifies only ordinary DDPAI AP hotspot names; the protocol
// family is determined later from the recorder's replies.
func OrdinaryAP(ssid string) bool {
	name := strings.ToLower(ssid)
	return strings.Contains(name, "ddpai") && !isIOV(ssid) &&
		!strings.HasPrefix(name, "hc_ddpai_") && !strings.HasPrefix(name, "ddpai_hc_")
}

func validAP(a AP) bool {
	real, err := net.ParseMAC(a.BSSID)
	return interfaceName.MatchString(a.Interface) && a.Local.IsValid() && a.Local.Addr().Is4() &&
		strings.Contains(strings.ToUpper(a.SSID), "DDPAI") && err == nil && len(real) == 6
}

func validCredentials(a AP, c Credentials) bool {
	real, e1 := net.ParseMAC(a.BSSID)
	want, e2 := net.ParseMAC(c.BSSID)
	return validAP(a) && a.SSID == c.SSID && e1 == nil && e2 == nil && len(real) == 6 && bytes.Equal(real, want) &&
		c.User != "" && c.Password != "" && c.ClientID != "" &&
		(OrdinaryAP(a.SSID) || (len(c.User) <= 64 && len(c.Password) <= 128 && len(c.ClientID) <= 128))
}

func (a AP) allows(ip netip.Addr) bool {
	if !ip.Is4() || !ip.IsGlobalUnicast() || !a.Local.IsValid() || !a.Local.Masked().Contains(ip) || ip == a.Local.Addr() {
		return false
	}
	if a.Local.Bits() < 31 {
		n := a.Local.Masked().Addr().As4()
		for b := a.Local.Bits(); b < 32; b++ {
			n[b/8] |= 1 << uint(7-b%8)
		}
		if ip == netip.AddrFrom4(n) || ip == a.Local.Masked().Addr() {
			return false
		}
	}
	return true
}

// Connect probes the actual joined AP before validating the certificate inputs.
// The binding and original association are checked independently of SSID.
func Connect(ctx context.Context, ap AP, creds Credentials, live LinkCheck) (Identity, error) {
	if !validAP(ap) || (!OrdinaryAP(ap.SSID) && !validCredentials(ap, creds)) || live == nil || !live() {
		return Identity{}, ErrLink
	}
	if creds.SSID != "" || creds.BSSID != "" {
		real, e1 := net.ParseMAC(ap.BSSID)
		want, e2 := net.ParseMAC(creds.BSSID)
		if creds.SSID != ap.SSID || e1 != nil || e2 != nil || !bytes.Equal(real, want) {
			return Identity{}, ErrLink
		}
	}
	target := discoveryTarget(ap.SSID)
	if isIOV(ap.SSID) {
		var err error
		target, err = discover(ctx, ap)
		if err != nil {
			return Identity{}, err
		}
	}
	if !ap.allows(target) || !live() {
		return Identity{}, ErrLink
	}
	wire, err := boundHTTP(ap, target)
	if err != nil {
		return Identity{}, err
	}
	defer wire.CloseIdleConnections()
	if !validCredentials(ap, creds) {
		creds = Credentials{}
	}
	id, err := (&client{target: target, http: wire, live: live}).connect(ctx, ap, creds)
	if id.Live != nil {
		id.Live.open = func(ctx context.Context, port uint16) (net.Conn, error) {
			if !live() {
				return nil, ErrLink
			}
			return boundPreview(ctx, ap, target, port)
		}
	}
	return id, err
}

type deviceRejection int

func (e deviceRejection) Error() string { return fmt.Sprintf("盯盯拍设备拒绝请求：%d", e) }

type client struct {
	target  netip.Addr
	http    *http.Client
	live    LinkCheck
	session string
}
type reply struct {
	Err  *int            `json:"errcode"`
	Data json.RawMessage `json:"data"`
}

func (c *client) call(ctx context.Context, method, path string, body any, out any, strict bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !c.live() {
		return ErrLink
	}
	var b []byte
	if body != nil {
		var err error
		b, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+net.JoinHostPort(c.target.String(), "80")+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Connection", "close")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("sessionid", c.session)
	req.Header.Set("Cookie", "SessionID="+c.session)
	res, err := c.http.Do(req)
	if err != nil {
		return errors.New("盯盯拍设备请求失败")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("盯盯拍设备 HTTP %d", res.StatusCode)
	}
	lim := int64(256 << 10)
	if path == vcam+"APP_EventListReq" || path == vcam+"APP_PlaybackListReq" || path == vcam+"APP_PlaybackPageListReq" {
		lim = 2 << 20
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, lim+1))
	if err != nil || int64(len(raw)) > lim {
		return errors.New("盯盯拍设备回包超限或无法读取")
	}
	var env reply
	if json.Unmarshal(raw, &env) != nil || len(raw) == 0 || raw[0] == 0 {
		return errors.New("盯盯拍设备回包无效")
	}
	if strict && env.Err == nil {
		return errors.New("盯盯拍设备回包没有结果码")
	}
	if env.Err != nil && *env.Err != 0 {
		return deviceRejection(*env.Err)
	}
	if !c.live() {
		return ErrLink
	}
	if out == nil {
		return nil
	}
	payload := bytes.TrimSpace(env.Data)
	if len(payload) == 0 || bytes.Equal(payload, []byte("null")) || bytes.Equal(payload, []byte(`""`)) {
		payload = raw
	} else if payload[0] == '"' {
		var encoded string
		if json.Unmarshal(payload, &encoded) != nil {
			return errors.New("盯盯拍设备数据无效")
		}
		payload = []byte(encoded)
	}
	if json.Unmarshal(payload, out) != nil {
		return errors.New("盯盯拍设备数据无效")
	}
	return nil
}

const vcam = "/vcam/cmd.cgi?cmd="

type baseInfo struct {
	UUID          string `json:"uuid"`
	MAC           string `json:"macaddr"`
	Model         string `json:"model"`
	Version       string `json:"version"`
	Name          string `json:"nickname"`
	AppFunc       *int   `json:"app_func"`
	PreviewMode   *int   `json:"preview_mode"`
	SensorType    int    `json:"sensor_type"`
	PreviewEncode int    `json:"preview_enc_type"`
	StreamType    int    `json:"stream_type"`
	DeleteRec     int    `json:"delrec"`
	RTSP          string `json:"rtsp"`
	CamID         int    `json:"cam_id"`
	Online        int    `json:"connect"`
}

func (b baseInfo) valid() bool { return b.Model != "" && (b.UUID != "" || b.MAC != "") }
func (b baseInfo) same(next baseInfo) bool {
	if b.UUID != "" && next.UUID != "" {
		return strings.EqualFold(b.UUID, next.UUID)
	}
	return b.MAC != "" && strings.EqualFold(b.MAC, next.MAC)
}
func (c *client) connect(ctx context.Context, ap AP, creds Credentials) (Identity, error) {
	var initial baseInfo
	if !isIOV(ap.SSID) {
		if err := c.call(ctx, http.MethodGet, vcam+"API_GetBaseInfo", nil, &initial, false); err != nil {
			return Identity{}, err
		}
		if !initial.valid() || initial.AppFunc != nil && *initial.AppFunc == 1 {
			return Identity{}, ErrUnsupported
		}
	}
	var kind struct {
		Manufacturer string `json:"mfr"`
		Model        string `json:"model"`
	}
	kindErr := c.call(ctx, http.MethodPost, "/?query_devinfo", nil, &kind, false)
	if kindErr != nil {
		// The APK retains the vYou default after an unavailable type query.
		// Only ordinary APs with a valid initial identity and no Car marker use it.
		if !OrdinaryAP(ap.SSID) || !initial.valid() || ctx.Err() != nil || !c.live() {
			return Identity{}, kindErr
		}
	} else if OrdinaryAP(ap.SSID) {
		// ManufacturerEnum.getInfo returns vYou by default for unmatched
		// manufacturers (including Unknown). A known different family never
		// enters this vYou module.
		switch strings.ToLower(kind.Manufacturer) {
		case "nvt", "npd", "dod", "vm":
			return Identity{}, ErrUnsupported
		}
	} else if !strings.EqualFold(kind.Manufacturer, "vYou Technology") || strings.TrimSpace(kind.Model) == "" {
		return Identity{}, ErrUnsupported
	}
	var sid struct {
		ID string `json:"acSessionId"`
	}
	if err := c.call(ctx, http.MethodPost, vcam+"API_RequestSessionID", nil, &sid, false); err != nil {
		return Identity{}, err
	}
	if strings.TrimSpace(sid.ID) == "" || strings.ContainsAny(sid.ID, "\r\n") || (!OrdinaryAP(ap.SSID) && !sessionFormat.MatchString(sid.ID)) {
		return Identity{}, errors.New("记录仪未返回有效会话")
	}
	c.session = sid.ID
	if creds.User == "" || creds.Password == "" || creds.ClientID == "" {
		return Identity{}, ErrLink
	}
	auth := struct {
		User     string `json:"user"`
		Password string `json:"password"`
		Level    int    `json:"level"`
		UID      string `json:"uid"`
	}{creds.User, creds.Password, 0, creds.ClientID}
	if err := c.call(ctx, http.MethodPost, vcam+"API_RequestCertificate", auth, nil, true); err != nil {
		var rejected deviceRejection
		if errors.As(err, &rejected) {
			return Identity{}, fmt.Errorf("%w: %v", ErrAuth, err)
		}
		return Identity{}, err
	}
	var ability struct {
		Sensors int `json:"sensor_num"`
	}
	_ = c.call(ctx, http.MethodPost, vcam+"API_QueryCameraAbility%20", nil, &ability, false)
	var info baseInfo
	if err := c.call(ctx, http.MethodPost, vcam+"API_GetBaseInfo", map[string]int{"cam_id": 0}, &info, false); err != nil {
		return Identity{}, err
	}
	if !info.valid() || initial.valid() && !initial.same(info) || info.AppFunc != nil && *info.AppFunc == 1 {
		return Identity{}, ErrUnsupported
	}
	// The APK chooses RTSP on the parent device's reported mode/model.
	usesRTSP := supportsRTSP(info.Model, info.PreviewMode)
	preview := &LiveSession{control: c, frontStreamType: info.StreamType, allowOrdinaryDelete: info.DeleteRec == 1}
	if !isIOV(ap.SSID) {
		preview.clockIdentity = clockIdentityForCredentials(creds)
	}
	if usesRTSP || info.SensorType != 3 {
		preview.Front = makePreview(c.target, usesRTSP, false, "", info.PreviewEncode)
	}
	if ability.Sensors > 1 {
		var rear baseInfo
		if c.call(ctx, http.MethodPost, vcam+"API_GetBaseInfo", map[string]int{"cam_id": 1}, &rear, false) == nil && rear.CamID == 1 && rear.Online == 1 && (usesRTSP || rear.SensorType != 3) {
			preview.rearStreamType = rear.StreamType
			preview.Rear = makePreview(c.target, usesRTSP, true, rear.RTSP, info.PreviewEncode)
		}
	}
	if isIOV(ap.SSID) {
		if err := c.call(ctx, http.MethodPost, vcam+"API_AuthQuery%20", nil, nil, true); err != nil {
			return Identity{}, err
		}
	}
	// APP_AvCapReq reports bs_frmrate (device capability), not curFrameRate.
	// A new APK DeviceCap starts at 30; getAppCap only changes curStreamType.
	if err := c.call(ctx, http.MethodPost, vcam+"APP_AvCapReq", nil, nil, true); err != nil {
		return Identity{}, err
	}
	if err := c.call(ctx, http.MethodPost, vcam+"APP_AvCapSet", map[string]int{"stream_type": 0, "frmrate": 30}, nil, true); err != nil {
		return Identity{}, err
	}
	return Identity{Address: c.target, UUID: info.UUID, MAC: info.MAC, Model: info.Model, Version: info.Version, Name: info.Name, Live: preview}, nil
}
