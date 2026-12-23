package ddpai

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

const ridingResolutionKey = "res_cur_lvl"
const ridingAbilityKey = "api_query_ability"
const ridingMaxChoices = 6
const ridingSwitchInterval = 5 * time.Second

var ridingOption = regexp.MustCompile(`^([A-Z])([0-9]{1,5}(?:\.[0-9]{1,3})?[A-Z])([0-9]{1,3})_([0-9]{1,3}:[0-9]{1,3})$`)
var ErrResolutionCooldown = errors.New("盯盯拍分辨率切换过快")

type RecordingResolution struct {
	Options []string
	Current int
}

func (l *LiveSession) ReadRecordingResolution(ctx context.Context) (RecordingResolution, error) {
	l.features.settings.Lock()
	defer l.features.settings.Unlock()
	return l.readRecordingResolution(ctx)
}

func (l *LiveSession) readRecordingResolution(ctx context.Context) (RecordingResolution, error) {
	result := RecordingResolution{Current: -1}
	fields, err := l.queryParams(ctx, ridingAbilityKey, ridingResolutionKey)
	if err != nil {
		return result, err
	}
	raw := fields[ridingAbilityKey]
	if raw == "" || raw == "unsupport" || len(raw) > 1024 {
		return result, nil
	}
	// Preserve each device option and the order of the official options query.
	for order := strings.Split(raw, ","); len(order) > 0; order = order[:len(order)-1] {
		value := order[len(order)-1]
		if !ridingOption.MatchString(value) || slices.Contains(result.Options, value) {
			continue
		}
		result.Options = append(result.Options, value)
		if len(result.Options) > ridingMaxChoices {
			return RecordingResolution{Current: -1}, nil
		}
	}
	result.Current = slices.Index(result.Options, fields[ridingResolutionKey])
	if result.Current < 0 {
		return RecordingResolution{Current: -1}, nil
	}
	return result, nil
}

func RidingResolutionLabel(value string) string {
	parts := ridingOption.FindStringSubmatch(value)
	if len(parts) != 5 {
		return ""
	}
	return parts[1] + " " + parts[2] + " " + parts[3] + " fps " + parts[4]
}

func (l *LiveSession) SetRecordingResolution(ctx context.Context, value string) error {
	if !ridingOption.MatchString(value) {
		return ErrUnsupported
	}
	l.features.settings.Lock()
	defer l.features.settings.Unlock()
	now := time.Now()
	if !l.features.lastResolutionWrite.IsZero() && now.Sub(l.features.lastResolutionWrite) < ridingSwitchInterval {
		return ErrResolutionCooldown
	}
	info, err := l.readRecordingResolution(ctx)
	if err != nil {
		return err
	}
	index := slices.Index(info.Options, value)
	if index < 0 || info.Current < 0 {
		return ErrUnsupported
	}
	if index == info.Current {
		return nil
	}
	payload := struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}{"res", value}
	l.features.lastResolutionWrite = time.Now()
	return l.control.call(ctx, http.MethodPost, vcam+"API_CtrlState", payload, nil, true)
}
