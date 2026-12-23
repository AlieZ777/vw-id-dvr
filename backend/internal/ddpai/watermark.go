package ddpai

import (
	"context"
	"errors"
	"net/http"
)

func (l *LiveSession) watermarkState(ctx context.Context) (date, speed string, err error) {
	params, err := l.queryParams(ctx, "osd_switch", "osd_speedswitch")
	if err != nil {
		return "", "", err
	}
	date = onOff(params["osd_switch"])
	// APK only exposes speed in this view when the date watermark is enabled.
	if date == "on" {
		speed = onOff(params["osd_speedswitch"])
	}
	return date, speed, nil
}

func (l *LiveSession) ReadWatermarkOptions(ctx context.Context) (string, error) {
	l.features.settings.Lock()
	defer l.features.settings.Unlock()
	date, speed, err := l.watermarkState(ctx)
	if err != nil || date == "" {
		return "", err
	}
	options := "date:" + date
	if speed != "" {
		options += "|speed:" + speed
	}
	return options, nil
}

func (l *LiveSession) SetWatermark(ctx context.Context, option string, on bool) error {
	l.features.settings.Lock()
	defer l.features.settings.Unlock()
	date, speed, err := l.watermarkState(ctx)
	if err != nil {
		return err
	}
	key, current := "", ""
	switch option {
	case "date":
		key, current = "osd_switch", date
	case "speed":
		key, current = "osd_speedswitch", speed
	}
	if current == "" {
		return errors.New("记录仪未提供该水印选项")
	}
	value := "off"
	if on {
		value = "on"
	}
	if current == value {
		return nil
	}
	payload := struct {
		Ints    []parameter `json:"int_params"`
		Strings []parameter `json:"string_params"`
		Camera  int         `json:"cam_id"`
	}{[]parameter{}, []parameter{{key, value}}, 0}
	return l.control.call(ctx, http.MethodPost, vcam+"API_GeneralSave", payload, nil, true)
}
