package ddpai

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
)

const drivingSensitivityKey = "gsensor_mode_100level"
const parkingSensitivityKey = "gsensor_mode_parking_100level"

var commonSensitivityPresets = []int{100, 75, 50, 25, 1, 0}

type PreciseSensitivity struct{ Driving, Parking int }

func SensitivityPresets() []int { return slices.Clone(commonSensitivityPresets) }

func (l *LiveSession) ReadPreciseSensitivity(ctx context.Context) (PreciseSensitivity, error) {
	l.features.settings.Lock()
	defer l.features.settings.Unlock()
	return l.readPreciseSensitivity(ctx)
}

func (l *LiveSession) readPreciseSensitivity(ctx context.Context) (PreciseSensitivity, error) {
	result := PreciseSensitivity{Driving: -1, Parking: -1}
	req := struct {
		Keys   []parameter `json:"keys"`
		Camera int         `json:"cam_id"`
	}{[]parameter{{Key: drivingSensitivityKey}, {Key: parkingSensitivityKey}}, 0}
	type rawParam struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	}
	var data struct {
		Ints    []rawParam `json:"int_params"`
		Strings []rawParam `json:"string_params"`
	}
	if err := l.control.call(ctx, http.MethodPost, vcam+"API_GeneralQuery", req, &data, false); err != nil {
		return result, err
	}
	seen := make(map[string]bool, 2)
	for _, p := range append(data.Ints, data.Strings...) {
		var dest *int
		switch p.Key {
		case drivingSensitivityKey:
			dest = &result.Driving
		case parkingSensitivityKey:
			dest = &result.Parking
		default:
			continue
		}
		if seen[p.Key] {
			*dest = -1
			continue
		}
		seen[p.Key] = true
		raw := string(p.Value)
		if len(raw) > 1 && raw[0] == '"' {
			if json.Unmarshal(p.Value, &raw) != nil {
				continue
			}
		}
		value, err := strconv.Atoi(raw)
		if err == nil && value >= 0 && value <= 100 {
			*dest = value
		}
	}
	// The ordinary APK presents parking separately only with both fields.
	if result.Driving < 0 {
		result.Parking = -1
	}
	return result, nil
}

func (l *LiveSession) SetPreciseSensitivity(ctx context.Context, scope string, value int) error {
	if !slices.Contains(commonSensitivityPresets, value) {
		return ErrUnsupported
	}
	l.features.settings.Lock()
	defer l.features.settings.Unlock()
	info, err := l.readPreciseSensitivity(ctx)
	if err != nil {
		return err
	}
	key := ""
	current := -1
	switch scope {
	case "driving":
		key, current = drivingSensitivityKey, info.Driving
	case "parking":
		key, current = parkingSensitivityKey, info.Parking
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
	req := struct {
		Ints    []intParam  `json:"int_params"`
		Strings []parameter `json:"string_params"`
		Camera  int         `json:"cam_id"`
	}{[]intParam{{key, value}}, []parameter{}, 0}
	return l.control.call(ctx, http.MethodPost, vcam+"API_GeneralSave", req, nil, true)
}
