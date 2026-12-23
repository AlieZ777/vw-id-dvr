package ddpai

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
)

const legacyImpactKey = "gsensor_mode"

func (l *LiveSession) ReadLegacyImpact(ctx context.Context) (int, error) {
	l.features.settings.Lock()
	defer l.features.settings.Unlock()
	return l.readLegacyImpact(ctx)
}

func (l *LiveSession) readLegacyImpact(ctx context.Context) (int, error) {
	const preciseKey = "gsensor_mode_100level"
	req := struct {
		Keys   []parameter `json:"keys"`
		Camera int         `json:"cam_id"`
	}{[]parameter{{Key: legacyImpactKey}, {Key: preciseKey}}, 0}
	type rawParam struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	}
	var reply struct {
		Ints    []rawParam `json:"int_params"`
		Strings []rawParam `json:"string_params"`
	}
	if err := l.control.call(ctx, http.MethodPost, vcam+"API_GeneralQuery", req, &reply, false); err != nil {
		return -1, err
	}
	legacy, seen, preciseSeen := -1, false, false
	for _, p := range append(reply.Ints, reply.Strings...) {
		if p.Key != legacyImpactKey && p.Key != preciseKey {
			continue
		}
		raw := string(p.Value)
		if len(raw) > 1 && raw[0] == '"' {
			if json.Unmarshal(p.Value, &raw) != nil {
				return -1, nil
			}
		}
		val, err := strconv.Atoi(raw)
		if p.Key == preciseKey {
			if preciseSeen || err != nil && raw != "unsupport" || err == nil && val >= 0 {
				return -1, nil
			}
			preciseSeen = true
			continue
		}
		if seen || err != nil || val < 0 || val > 3 {
			return -1, nil
		}
		seen = true
		legacy = val
	}
	return legacy, nil
}

func (l *LiveSession) SetLegacyImpact(ctx context.Context, value int) error {
	if value < 0 || value > 3 {
		return ErrUnsupported
	}
	l.features.settings.Lock()
	defer l.features.settings.Unlock()
	current, err := l.readLegacyImpact(ctx)
	if err != nil {
		return err
	}
	if current < 0 {
		return ErrUnsupported
	}
	if current == value {
		return nil
	}
	type intParam struct {
		Key   string `json:"key"`
		Value int    `json:"value"`
	}
	payload := struct {
		Ints    []intParam  `json:"int_params"`
		Strings []parameter `json:"string_params"`
		Camera  int         `json:"cam_id"`
	}{[]intParam{{legacyImpactKey, value}}, []parameter{}, 0}
	return l.control.call(ctx, http.MethodPost, vcam+"API_GeneralSave", payload, nil, true)
}
