package ddpai

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

const durationKey = "recSplitTime"
const durationOptionKey = "recSplitTimeOp"

var recordingDurationValue = regexp.MustCompile(`^[0-9]{1,5}[smhd]$`)

type RecordingDuration struct {
	Options []string
	Current string
}

func (l *LiveSession) ReadRecordingDuration(ctx context.Context) (RecordingDuration, error) {
	l.features.settings.Lock()
	defer l.features.settings.Unlock()
	return l.readRecordingDuration(ctx)
}

func (l *LiveSession) readRecordingDuration(ctx context.Context) (out RecordingDuration, err error) {
	options, err := l.recordingDurationOptions(ctx)
	if err != nil {
		return out, err
	}
	if len(options) == 0 {
		return out, nil
	}
	cfg, err := l.queryParams(ctx, durationKey)
	if err != nil {
		return out, err
	}
	current := cfg[durationKey]
	if !slices.Contains(options, current) {
		return out, nil
	}
	return RecordingDuration{options, current}, nil
}

// Unlike API_GeneralQuery, the APK sends a plain string array to GetConfigOp.
func (l *LiveSession) recordingDurationOptions(ctx context.Context) ([]string, error) {
	req := struct {
		Keys   []string `json:"keys"`
		Camera int      `json:"cam_id"`
	}{[]string{durationOptionKey}, 0}
	var rows []map[string]string
	if err := l.control.call(ctx, http.MethodPost, vcam+"API_GetConfigOp", req, &rows, true); err != nil {
		return nil, err
	}
	return parseRecordingDurationOptions(rows), nil
}

func parseRecordingDurationOptions(rows []map[string]string) []string {
	var line string
	found := false
	for _, row := range rows {
		if str, present := row[durationOptionKey]; present {
			if found {
				return nil
			}
			found = true
			line = str
		}
	}
	if line == "" || len(line) > 128 {
		return nil
	}
	var values []string
	for _, part := range strings.Split(line, "_") {
		if part == "na" {
			continue
		}
		if !recordingDurationValue.MatchString(part) || slices.Contains(values, part) || len(values) >= 6 {
			return nil
		}
		values = append(values, part)
	}
	return values
}

func (l *LiveSession) SetRecordingDuration(ctx context.Context, option string) error {
	if !recordingDurationValue.MatchString(option) {
		return ErrUnsupported
	}
	l.features.settings.Lock()
	defer l.features.settings.Unlock()
	current, err := l.readRecordingDuration(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(current.Options, option) {
		return ErrUnsupported
	}
	if current.Current == option {
		return nil
	}
	payload := struct {
		Ints    []parameter `json:"int_params"`
		Strings []parameter `json:"string_params"`
		Camera  int         `json:"cam_id"`
	}{[]parameter{}, []parameter{{durationKey, option}}, 0}
	return l.control.call(ctx, http.MethodPost, vcam+"API_GeneralSave", payload, nil, true)
}
