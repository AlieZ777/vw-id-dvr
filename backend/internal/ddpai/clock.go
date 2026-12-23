package ddpai

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math"
	"net/http"
	"time"
)

const clockLayout = "20060102150405"

// ClockCheck is read-only. It does not authorize synchronization.
type ClockCheck struct {
	RecorderTime         string `json:"recorderTime"`
	LocalTime            string `json:"localTime"`
	DifferenceSeconds    int64  `json:"differenceSeconds"`
	RequiresConfirmation bool   `json:"requiresConfirmation"`
}

func compareClock(raw string, now time.Time) (ClockCheck, error) {
	if now.Year() < 2025 || now.Year() > 2099 {
		return ClockCheck{}, errors.New("车机时钟尚未就绪")
	}
	if len(raw) != 14 {
		return ClockCheck{}, errors.New("记录仪未返回有效时间")
	}
	for _, c := range raw {
		if c < '0' || c > '9' {
			return ClockCheck{}, errors.New("记录仪未返回有效时间")
		}
	}
	remote, err := time.ParseInLocation(clockLayout, raw, now.Location())
	if err != nil || remote.Year() < 1 || remote.Format(clockLayout) != raw {
		return ClockCheck{}, errors.New("记录仪未返回有效时间")
	}
	delta := now.Unix() - remote.Unix()
	return ClockCheck{raw, now.Format(clockLayout), delta, delta < -30}, nil
}

// CheckClock reads the same date as DeviceTimeSyncManager before API_SyncDate.
func (l *LiveSession) CheckClock(ctx context.Context) (ClockCheck, error) {
	return l.checkClock(ctx, time.Now)
}

func (l *LiveSession) checkClock(ctx context.Context, now func() time.Time) (ClockCheck, error) {
	if l == nil || l.control == nil || l.control.session == "" {
		return ClockCheck{}, ErrLink
	}
	var response struct {
		Date string `json:"date"`
	}
	if err := l.control.call(ctx, http.MethodPost, vcam+"API_EquipGetTime", struct{}{}, &response, false); err != nil {
		return ClockCheck{}, err
	}
	return compareClock(response.Date, now())
}

var ErrClockReview = errors.New("对时确认已失效，请重新检查")

type clockReview struct {
	token, zone string
	expires     time.Time
	check       ClockCheck
}
type ClockPlan struct {
	ClockCheck
	Token string `json:"token"`
}
type clockPayload struct {
	Date        string            `json:"date"`
	MS          int               `json:"ms"`
	IMEI        string            `json:"imei"`
	TimeZone    int               `json:"time_zone"`
	BaseOffset  int               `json:"base_offset"`
	TZID        string            `json:"tz_id"`
	Format      string            `json:"format"`
	Lang        string            `json:"lang"`
	Location    string            `json:"location"`
	DSTSchedule []clockTransition `json:"dst_schedule"`
	ValidUntil  int64             `json:"dst_schedule_valid_until"`
}
type clockTransition struct {
	UTC    int64 `json:"ts_utc"`
	Offset int   `json:"offset"`
}

// Only the verified Chinese region profile is exposed. The explicit zone ID
// comes from the HMI JVM, never from a guessed recorder/network location.
func clockZone(zone string) (*time.Location, error) {
	switch zone {
	case "Asia/Shanghai":
		return time.LoadLocation(zone)
	case "GMT+08:00":
		return time.FixedZone(zone, 8*3600), nil
	default:
		return nil, ErrUnsupported
	}
}

func makeClockPayload(now time.Time, zone, identity string) (clockPayload, error) {
	loc, err := clockZone(zone)
	if err != nil || identity == "" || len(identity) > 128 {
		return clockPayload{}, ErrUnsupported
	}
	now = now.In(loc)
	_, offset := now.Zone()
	if now.Year() < 2025 || now.Year() > 2099 || offset != 8*3600 {
		return clockPayload{}, ErrUnsupported
	}
	// APK getDstSchedule(tz,2,...): first four changes in the next
	// 3*365 days, fifth transition as validity bound. The known CN profile
	// has no scheduled DST, but reject unexpected timezone data rather than
	// emitting a false empty schedule.
	for t := now; t.Before(now.Add(1095 * 24 * time.Hour)); t = t.Add(24 * time.Hour) {
		if _, off := t.Zone(); off != offset {
			return clockPayload{}, ErrUnsupported
		}
	}
	return clockPayload{now.Format(clockLayout), now.Nanosecond() / 1e6, identity, offset, offset / 60, zone,
		"yyyy-MM-dd HH:mm:ss", "zh_CN", "CN", make([]clockTransition, 0), 0}, nil
}

func (l *LiveSession) ClockWritable() bool {
	return l != nil && l.control != nil && l.control.session != "" && l.clockIdentity != ""
}
func (l *LiveSession) readClockStrict(ctx context.Context, zone string, now func() time.Time) (ClockCheck, error) {
	if !l.ClockWritable() {
		return ClockCheck{}, ErrLink
	}
	loc, err := clockZone(zone)
	if err != nil {
		return ClockCheck{}, ErrUnsupported
	}
	var response struct {
		Date string `json:"date"`
	}
	if err := l.control.call(ctx, http.MethodPost, vcam+"API_EquipGetTime", struct{}{}, &response, true); err != nil {
		return ClockCheck{}, err
	}
	return compareClock(response.Date, now().In(loc))
}
func (l *LiveSession) PrepareClock(ctx context.Context, zone string) (ClockPlan, error) {
	return l.prepareClock(ctx, zone, time.Now)
}
func (l *LiveSession) prepareClock(ctx context.Context, zone string, now func() time.Time) (ClockPlan, error) {
	if !l.ClockWritable() {
		return ClockPlan{}, ErrLink
	}
	l.clockMutation.Lock()
	defer l.clockMutation.Unlock()
	l.clockPending = clockReview{}
	if _, err := makeClockPayload(now(), zone, l.clockIdentity); err != nil {
		return ClockPlan{}, err
	}
	check, err := l.readClockStrict(ctx, zone, now)
	if err != nil {
		return ClockPlan{}, err
	}
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return ClockPlan{}, err
	}
	t := hex.EncodeToString(random[:])
	l.clockPending = clockReview{t, zone, now().Add(30 * time.Second), check}
	return ClockPlan{check, t}, nil
}
func (l *LiveSession) SyncClock(ctx context.Context, zone, token string, confirm bool) error {
	return l.syncClock(ctx, zone, token, confirm, time.Now)
}
func (l *LiveSession) syncClock(ctx context.Context, zone, token string, confirm bool, now func() time.Time) error {
	if !l.ClockWritable() {
		return ErrLink
	}
	l.clockMutation.Lock()
	defer l.clockMutation.Unlock()
	review := l.clockPending
	l.clockPending = clockReview{}
	if token == "" || token != review.token || zone != review.zone || !now().Before(review.expires) || confirm != review.check.RequiresConfirmation {
		return ErrClockReview
	}
	check, err := l.readClockStrict(ctx, zone, now)
	if err != nil {
		return err
	}
	if !now().Before(review.expires) || check.RequiresConfirmation != review.check.RequiresConfirmation ||
		math.Abs(float64(check.DifferenceSeconds-review.check.DifferenceSeconds)) > 2 {
		return ErrClockReview
	}
	payload, err := makeClockPayload(now(), zone, l.clockIdentity)
	if err != nil {
		return err
	}
	if err = l.control.call(ctx, http.MethodPost, vcam+"API_SyncDate", payload, nil, true); err != nil {
		return err
	}
	readback, err := l.readClockStrict(ctx, zone, now)
	if err != nil {
		return err
	}
	if readback.DifferenceSeconds < -2 || readback.DifferenceSeconds > 2 {
		return ErrClockReview
	}
	return nil
}
